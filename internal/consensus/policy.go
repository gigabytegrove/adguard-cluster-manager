package consensus

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)

type PolicyPut struct {
	ID       string                     `json:"id"`
	Name     string                     `json:"name"`
	Rename   bool                       `json:"rename,omitempty"`
	Source   string                     `json:"source,omitempty"`
	Sections map[string]json.RawMessage `json:"sections,omitempty"`
}

type PolicyAssignment struct {
	Node     string `json:"node"`
	PolicyID string `json:"policyId"`
	Expected string `json:"expected"`
}

func applyPolicy(s *model.State, c Command) (any, error) {
	if !s.PoliciesReady() {
		return nil, errors.New("upgrade every cluster member to 1.1.0 or newer first")
	}
	switch c.Op {
	case "policy.put":
		p, err := decode[PolicyPut](c)
		if err != nil {
			return nil, err
		}
		p.Name = strings.TrimSpace(p.Name)
		if p.ID == "" || p.Name == "" || len(p.Name) > 64 {
			return nil, errors.New("policy requires an ID and a name of up to 64 characters")
		}
		if p.ID == model.DefaultPolicyID {
			if !p.Rename {
				return nil, ErrConflict
			}
			s.DefaultPolicyName = p.Name
			s.PolicyMode = true
			return nil, nil
		}
		if old := s.Policy(p.ID); old != nil {
			if !p.Rename {
				return nil, ErrConflict
			}
			old.Name = p.Name
			return nil, nil
		}
		if p.Rename {
			return nil, ErrNotFound
		}
		source := s.Policy(p.Source)
		if source == nil {
			return nil, ErrNotFound
		}
		values := source.Values()
		for k, v := range p.Sections {
			values[k] = v
		}
		scoped := model.NewState()
		scoped.Settings = s.Settings
		commit(scoped, c, values, "Policy created", "setup")
		if scoped.Revision == 0 {
			return nil, errors.New("cannot create an empty DNS policy")
		}
		if s.Policies == nil {
			s.Policies = map[string]*model.DNSPolicy{}
		}
		s.PolicyMode = true
		s.Policies[p.ID] = &model.DNSPolicy{ID: p.ID, Name: p.Name, Revision: scoped.Revision, Sections: scoped.Sections, History: scoped.History}
		return p.ID, nil
	case "policy.delete":
		p, err := decode[Key](c)
		if err != nil {
			return nil, err
		}
		if p.ID == model.DefaultPolicyID {
			return nil, errors.New("the default policy cannot be deleted")
		}
		if s.Policy(p.ID) == nil {
			return nil, ErrNotFound
		}
		if len(s.PolicyNodes(p.ID)) != 0 {
			return nil, errors.New("reassign the policy's nodes first")
		}
		for _, v := range s.VIPs {
			if model.PolicyID(v.PolicyID) == p.ID {
				return nil, errors.New("remove the policy's VIPs first")
			}
		}
		for _, t := range s.EnrollTokens {
			if model.PolicyID(t.PolicyID) == p.ID && t.UsedBy == "" && t.ExpiresAt.After(c.At) {
				return nil, errors.New("revoke outstanding enrollment tokens first")
			}
		}
		delete(s.Policies, p.ID)
		return nil, nil
	case "policy.assign":
		p, err := decode[PolicyAssignment](c)
		if err != nil {
			return nil, err
		}
		n := s.Nodes[p.Node]
		if n == nil || s.Policy(p.PolicyID) == nil {
			return nil, ErrNotFound
		}
		if model.PolicyID(n.PolicyID) != model.PolicyID(p.Expected) {
			return nil, ErrConflict
		}
		if model.PolicyID(n.PolicyID) == model.PolicyID(p.PolicyID) {
			return nil, nil
		}
		if !n.Maintenance {
			return nil, errors.New("put the node in maintenance before changing policy")
		}
		for _, v := range s.VIPs {
			if slices.ContainsFunc(v.Members, func(m model.VIPMember) bool { return m.Node == n.ID }) {
				return nil, errors.New("remove the node from all VIP member lists first")
			}
		}
		s.PolicyMode = true
		n.PolicyID = model.PolicyID(p.PolicyID)
		n.LocalSections = nil
		delete(s.Overrides, n.ID)
		delete(s.Status, n.ID)
		for k, x := range s.Pending {
			if x.Node == n.ID {
				delete(s.Pending, k)
			}
		}
		return nil, nil
	}
	return nil, errors.New("unknown policy command")
}
