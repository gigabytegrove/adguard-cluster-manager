package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
)

type policyMap = map[string]any

func requestedPolicy(r *http.Request) string {
	if id := r.URL.Query().Get("policy"); id != "" {
		return model.PolicyID(id)
	}
	return model.PolicyID(r.Header.Get("X-AGCM-Policy"))
}
func (a *App) policyExists(id string) (ok bool) {
	a.read(func(s *model.State) { ok = s.Policy(id) != nil })
	return
}
func (a *App) policyNodeIDs(id string) (ids []string) {
	a.read(func(s *model.State) { ids = s.PolicyNodes(id) })
	sort.Strings(ids)
	return
}
func policyFan[T any](a *App, r *http.Request, method string, in any) []Reply[T] {
	ids := a.policyNodeIDs(requestedPolicy(r))
	if len(ids) == 0 {
		return []Reply[T]{}
	}
	return fan[T](a, r.Context(), ids, method, in)
}

func (a *App) policyRoutes(need func(string, string, handler)) {
	need(model.RoleViewer, "GET /policies", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		policies := []policyMap{}
		ready := false
		a.read(func(s *model.State) {
			ready = s.PoliciesReady()
			ids := []string{model.DefaultPolicyID}
			for id := range s.Policies {
				ids = append(ids, id)
			}
			sort.Strings(ids[1:])
			for _, id := range ids {
				p := s.Policy(id)
				nodes := s.PolicyNodes(id)
				vips := []string{}
				for _, v := range s.VIPs {
					if model.PolicyID(v.PolicyID) == id {
						vips = append(vips, v.ID)
					}
				}
				sort.Strings(nodes)
				sort.Strings(vips)
				policies = append(policies, policyMap{"id": id, "name": p.Name, "revision": p.Revision, "nodes": nodes, "vips": vips})
			}
		})
		return policyMap{"ready": ready, "policies": policies}, nil
	})
	need(model.RoleAdmin, "POST /policies", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, e := body[consensus.PolicyPut](r)
		if e != nil {
			return nil, e
		}
		q.ID = secret.ID("pol")
		q.Rename = false
		for k, v := range q.Sections {
			n, e := normalizeSection(k, v)
			if e != nil {
				return nil, e
			}
			q.Sections[k] = n
		}
		_, e = a.propose(r.Context(), "policy.put", principalOf(r).who(), q)
		return policyMap{"id": q.ID}, e
	})
	need(model.RoleAdmin, "PATCH /policies/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, e := body[struct{ Name string }](r)
		if e != nil {
			return nil, e
		}
		id := r.PathValue("id")
		if !a.policyExists(id) {
			return nil, consensus.ErrNotFound
		}
		_, e = a.propose(r.Context(), "policy.put", principalOf(r).who(), consensus.PolicyPut{ID: id, Name: q.Name, Rename: true})
		return policyMap{"ok": true}, e
	})
	need(model.RoleAdmin, "DELETE /policies/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		_, e := a.propose(r.Context(), "policy.delete", principalOf(r).who(), consensus.Key{ID: r.PathValue("id")})
		return policyMap{"ok": true}, e
	})
	need(model.RoleAdmin, "GET /policies/{id}/export", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var out json.RawMessage
		a.read(func(s *model.State) {
			if p := s.Policy(r.PathValue("id")); p != nil {
				out, _ = json.Marshal(policyMap{"name": p.Name, "sections": p.Values()})
			}
		})
		if out == nil {
			return nil, consensus.ErrNotFound
		}
		return out, nil
	})
	need(model.RoleAdmin, "POST /nodes/{id}/policy", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, e := body[struct {
			PolicyID string
			Confirm  bool
		}](r)
		if e != nil {
			return nil, e
		}
		if !q.Confirm {
			return nil, fail(400, "Confirm replacement of this node's DNS settings")
		}
		id := r.PathValue("id")
		var expected string
		var index uint64
		var valid bool
		a.read(func(s *model.State) {
			n := s.Nodes[id]
			if n == nil || s.Policy(q.PolicyID) == nil || !n.Maintenance {
				return
			}
			for _, v := range s.VIPs {
				for _, m := range v.Members {
					if m.Node == id {
						return
					}
				}
			}
			expected = model.PolicyID(n.PolicyID)
			index = s.Index
			valid = true
		})
		if !valid {
			return nil, fail(409, "Put the node in maintenance and remove it from every VIP member list first")
		}
		var live Live
		if e = a.call(r.Context(), id, "status", policyMap{"fresh": true}, &live); e != nil {
			return nil, e
		}
		if live.Raft.AppliedIndex < index || len(live.VIP.Owned) > 0 || live.VIP.Running || live.VIP.Error != "" {
			return nil, fail(409, "Wait until the node has applied maintenance and released all VIPs")
		}
		_, e = a.propose(r.Context(), "policy.assign", principalOf(r).who(), consensus.PolicyAssignment{Node: id, PolicyID: q.PolicyID, Expected: expected})
		return policyMap{"ok": true}, e
	})
}

// Run an AdGuard API diagnostic on a member of the requested policy.
func (a *App) checkPolicyDomain(ctx context.Context, id string, q string) (policyMap, error) {
	for _, node := range a.policyNodeIDs(id) {
		if !a.peerHealthy(node) {
			continue
		}
		var out policyMap
		if err := a.call(ctx, node, "filters.check", policyMap{"query": q, "policyId": id}, &out); err == nil {
			return out, nil
		}
	}
	return nil, errors.New("no reachable DNS node in the selected policy")
}
func scopePolicyPath(p string) bool {
	return strings.HasPrefix(p, "/api/v1/config") || strings.HasPrefix(p, "/api/v1/filters") || strings.HasPrefix(p, "/api/v1/backups/restore") || strings.HasPrefix(p, "/api/v1/clients/discovered") || strings.HasPrefix(p, "/api/v1/sync")
}
