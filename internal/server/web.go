package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/security"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
	"github.com/gigabytegrove/adguard-cluster-manager/web"
)

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string   { return e.msg }
func fail(code int, m string) error { return httpError{code, m} }
func body[T any](r *http.Request) (T, error) {
	var v T
	d := json.NewDecoder(io.LimitReader(r.Body, 32<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return v, fail(400, "The request could not be read: "+err.Error())
	}
	return v, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := 422
	var h httpError
	switch {
	case errors.As(err, &h):
		code = h.code
	case errors.Is(err, consensus.ErrNoLeader), errors.Is(err, errNoCluster):
		code = 503
	case errors.Is(err, consensus.ErrConflict):
		code = 409
	case errors.Is(err, consensus.ErrNotFound):
		code = 404
	case errors.Is(err, errUnreachable):
		code = 502
	}
	writeJSON(w, code, map[string]string{"error": secret.RedactText(err.Error())})
}

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

func (a *App) webHandler() http.Handler {
	m := http.NewServeMux()
	public := func(p string, h handler) {
		m.HandleFunc(strings.Replace(p, " ", " /api/v1", 1), func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" && !sameOrigin(r) {
				writeErr(w, fail(403, "Cross-site request refused"))
				return
			}
			v, err := h(w, r)
			if err != nil {
				writeErr(w, err)
			} else if v != nil {
				writeJSON(w, 200, v)
			}
		})
	}
	need := func(role, p string, h handler) {
		public(p, func(w http.ResponseWriter, r *http.Request) (any, error) {
			if a.C() == nil {
				return nil, fail(503, errNoCluster.Error())
			}
			pr, ok := a.authenticate(w, r)
			if !ok {
				return nil, fail(401, "Sign in to continue")
			}
			if r.Method != "GET" && !pr.Token && !secret.Equal(r.Header.Get("X-CSRF-Token"), pr.CSRF) {
				return nil, fail(403, "The page is out of date. Reload it and try again")
			}
			if rank[pr.Role] < rank[role] {
				return nil, fail(403, "Your account does not have permission to do this")
			}
			if scopePolicyPath(r.URL.Path) && !a.policyExists(requestedPolicy(r)) {
				return nil, consensus.ErrNotFound
			}
			a.uiSeen.Store(time.Now().UnixMilli())
			return h(w, r.WithContext(context.WithValue(r.Context(), prinKey{}, pr)))
		})
	}
	a.setupRoutes(public)
	a.apiRoutes(public, need)
	a.policyRoutes(need)
	a.migrationRoutes(need)
	need(model.RoleAdmin, "POST /setup/recover", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		a.setup.mu.Lock()
		if a.setup.busy {
			a.setup.mu.Unlock()
			return nil, fail(409, "Setup is still running")
		}
		a.setup.busy = true
		a.setup.mu.Unlock()
		defer func() { a.setup.mu.Lock(); a.setup.busy = false; a.setup.mu.Unlock() }()
		if err := a.finishSetupRecovery(r.Context()); err != nil {
			return nil, err
		}
		a.setup.mu.Lock()
		a.setup.Done, a.setup.Error, a.setup.code = true, "", ""
		a.setup.mu.Unlock()
		os.Remove(a.file("setup-code"))
		return map[string]bool{"ok": true}, nil
	})
	m.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { writeErr(w, fail(404, "Unknown address")) })
	m.Handle("/", assets())
	return secureHeaders(m)
}

func sameOrigin(r *http.Request) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

func secureHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x := w.Header()
		x.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		x.Set("X-Content-Type-Options", "nosniff")
		x.Set("X-Frame-Options", "DENY")
		x.Set("Referrer-Policy", "no-referrer")
		x.Set("Strict-Transport-Security", "max-age=31536000")
		x.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.ServeHTTP(w, r)
	})
}

func assets() http.Handler {
	sub, _ := fs.Sub(web.Assets, "dist")
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if _, err := fs.Stat(sub, p); p == "" || err != nil {
			if path.Ext(p) != "" {
				http.NotFound(w, r)
				return
			}
			b, _ := fs.ReadFile(sub, "index.html")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(b)
			return
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

func (a *App) setupRoutes(public func(string, handler)) {
	public("GET /health", func(http.ResponseWriter, *http.Request) (any, error) {
		return map[string]any{"ok": true, "version": brand.Version, "setup": a.C() == nil}, nil
	})
	public("GET /setup/status", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		s := a.setup
		s.mu.Lock()
		defer s.mu.Unlock()
		verified := a.setupMembershipVerified()
		recovery := a.setupRecoveryRequired() || a.residualIdentity() || a.Cfg.ClusterID != "" && !verified
		out := map[string]any{"product": brand.Name, "version": brand.Version, "needed": a.C() == nil && !s.Done && !recovery, "member": a.Cfg.ClusterID != "", "busy": s.busy, "verifiedMember": verified, "recoveryRequired": recovery}
		// Progress is visible only to whoever holds the setup code or is on this machine.
		if s.busy || s.Error != "" || s.Done {
			out["steps"], out["error"], out["done"] = s.Steps, s.Error, s.Done
		}
		return out, nil
	})
	guard := func(h handler) handler {
		return func(w http.ResponseWriter, r *http.Request) (any, error) {
			if a.setupRecoveryRequired() || a.residualIdentity() {
				return nil, fail(409, "Incomplete enrollment requires recovery before setup can run")
			}
			if a.C() != nil || a.Cfg.ClusterID != "" {
				return nil, fail(409, "This node is already set up")
			}
			if !a.limiter.allow("setup|"+clientIP(r), 40, time.Minute) {
				return nil, fail(429, "Too many attempts. Wait a minute")
			}
			if !a.setup.check(r.Header.Get("X-Setup-Code")) {
				if !a.limiter.allow("setupcode|"+clientIP(r), 8, 10*time.Minute) {
					return nil, fail(429, "Too many wrong codes. Wait ten minutes")
				}
				return nil, fail(401, "The setup code is not correct")
			}
			return h(w, r)
		}
	}
	public("GET /setup/inspect", guard(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		target, err := a.migrationTarget()
		if err != nil {
			return nil, err
		}
		return map[string]any{"machine": a.inspect(r.Context()), "discovered": a.discoveredList(), "migrationTarget": target}, nil
	}))
	public("POST /setup/adguard-check", guard(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[SetupRequest](r)
		if err != nil {
			return nil, err
		}
		if q.AGHDir != "" {
			f, err := agh.At(r.Context(), q.AGHDir)
			if err != nil {
				return nil, err
			}
			if q.AGHURL == "" {
				q.AGHURL = f.URL
			}
		}
		if !isLocalURL(q.AGHURL) {
			return nil, fail(400, "Enter a web address such as http://127.0.0.1:3000")
		}
		c := agh.New(q.AGHURL, q.AGHUser, q.AGHPassword)
		s, err := c.Status(r.Context())
		if err != nil {
			return nil, err
		}
		if !agh.AtLeast(s.Version, agh.MinVersion) {
			return nil, fmt.Errorf("AdGuard Home %s is too old. Version %s or newer is required", s.Version, agh.MinVersion)
		}
		all, err := agh.ReadAll(r.Context(), c)
		return map[string]any{"version": s.Version, "url": q.AGHURL, "sections": all}, err
	}))
	public("POST /setup/join-preview", guard(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[SetupRequest](r)
		if err != nil {
			return nil, err
		}
		return a.previewJoin(r.Context(), q)
	}))
	public("POST /setup/run", guard(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[SetupRequest](r)
		if err != nil {
			return nil, err
		}
		if err = validateSetupIntent(q); err != nil {
			return nil, fail(400, err.Error())
		}
		if err = a.reserveSetup(); err != nil {
			return nil, fail(409, err.Error())
		}
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, 25*time.Minute)
			defer cancel()
			if err := a.runSetup(ctx, q); err != nil {
				a.Log.Error("setup failed", "error", secret.RedactText(err.Error()))
			}
		}()
		return map[string]bool{"started": true}, nil
	}))
}

type nodeView struct {
	model.Node
	Leader  bool               `json:"leader"`
	Self    bool               `json:"self"`
	Online  bool               `json:"online"`
	Live    *Live              `json:"live"` // last report; historical when offline
	SeenAt  int64              `json:"seenAt"`
	Error   string             `json:"error,omitempty"`
	RTT     int64              `json:"rttUs"`
	SkewMs  int64              `json:"skewMs"`
	Applied *model.ApplyStatus `json:"applied"`
	Lag     int64              `json:"lag"` // log entries behind the leader, -1 when unknown
}

func (a *App) nodeViews() []nodeView {
	out := []nodeView{}
	leader := ""
	if c := a.C(); c != nil {
		leader = c.Leader()
	}
	a.read(func(s *model.State) {
		for _, n := range s.Nodes {
			v := nodeView{Node: *n, Leader: n.ID == leader, Self: n.ID == a.Cfg.NodeID, Lag: -1}
			if x := s.Status[n.ID]; x != nil {
				y := *x
				v.Applied = &y
			}
			out = append(out, v)
		}
	})
	var head uint64
	for i := range out {
		p, ok := a.peerState(out[i].ID)
		out[i].Online, out[i].Live, out[i].SeenAt, out[i].Error, out[i].RTT, out[i].SkewMs = ok, p.Live, p.At, p.Error, p.RTT, p.SkewMs
		if out[i].Leader && p.Live != nil {
			head = p.Live.Raft.LastIndex
		}
	}
	for i := range out {
		if out[i].Online && head > 0 {
			out[i].Lag = max(0, int64(head)-int64(out[i].Live.Raft.AppliedIndex))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].JoinedAt.Before(out[j].JoinedAt) })
	return out
}

func (a *App) clusterView() map[string]any {
	c := a.C()
	var cl model.Cluster
	voters, rev := 0, uint64(0)
	a.read(func(s *model.State) { cl, voters, rev = s.Cluster, s.Voters(), s.Revision })
	online, votersOn := 0, 0
	for _, n := range a.nodeViews() {
		if n.Online {
			online++
			if n.Role == model.RoleVoter {
				votersOn++
			}
		}
	}
	return map[string]any{"id": cl.ID, "name": cl.Name, "createdAt": cl.CreatedAt, "generation": cl.Generation, "leader": c.Leader(), "self": a.Cfg.NodeID, "voters": voters, "votersOnline": votersOn,
		"quorum": voters/2 + 1, "tolerates": max(0, (voters-1)/2), "writable": c.Leader() != "", "online": online, "nodes": len(a.nodeIDs()), "revision": rev, "raft": c.Info(), "version": brand.Version}
}

func vipViews(a *App) []map[string]any {
	ns := a.nodeViews()
	out := []map[string]any{}
	a.read(func(s *model.State) {
		for _, v := range s.VIPs {
			own, dup := []string{}, false
			for _, n := range ns {
				if n.Online && slices.Contains(n.Live.VIP.Owned, v.ID) {
					own = append(own, n.ID)
				}
				dup = dup || n.Online && slices.Contains(n.Live.VIP.Duplicate, v.ID)
			}
			x := *v
			x.Members = slices.Clone(v.Members)
			out = append(out, map[string]any{"vip": x, "owners": own, "duplicate": dup || len(own) > 1})
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i]["vip"].(model.VIP).Address < out[j]["vip"].(model.VIP).Address })
	return out
}

func qInt(r *http.Request, k string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(k), 10, 64)
	return n
}

func (a *App) knownNode(id string) error {
	if !slices.Contains(a.nodeIDs(), id) {
		return consensus.ErrNotFound
	}
	return nil
}

func publicSettings(s model.Settings) model.Settings {
	s.Channels = append([]model.Channel{}, s.Channels...) // never null, which the interface could not list
	for i := range s.Channels {
		s.Channels[i].Events = append([]string{}, s.Channels[i].Events...)
		s.Channels[i].To = append([]string{}, s.Channels[i].To...)
		if s.Channels[i].SecretSealed != "" {
			s.Channels[i].SecretSealed = secret.Mask
		}
	}
	return s
}

type tagged[T any] struct {
	Items   []T                 `json:"items"`
	Missing []map[string]string `json:"missing"` // nodes that could not answer
}

func collect[T any](rs []Reply[[]T], less func(a, b T) bool, limit int) tagged[T] {
	out := tagged[T]{Items: []T{}, Missing: []map[string]string{}}
	for _, r := range rs {
		if !r.OK {
			out.Missing = append(out.Missing, map[string]string{"node": r.Node, "name": r.Name, "error": r.Error})
			continue
		}
		out.Items = append(out.Items, r.Data...)
	}
	sort.SliceStable(out.Items, func(i, j int) bool { return less(out.Items[i], out.Items[j]) })
	if limit > 0 && len(out.Items) > limit {
		out.Items = out.Items[:limit]
	}
	return out
}

func (a *App) queries(r *http.Request, f store.QueryFilter) tagged[store.Query] {
	rs := fan[[]store.Query](a, r.Context(), f.Nodes, "queries", f)
	for i := range rs {
		for j := range rs[i].Data {
			rs[i].Data[j].Node = rs[i].Node
		}
	}
	return collect(rs, func(a, b store.Query) bool { return a.TS > b.TS }, f.Limit)
}

func filterFrom(r *http.Request) store.QueryFilter {
	q := r.URL.Query()
	f := store.QueryFilter{Client: q.Get("client"), Domain: q.Get("domain"), Type: q.Get("type"), Decision: q.Get("decision"), RCode: q.Get("rcode"), Category: q.Get("category"),
		From: qInt(r, "from"), To: qInt(r, "to"), Before: qInt(r, "before"), Limit: int(qInt(r, "limit"))}
	if n := q.Get("node"); n != "" {
		f.Nodes = strings.Split(n, ",")
	}
	if f.Limit <= 0 || f.Limit > 5000 {
		f.Limit = 200
	}
	return f
}

func (a *App) apiRoutes(public func(string, handler), need func(string, string, handler)) {
	const V, O, A = model.RoleViewer, model.RoleOperator, model.RoleAdmin
	type M = map[string]any
	okay := M{"ok": true}

	public("POST /auth/login", func(w http.ResponseWriter, r *http.Request) (any, error) {
		if a.C() == nil {
			return nil, fail(503, errNoCluster.Error())
		}
		q, err := body[struct{ User, Password, Code string }](r)
		if err != nil {
			return nil, err
		}
		if !a.limiter.allow("login|"+clientIP(r), 15, 5*time.Minute) || !a.limiter.allow("user|"+q.User, 30, 15*time.Minute) {
			return nil, fail(429, "Too many attempts. Wait a few minutes")
		}
		u, ok := a.user(q.User)
		h := u.PasswordHash
		if !ok {
			h = dummyHash
		}
		if !CheckPassword(h, q.Password) || !ok {
			if a.limiter.allow("loginevent|"+clientIP(r), 1, 10*time.Minute) {
				a.event("security.login", "security", "warning", "A sign-in attempt failed", "It came from "+clientIP(r)+".", clientIP(r))
			}
			return nil, fail(401, "The user name or password is not correct")
		}
		if u.MFASealed != "" {
			if q.Code == "" {
				return M{"mfa": true}, nil
			}
			if !a.checkMFA(r.Context(), u, q.Code) {
				return nil, fail(401, "The code is not correct or was already used")
			}
			u, _ = a.user(q.User)
		}
		csrf, err := a.startSession(w, r, u)
		return M{"user": u.Name, "role": u.Role, "csrf": csrf}, err
	})
	need(V, "GET /auth/me", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		p := principalOf(r)
		u, _ := a.user(p.User)
		return M{"user": p.User, "role": p.Role, "csrf": p.CSRF, "mfa": u.MFASealed != "", "recovery": len(u.MFARecovery), "session": p.Session, "self": a.Cfg.NodeID, "product": brand.Name, "version": brand.Version}, nil
	})
	need(V, "POST /auth/logout", func(w http.ResponseWriter, r *http.Request) (any, error) {
		a.setCookie(w, "", time.Unix(1, 0))
		return okay, a.DB.Exec("DELETE FROM sessions WHERE id=?", principalOf(r).Session)
	})
	need(V, "POST /auth/password", func(w http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Current, New string }](r)
		if err != nil {
			return nil, err
		}
		u, ok := a.user(principalOf(r).User)
		if !ok || !a.limiter.allow("pw|"+u.Name, 6, 10*time.Minute) || !CheckPassword(u.PasswordHash, q.Current) {
			return nil, fail(403, "The current password is not correct")
		}
		if err = validatePassword(q.New); err != nil {
			return nil, err
		}
		u.PasswordHash = HashPassword(q.New)
		u.Epoch++
		if _, err = a.propose(r.Context(), "user.put", principalOf(r).who(), u); err != nil {
			return nil, err
		}
		csrf, err := a.startSession(w, r, u)
		return M{"csrf": csrf}, err
	})
	need(V, "POST /auth/mfa/start", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if principalOf(r).Token {
			return nil, fail(403, "API tokens cannot do this")
		}
		key, uri := newMFA(principalOf(r).User, brand.Name)
		s, err := secret.Seal(a.ckey, "mfa", key)
		return M{"uri": uri, "pending": s}, err
	})
	need(V, "POST /auth/mfa/enable", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Pending, Code string }](r)
		if err != nil {
			return nil, err
		}
		u, ok := a.user(principalOf(r).User)
		if !ok {
			return nil, fail(403, "Unknown user")
		}
		u.MFASealed = q.Pending
		if !a.checkMFA(r.Context(), model.User{Name: u.Name, MFASealed: q.Pending}, q.Code) {
			return nil, fail(400, "The code is not correct. Check the clock on your phone")
		}
		codes := []string{}
		u.MFARecovery = nil
		for range 8 {
			c := strings.ToUpper(secret.Token(8))
			codes = append(codes, c)
			u.MFARecovery = append(u.MFARecovery, secret.Hash(c))
		}
		_, err = a.propose(r.Context(), "user.put", principalOf(r).who(), u)
		return M{"recovery": codes}, err
	})
	need(V, "POST /auth/mfa/disable", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Password string }](r)
		if err != nil {
			return nil, err
		}
		u, ok := a.user(principalOf(r).User)
		if !ok || !a.limiter.allow("pw|"+u.Name, 6, 10*time.Minute) || !CheckPassword(u.PasswordHash, q.Password) {
			return nil, fail(403, "The password is not correct")
		}
		u.MFASealed, u.MFARecovery = "", nil
		_, err = a.propose(r.Context(), "user.put", principalOf(r).who(), u)
		return okay, err
	})
	need(A, "GET /sessions", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return fan[[]Session](a, r.Context(), nil, "sessions", nil), nil
	})
	need(A, "DELETE /sessions/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		_, err := a.propose(r.Context(), "session.revoke", principalOf(r).who(), consensus.Key{ID: r.PathValue("id"), Expiry: time.Now().Add(400 * 24 * time.Hour)})
		return okay, err
	})

	// Users and API tokens.
	need(A, "GET /users", func(http.ResponseWriter, *http.Request) (any, error) {
		us, ts := []M{}, []M{}
		a.read(func(s *model.State) {
			for _, u := range s.Users {
				us = append(us, M{"name": u.Name, "role": u.Role, "createdAt": u.CreatedAt, "disabled": u.Disabled, "mfa": u.MFASealed != ""})
			}
			for _, t := range s.APITokens {
				ts = append(ts, M{"id": t.ID, "name": t.Name, "role": t.Role, "createdBy": t.CreatedBy, "createdAt": t.CreatedAt, "expiresAt": t.ExpiresAt})
			}
		})
		sort.Slice(us, func(i, j int) bool { return us[i]["name"].(string) < us[j]["name"].(string) })
		sort.Slice(ts, func(i, j int) bool { return ts[i]["name"].(string) < ts[j]["name"].(string) })
		return M{"users": us, "tokens": ts}, nil
	})
	need(A, "PUT /users/{name}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Role, Password     string
			Disabled, ResetMFA bool
		}](r)
		if err != nil {
			return nil, err
		}
		n := r.PathValue("name")
		if err = validateUserName(n); err != nil {
			return nil, err
		}
		if rank[q.Role] == 0 {
			return nil, fail(400, "Choose a role")
		}
		u := model.User{Name: n, CreatedAt: time.Now().UTC()}
		exists := false
		a.read(func(s *model.State) {
			if x := s.Users[n]; x != nil {
				u, exists = *x, true
			}
		})
		if !exists && q.Password == "" {
			return nil, fail(400, "Set a password for the new user")
		}
		if q.Password != "" {
			if err = validatePassword(q.Password); err != nil {
				return nil, err
			}
			u.PasswordHash = HashPassword(q.Password)
			u.Epoch++
		}
		if q.Role != u.Role || q.Disabled != u.Disabled {
			u.Epoch++
		}
		if q.ResetMFA {
			u.MFASealed, u.MFARecovery = "", nil
		}
		u.Role, u.Disabled = q.Role, q.Disabled
		_, err = a.propose(r.Context(), "user.put", principalOf(r).who(), u)
		return okay, err
	})
	need(A, "DELETE /users/{name}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if r.PathValue("name") == principalOf(r).User {
			return nil, fail(400, "You cannot delete your own account")
		}
		_, err := a.propose(r.Context(), "user.delete", principalOf(r).who(), consensus.Key{ID: r.PathValue("name")})
		return okay, err
	})
	need(A, "POST /api-tokens", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Name, Role string
			Days       int
		}](r)
		if err != nil {
			return nil, err
		}
		if q.Name = strings.TrimSpace(q.Name); q.Name == "" || len(q.Name) > 60 || rank[q.Role] == 0 {
			return nil, fail(400, "A name and a scope are required")
		}
		t := brand.APIKeyPrefix + secret.Token(32)
		x := model.APIToken{ID: secret.ID("key"), Name: q.Name, Hash: secret.Hash(t), Role: q.Role, CreatedBy: principalOf(r).User, CreatedAt: time.Now().UTC()}
		if q.Days > 0 {
			e := x.CreatedAt.AddDate(0, 0, q.Days)
			x.ExpiresAt = &e
		}
		_, err = a.propose(r.Context(), "apitoken.put", principalOf(r).who(), x)
		return M{"token": t, "id": x.ID}, err
	})
	need(A, "DELETE /api-tokens/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		_, err := a.propose(r.Context(), "apitoken.delete", principalOf(r).who(), consensus.Key{ID: r.PathValue("id")})
		return okay, err
	})

	// Cluster and nodes.
	need(V, "GET /overview", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		ns := a.nodeViews()
		evs := collect(fan[[]store.Event](a, r.Context(), nil, "events", page{Limit: 30}), func(x, y store.Event) bool { return x.TS > y.TS }, 30)
		pend := 0
		var plan *model.UpdatePlan
		setupCompleted := false
		setupCompletionReady := false
		a.read(func(s *model.State) {
			setupCompleted = s.SetupCompleted[requestedPolicy(r)]
			setupCompletionReady = s.SetupCompletionReady()
			for _, p := range s.Pending {
				if p.Status == "open" {
					pend++
				}
			}
		})
		plan = a.currentPlan()
		a.updates.mu.Lock()
		up := slices.Clone(a.updates.List)
		a.updates.mu.Unlock()
		return M{"cluster": a.clusterView(), "nodes": ns, "networks": a.serviceNetworks(), "vips": vipViews(a), "events": evs, "pending": pend, "updates": up, "plan": plan, "setupCompleted": setupCompleted, "setupCompletionReady": setupCompletionReady}, nil
	})
	need(A, "POST /setup/complete", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id := requestedPolicy(r)
		exists, ready, completed := false, false, false
		a.read(func(s *model.State) {
			exists = s.Policy(id) != nil
			ready = s.SetupCompletionReady()
			completed = s.SetupCompleted[id]
		})
		if !exists {
			return nil, fail(404, "Unknown DNS policy")
		}
		if completed {
			return okay, nil
		}
		if !ready {
			return nil, fail(409, "Upgrade every cluster member to 1.1.7 or newer first")
		}
		_, err := a.propose(r.Context(), "setup.complete", principalOf(r).who(), consensus.Key{ID: id})
		return okay, err
	})
	need(V, "GET /cluster", func(http.ResponseWriter, *http.Request) (any, error) {
		return M{"cluster": a.clusterView(), "nodes": a.nodeViews(), "vips": vipViews(a), "discovered": a.openNodes(), "autoVoters": a.settings().AutoVoters}, nil
	})
	need(A, "POST /cluster/rename", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Name string }](r)
		if err != nil {
			return nil, err
		}
		if q.Name = strings.TrimSpace(q.Name); q.Name == "" || len(q.Name) > 60 {
			return nil, fail(400, "Use a name of up to 60 characters")
		}
		_, err = a.propose(r.Context(), "cluster.rename", principalOf(r).who(), consensus.Key{ID: q.Name})
		return okay, err
	})
	need(A, "POST /cluster/transfer", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Node string }](r)
		if err != nil {
			return nil, err
		}
		if !a.peerHealthy(q.Node) {
			return nil, fail(409, "That node is not reachable")
		}
		return okay, a.transfer(r.Context(), q.Node)
	})
	need(A, "GET /enroll-tokens", func(http.ResponseWriter, *http.Request) (any, error) {
		out := []M{}
		a.read(func(s *model.State) {
			for _, t := range s.EnrollTokens {
				used := ""
				if n := s.Nodes[t.UsedBy]; n != nil {
					used = n.Name
				} else {
					used = t.UsedBy
				}
				out = append(out, M{"id": t.ID, "createdBy": t.CreatedBy, "createdAt": t.CreatedAt, "expiresAt": t.ExpiresAt, "usedBy": used, "role": t.Role, "policyId": model.PolicyID(t.PolicyID)})
			}
		})
		sort.Slice(out, func(i, j int) bool { return out[i]["createdAt"].(time.Time).After(out[j]["createdAt"].(time.Time)) })
		return out, nil
	})
	need(A, "POST /enroll-tokens", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Minutes       int
			Role          string
			PolicyID      string
			NewPolicyName string
		}](r)
		if err != nil {
			return nil, err
		}
		if q.Role != "" && q.Role != model.RoleVoter && q.Role != model.RoleNonVoter {
			return nil, fail(400, "Unknown role")
		}
		return a.newEnrollToken(r.Context(), principalOf(r).who(), q.Minutes, q.Role, q.PolicyID, q.NewPolicyName)
	})
	need(A, "DELETE /enroll-tokens/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		_, err := a.propose(r.Context(), "enrolltoken.delete", principalOf(r).who(), consensus.Key{ID: r.PathValue("id")})
		return okay, err
	})
	need(V, "GET /nodes", func(http.ResponseWriter, *http.Request) (any, error) { return a.nodeViews(), nil })
	need(O, "PATCH /nodes/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[consensus.NodePatch](r)
		if err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		// Only these fields may be set by people; identity fields belong to the nodes.
		p := consensus.NodePatch{ID: id, Name: q.Name, Role: q.Role, RolePinned: q.RolePinned, Maintenance: q.Maintenance, LocalSections: q.LocalSections}
		if (p.Name != nil || p.Role != nil || p.RolePinned != nil || p.LocalSections != nil) && principalOf(r).Role != A {
			return nil, fail(403, "Only an administrator can change this")
		}
		if p.Name != nil {
			if *p.Name = strings.TrimSpace(*p.Name); *p.Name == "" || len(*p.Name) > 64 {
				return nil, fail(400, "Use a name of up to 64 characters")
			}
		}
		if p.LocalSections != nil {
			for _, k := range *p.LocalSections {
				if agh.Find(k) == nil {
					return nil, fail(400, "Unknown section")
				}
			}
		}
		if p.Maintenance != nil {
			why := ""
			if *p.Maintenance {
				why = "manual"
				others := false
				for _, n := range a.nodeViews() {
					others = others || n.ID != id && n.Online && n.Live.AGH.DNSOK && !n.Maintenance
				}
				if !others && r.URL.Query().Get("force") != "1" {
					return nil, fail(409, "No other node is answering DNS, so virtual addresses would stop working")
				}
			}
			p.MaintenanceWhy = &why
		}
		_, err = a.propose(r.Context(), "node.patch", principalOf(r).who(), p)
		return okay, err
	})
	need(A, "DELETE /nodes/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		id := r.PathValue("id")
		if err := a.knownNode(id); err != nil {
			return nil, err
		}
		if id == a.C().Leader() {
			return nil, fail(409, "Transfer leadership to another node before removing the leader")
		}
		// Tell a reachable node first; it cannot authenticate any more once the change is committed.
		c, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		told := a.call(c, id, "removed", nil, nil) == nil
		cancel()
		_, err := a.propose(r.Context(), "node.remove", principalOf(r).who(), consensus.Key{ID: id})
		return M{"ok": true, "informed": told}, err
	})
	need(O, "GET /nodes/{id}/logs/{unit}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var s string
		if err := a.knownNode(r.PathValue("id")); err != nil {
			return nil, err
		}
		err := a.call(r.Context(), r.PathValue("id"), "logs", M{"unit": r.PathValue("unit"), "lines": qInt(r, "lines")}, &s)
		return M{"text": s}, err
	})
	need(V, "GET /nodes/{id}/resolver-history", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var out resolverHistoryReply
		hours := min(int64(168), max(int64(1), qInt(r, "hours")))
		err := a.call(r.Context(), r.PathValue("id"), "resolver.history", M{"hours": hours}, &out)
		return out, err
	})
	need(V, "GET /nodes/{id}/metrics", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		out := []json.RawMessage{}
		if err := a.knownNode(r.PathValue("id")); err != nil {
			return nil, err
		}
		err := a.call(r.Context(), r.PathValue("id"), "metrics", M{"from": time.Now().Add(-time.Duration(max(1, qInt(r, "hours"))) * time.Hour).UnixMilli(), "points": 240}, &out)
		return out, err
	})
	// Fixed node actions. The method and parameters come from this table, not from the request.
	act := func(role, name, method string, keys ...string) {
		need(role, "POST /nodes/{id}/"+name, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			id := r.PathValue("id")
			if err := a.knownNode(id); err != nil {
				return nil, err
			}
			q, err := body[map[string]string](r)
			if err != nil {
				return nil, err
			}
			in := map[string]string{}
			for _, k := range keys {
				in[k] = q[k]
			}
			var out any
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
			defer cancel()
			if err = a.call(ctx, id, method, in, &out); err != nil {
				return nil, err
			}
			a.audit(r, "node."+name, id+" "+in["unit"]+" "+in["action"]+" "+in["name"])
			return M{"result": out}, nil
		})
	}
	act(O, "service", "service", "unit", "action")
	act(O, "sync", "sync.run")
	act(O, "flush", "resolver.flush", "name")
	act(A, "rotate-certificate", "cert.rotate")
	act(A, "adguard-credentials", "agh.credentials")
	act(A, "adguard-login", "agh.login", "user", "password")
	act(A, "adguard-backups", "agh.backups")
	act(A, "adguard-backup", "agh.backup")
	act(A, "adguard-restore", "agh.restore", "name")

	// Configuration.
	need(V, "GET /config", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		out := M{}
		titles := M{resolverSection: title(resolverSection)}
		for _, s := range agh.Sections {
			titles[s.Key] = s.Title
		}
		a.read(func(s *model.State) {
			p := s.Policy(requestedPolicy(r))
			if p == nil {
				return
			}
			overrides := map[string]map[string]model.Section{}
			pending := map[string]*model.Pending{}
			status := map[string]*model.ApplyStatus{}
			for _, id := range s.PolicyNodes(p.ID) {
				if x := s.Overrides[id]; x != nil {
					overrides[id] = x
				}
				if x := s.Status[id]; x != nil {
					status[id] = x
				}
			}
			for id, x := range s.Pending {
				if model.PolicyID(x.PolicyID) == p.ID {
					pending[id] = x
				}
			}
			b, _ := json.Marshal(M{"policyId": p.ID, "policyName": p.Name, "revision": p.Revision, "sections": p.Sections, "overrides": overrides, "pending": pending, "status": status, "driftPolicy": s.Settings.DriftPolicy, "titles": titles})
			_ = json.Unmarshal(b, &out)
		})
		return out, nil
	})
	need(V, "GET /config/capabilities", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return M{"minimum": agh.MinVersion, "matrix": agh.Capabilities}, nil
	})
	need(O, "POST /config", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Base    map[string]uint64
			Changes map[string]json.RawMessage
			Message string
		}](r)
		if err != nil {
			return nil, err
		}
		return a.change(r, q.Base, q.Changes, q.Message, map[bool]string{true: "api", false: "ui"}[principalOf(r).Token])
	})
	need(V, "GET /config/history", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		out := []M{}
		a.read(func(s *model.State) {
			p := s.Policy(requestedPolicy(r))
			if p == nil {
				return
			}
			for i := len(p.History) - 1; i >= 0; i-- {
				h := p.History[i]
				out = append(out, M{"revision": h.Revision, "at": h.At, "by": h.By, "origin": h.Origin, "message": h.Message, "source": h.Source, "changed": h.Changed})
			}
		})
		return out, nil
	})
	need(V, "GET /config/history/{rev}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		n, _ := strconv.ParseUint(r.PathValue("rev"), 10, 64)
		var out json.RawMessage
		a.read(func(s *model.State) {
			p := s.Policy(requestedPolicy(r))
			if p == nil {
				return
			}
			for _, h := range p.History {
				if h.Revision == n {
					out, _ = json.Marshal(h)
				}
			}
		})
		if out == nil {
			return nil, fail(404, "That revision is no longer kept")
		}
		return out, nil
	})
	need(A, "POST /config/rollback", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Revision uint64 }](r)
		if err != nil {
			return nil, err
		}
		target := map[string]json.RawMessage{}
		found := false
		a.read(func(s *model.State) {
			p := s.Policy(requestedPolicy(r))
			if p == nil {
				return
			}
			for k, v := range p.Sections {
				target[k] = v.Value
			}
			for i := len(p.History) - 1; i >= 0; i-- { // walk back from now, undoing each revision
				h := p.History[i]
				if h.Revision == q.Revision {
					found = true
					break
				}
				for k, v := range h.Before {
					target[k] = v
				}
			}
		})
		if !found {
			return nil, fail(404, "That revision is no longer kept")
		}
		return a.change(r, nil, target, fmt.Sprintf("Rolled back to revision %d", q.Revision), "rollback")
	})
	need(O, "POST /config/pending/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Action string }](r)
		if err != nil {
			return nil, err
		}
		var p model.Pending
		var cur uint64
		over := false
		a.read(func(s *model.State) {
			if x := s.Pending[r.PathValue("id")]; x != nil && model.PolicyID(x.PolicyID) == requestedPolicy(r) {
				p, cur = *x, s.Policy(x.PolicyID).Sections[x.Section].Revision
				_, over = s.Overrides[x.Node][x.Section]
			}
		})
		if p.ID == "" || p.Status != "open" {
			return nil, fail(409, "This change has already been resolved")
		}
		w := principalOf(r).who()
		switch q.Action {
		case "accept":
			if over {
				_, err = a.propose(r.Context(), "override.put", w, consensus.Override{PolicyID: requestedPolicy(r), Node: p.Node, Section: p.Section, Value: p.LocalValue})
				if err == nil {
					_, err = a.propose(r.Context(), "pending.resolve", w, consensus.Resolve{ID: p.ID, Status: "accepted"})
				}
				return okay, err
			}
			if cur != p.ClusterRev {
				return nil, fail(409, "The cluster value changed again. Review the updated difference")
			}
			_, err = a.propose(r.Context(), "config.propose", w, consensus.Propose{PolicyID: p.PolicyID, ExpectedNode: p.Node, Base: map[string]uint64{p.Section: cur}, Changes: map[string]json.RawMessage{p.Section: p.LocalValue}, Pending: p.ID,
				Message: title(p.Section) + " accepted from " + a.nodeName(p.Node), Source: "import"})
		case "override":
			if _, err = a.propose(r.Context(), "override.put", w, consensus.Override{PolicyID: requestedPolicy(r), Node: p.Node, Section: p.Section, Value: p.LocalValue}); err == nil {
				_, err = a.propose(r.Context(), "pending.resolve", w, consensus.Resolve{ID: p.ID, Status: "accepted"})
			}
		case "reject":
			_, err = a.propose(r.Context(), "pending.resolve", w, consensus.Resolve{ID: p.ID, Status: "rejected"})
		default:
			err = fail(400, "Choose accept, override or reject")
		}
		return okay, err
	})
	need(O, "PUT /config/overrides/{node}/{section}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		v, err := body[json.RawMessage](r)
		if err != nil {
			return nil, err
		}
		if v, err = normalizeSection(r.PathValue("section"), v); err != nil {
			return nil, err
		}
		_, err = a.propose(r.Context(), "override.put", principalOf(r).who(), consensus.Override{PolicyID: requestedPolicy(r), Node: r.PathValue("node"), Section: r.PathValue("section"), Value: v})
		return okay, err
	})
	need(O, "DELETE /config/overrides/{node}/{section}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if requestedPolicy(r) != model.DefaultPolicyID {
			return nil, fail(400, "Only the default policy supports overrides")
		}
		_, err := a.propose(r.Context(), "override.delete", principalOf(r).who(), consensus.Override{PolicyID: requestedPolicy(r), Node: r.PathValue("node"), Section: r.PathValue("section")})
		return okay, err
	})

	// Synchronization.
	need(V, "GET /sync", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		rs := fan[[]store.SyncTx](a, r.Context(), nil, "sync.list", page{Before: qInt(r, "before"), Limit: 100})
		for i := range rs {
			rs[i].Data = slices.DeleteFunc(rs[i].Data, func(t store.SyncTx) bool { return model.PolicyID(t.PolicyID) != requestedPolicy(r) })
		}
		return collect(rs, func(x, y store.SyncTx) bool { return x.Started > y.Started }, 100), nil
	})
	need(V, "GET /sync/{node}/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var t store.SyncTx
		if err := a.knownNode(r.PathValue("node")); err != nil {
			return nil, err
		}
		return &t, a.call(r.Context(), r.PathValue("node"), "sync.get", page{ID: r.PathValue("id")}, &t)
	})
	need(O, "POST /sync/run", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return policyFan[bool](a, r, "sync.run", nil), nil
	})

	// Queries.
	need(V, "GET /queries", func(_ http.ResponseWriter, r *http.Request) (any, error) { return a.queries(r, filterFrom(r)), nil })
	need(V, "GET /queries/export", func(w http.ResponseWriter, r *http.Request) (any, error) {
		f := filterFrom(r)
		if qInt(r, "limit") == 0 {
			f.Limit = 5000
		}
		t := a.queries(r, f)
		name := brand.Short + "-queries-" + time.Now().Format("20060102-150405")
		if r.URL.Query().Get("format") == "json" {
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
			return t, nil
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		c := csv.NewWriter(w)
		_ = c.Write([]string{"time", "node", "client", "client_name", "domain", "type", "rcode", "decision", "category", "rule", "list", "duration_ms", "upstream", "cached", "dnssec"})
		for _, q := range t.Items {
			_ = c.Write([]string{time.UnixMilli(q.TS).UTC().Format(time.RFC3339Nano), a.nodeName(q.Node), cell(q.Client), cell(q.ClientName), cell(q.Domain), q.Type, q.RCode, q.Decision, q.Category, cell(q.Rule), cell(q.List), fmt.Sprintf("%.3f", float64(q.Micros)/1000), cell(q.Upstream), strconv.FormatBool(q.Cached), strconv.FormatBool(q.DNSSEC)})
		}
		c.Flush()
		return nil, nil
	})
	need(V, "GET /queries/stream", a.streamQueries)
	need(V, "GET /events/stream", a.streamEvents)

	// Filtering, records, clients.
	need(V, "GET /filters", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return M{"nodes": policyFan[agh.FilterStatus](a, r, "filters", nil), "presets": security.Presets}, nil
	})
	need(V, "GET /filters/catalog", func(_ http.ResponseWriter, _ *http.Request) (any, error) {
		return catalogView(), nil
	})
	need(O, "POST /filters/refresh", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return policyFan[M](a, r, "filters.refresh", nil), nil
	})
	need(O, "POST /filters/validate", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ URL string }](r)
		if err != nil {
			return nil, err
		}
		return a.validateFeed(r.Context(), q.URL, requestedPolicy(r))
	})
	need(V, "GET /filters/check", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q := url.Values{"name": {r.URL.Query().Get("name")}}
		if c := r.URL.Query().Get("client"); c != "" {
			q.Set("client", c)
		}
		return a.checkPolicyDomain(r.Context(), requestedPolicy(r), q.Encode())
	})
	need(V, "GET /services", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var v struct {
			Services []struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Group string `json:"group_id"`
			} `json:"blocked_services"`
		}
		return &v, a.client().Do(r.Context(), "GET", "/blocked_services/all", nil, &v)
	})
	need(V, "GET /clients/discovered", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return policyFan[M](a, r, "clients.auto", nil), nil
	})

	// Security, history.
	need(V, "GET /events", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return collect(fan[[]store.Event](a, r.Context(), nil, "events", page{Class: r.URL.Query().Get("class"), Before: qInt(r, "before"), Limit: 200}), func(x, y store.Event) bool { return x.TS > y.TS }, 200), nil
	})
	need(O, "GET /audit", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return a.DB.Audits(r.Context(), qInt(r, "before"), 200)
	})

	// Virtual addresses.
	need(V, "GET /networks", func(_ http.ResponseWriter, r *http.Request) (any, error) { return a.serviceNetworks(), nil })
	need(A, "PUT /networks/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if !a.networkReady() {
			return nil, fail(409, "Upgrade all nodes to 1.0.6 before changing service networks")
		}
		n, err := body[model.ServiceNetwork](r)
		if err != nil {
			return nil, err
		}
		n.ID = r.PathValue("id")
		if n.ID == "new" {
			n.ID = secret.ID("net")
		} else if _, ok := a.serviceNetworks()[n.ID]; !ok {
			return nil, consensus.ErrNotFound
		}
		_, err = a.propose(r.Context(), "network.put", principalOf(r).who(), n)
		return M{"id": n.ID}, err
	})
	need(A, "DELETE /networks/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		if !a.networkReady() {
			return nil, fail(409, "Upgrade all nodes to 1.0.6")
		}
		_, err := a.propose(r.Context(), "network.delete", principalOf(r).who(), consensus.Key{ID: r.PathValue("id")})
		return okay, err
	})
	need(V, "GET /vips", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		rs := fan[[]store.VIPEvent](a, r.Context(), nil, "vip.events", page{Limit: 100})
		for i := range rs {
			for j := range rs[i].Data {
				rs[i].Data[j].Node = rs[i].Node
			}
		}
		return M{"networks": a.serviceNetworks(), "vips": vipViews(a), "nodes": a.nodeViews(), "events": collect(rs, func(x, y store.VIPEvent) bool { return x.TS > y.TS }, 200)}, nil
	})
	need(A, "PUT /vips/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		v, err := body[model.VIP](r)
		if err != nil {
			return nil, err
		}
		v.ID = r.PathValue("id")
		creating := v.ID == "new"
		if creating {
			v.ID = secret.ID("vip")
		} else if len(v.ID) != 20 || !strings.HasPrefix(v.ID, "vip_") {
			return nil, consensus.ErrNotFound
		}
		nodes := map[string]*model.Node{}
		var networks map[string]model.ServiceNetwork
		var old model.VIP
		var groups []model.VIP
		a.read(func(s *model.State) {
			networks = snapshotNetworks(s)
			if x := s.VIPs[v.ID]; x != nil {
				old = cloneVIP(*x)
			}
			for _, x := range s.VIPs {
				groups = append(groups, cloneVIP(*x))
			}
			for k, n := range s.Nodes {
				x := *n
				nodes[k] = &x
			}
		})
		if v.AutoMembers && !a.autoVIPReady() {
			return nil, fail(409, "Update all cluster nodes before enabling automatic virtual address membership.")
		}
		if err = prepareServiceVIP(&v, old, networks, nodes, groups, creating); err != nil {
			return nil, err
		}
		if err = vip.Validate(&v, nodes); err != nil {
			return nil, err
		}
		if v.NetworkID != "" && !a.networkReady() {
			return nil, fail(409, "Upgrade all nodes to 1.0.6")
		}
		if err = a.vipFits(v); err != nil {
			return nil, err
		}
		if v.NetworkID != "" && v.Enabled && (!old.Enabled || old.NetworkID != v.NetworkID || old.Address != v.Address || !sameVIPBindings(old.Members, v.Members)) {
			if err = a.verifyServiceVIP(r.Context(), v); err != nil {
				return nil, err
			}
		}
		_, err = a.propose(r.Context(), "vip.put", principalOf(r).who(), v)
		return M{"id": v.ID}, err
	})
	need(A, "DELETE /vips/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		_, err := a.propose(r.Context(), "vip.delete", principalOf(r).who(), consensus.Key{ID: r.PathValue("id")})
		return okay, err
	})
	need(O, "POST /vips/{id}/failover", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct{ Node string }](r)
		if err != nil {
			return nil, err
		}
		return a.moveVIP(r.Context(), principalOf(r).who(), r.PathValue("id"), q.Node)
	})

	// Diagnostics.
	need(O, "POST /diagnostics/run", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		var wide []Reply[[]Check]
		ids := a.nodeIDs()
		ch := make(chan Reply[[]Check], len(ids))
		for _, id := range ids {
			go func() {
				x := Reply[[]Check]{Node: id, Name: a.nodeName(id), OK: true}
				c, cancel := context.WithTimeout(r.Context(), 80*time.Second)
				defer cancel()
				if err := a.call(c, id, "diag", nil, &x.Data); err != nil {
					x.OK, x.Error = false, err.Error()
				}
				ch <- x
			}()
		}
		for range ids {
			wide = append(wide, <-ch)
		}
		sort.Slice(wide, func(i, j int) bool { return wide[i].Name < wide[j].Name })
		return M{"at": time.Now().UnixMilli(), "nodes": wide}, nil
	})
	need(O, "POST /diagnostics/lookup", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			LookupRequest
			Node string `json:"node"`
		}](r)
		if err != nil {
			return nil, err
		}
		only := []string{}
		if q.Node != "" {
			only = append(only, q.Node)
		}
		return fan[dnsprobe.Result](a, r.Context(), only, "lookup", q.LookupRequest), nil
	})
	need(A, "GET /diagnostics/bundle", func(w http.ResponseWriter, r *http.Request) (any, error) {
		b, err := a.bundle(r.Context())
		if err != nil {
			return nil, err
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", `attachment; filename="`+brand.Short+`-diagnostics-`+time.Now().Format("20060102-150405")+`.tar.gz"`)
		_, _ = w.Write(b)
		return nil, nil
	})

	// Backups. Files stay on the node that serves this request.
	need(A, "GET /backups", func(http.ResponseWriter, *http.Request) (any, error) {
		return M{"node": a.Cfg.NodeID, "nodeName": a.Cfg.NodeName, "backups": a.backups()}, nil
	})
	need(A, "POST /backups", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Passphrase string
			History    bool
		}](r)
		if err != nil {
			return nil, err
		}
		n, err := a.createBackup(r.Context(), "manual", q.Passphrase, q.History)
		a.audit(r, "backup.create", n)
		return M{"name": n}, err
	})
	need(A, "GET /backups/{name}", func(w http.ResponseWriter, r *http.Request) (any, error) {
		p, err := a.backupPath(r.PathValue("name"))
		if err != nil {
			return nil, err
		}
		a.audit(r, "backup.download", r.PathValue("name"))
		w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("name")+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, p)
		return nil, nil
	})
	need(A, "DELETE /backups/{name}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return okay, a.deleteBackup(r.PathValue("name"))
	})
	need(A, "POST /backups/restore", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Name         string
			Data         string // base64 of an uploaded file, used instead of Name
			Passphrase   string
			Sections     []string // empty only previews
			Settings     bool
			SourcePolicy string
		}](r)
		if err != nil {
			return nil, err
		}
		var man Manifest
		var files map[string][]byte
		if q.Data != "" {
			b, e := base64.StdEncoding.DecodeString(q.Data)
			if e != nil {
				return nil, fail(400, "The uploaded file could not be read")
			}
			man, files, err = openBackupBytes(b, q.Passphrase)
		} else {
			man, files, err = a.openBackup(q.Name, q.Passphrase)
		}
		if err != nil {
			return nil, err
		}
		ex, err := restorePlan(files)
		if err != nil {
			return nil, err
		}
		sources := []M{{"id": model.DefaultPolicyID, "name": "Default"}}
		for id, p := range ex.Policies {
			sources = append(sources, M{"id": id, "name": p.Name})
		}
		source := model.PolicyID(q.SourcePolicy)
		if q.SourcePolicy == "" {
			source = requestedPolicy(r)
			if source != model.DefaultPolicyID && ex.Policies[source] == nil {
				if len(q.Sections) > 0 {
					return nil, fail(400, "Explicitly select a source policy to restore into a different policy")
				}
				source = model.DefaultPolicyID
			}
		}
		if source != model.DefaultPolicyID {
			p := ex.Policies[source]
			if p == nil {
				return nil, fail(400, "This backup has no matching policy; select a source policy")
			}
			ex.Sections = p.Values()
		}
		diff := []Difference{}
		a.read(func(s *model.State) {
			p := s.Policy(requestedPolicy(r))
			if p == nil {
				return
			}
			for k, v := range ex.Sections {
				if c := p.Sections[k]; string(c.Value) != string(v) {
					diff = append(diff, Difference{k, title(k), c.Value, v})
				}
			}
		})
		sort.Slice(diff, func(i, j int) bool { return diff[i].Section < diff[j].Section })
		if len(q.Sections) == 0 && !q.Settings {
			return M{"manifest": man, "differences": diff, "policies": sources, "sourcePolicy": source, "targetPolicy": requestedPolicy(r)}, nil
		}
		ch := map[string]json.RawMessage{}
		for _, k := range q.Sections {
			if v, ok := ex.Sections[k]; ok {
				ch[k] = v
			}
		}
		if q.Settings {
			cur := a.settings()
			ex.Settings.Channels = cur.Channels
			if err = validateSettings(&ex.Settings); err != nil {
				return nil, err
			}
			if _, err = a.propose(r.Context(), "settings.put", principalOf(r).who(), ex.Settings); err != nil {
				return nil, err
			}
		}
		if len(ch) == 0 {
			return okay, nil
		}
		return a.change(r, nil, ch, "Restored from backup of "+man.CreatedAt.Format("2 Jan 2006 15:04"), "restore")
	})

	// Updates.
	need(V, "GET /updates", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 100*time.Second)
		defer cancel()
		return M{"nodes": a.clusterUpdateInventory(ctx, r.URL.Query().Get("refresh") == "1"), "plan": a.currentPlan()}, nil
	})
	need(A, "POST /updates/plan", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Components []string
			AllowMajor bool
		}](r)
		if err != nil {
			return nil, err
		}
		p, err := a.planUpdates(r.Context(), principalOf(r).User, q.Components, q.AllowMajor)
		if err != nil {
			return nil, err
		}
		_, err = a.propose(r.Context(), "plan.put", principalOf(r).who(), p)
		a.audit(r, "update.start", p.ID)
		return p, err
	})
	need(A, "POST /updates/cancel", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		p := a.currentPlan()
		if p == nil || p.Status != "running" {
			return nil, fail(409, "No update is running")
		}
		for _, step := range p.Steps {
			if step.Status == "running" && isOSAction(step.Component) {
				return nil, fail(409, "OS maintenance is running; wait until the current node has recovered")
			}
		}
		p.Status = "cancelled"
		_, err := a.propose(r.Context(), "plan.put", principalOf(r).who(), p)
		a.audit(r, "update.cancel", p.ID)
		return okay, err
	})

	// Settings.
	need(V, "GET /settings", func(http.ResponseWriter, *http.Request) (any, error) {
		return M{"settings": publicSettings(a.settings()), "events": EventKinds, "node": M{"mgmtListen": a.Cfg.MgmtListen, "clusterListen": a.Cfg.ClusterListen, "customCert": a.Cfg.TLSCert != ""}}, nil
	})
	need(A, "PUT /settings", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, err := body[struct {
			Settings model.Settings
			Secrets  map[string]string // channel id → new secret
		}](r)
		if err != nil {
			return nil, err
		}
		if err = validateSettings(&q.Settings); err != nil {
			return nil, err
		}
		old := map[string]string{}
		for _, c := range a.settings().Channels {
			old[c.ID] = c.SecretSealed
		}
		for i := range q.Settings.Channels {
			c := &q.Settings.Channels[i]
			if c.ID == "" {
				id := secret.ID("chan")
				q.Secrets[id] = q.Secrets["new"]
				c.ID = id
			}
			c.SecretSealed = old[c.ID]
			if s := q.Secrets[c.ID]; s != "" {
				if c.SecretSealed, err = secret.Seal(a.ckey, "channel", []byte(s)); err != nil {
					return nil, err
				}
			}
			if err = validateChannel(*c); err != nil {
				return nil, err
			}
		}
		_, err = a.propose(r.Context(), "settings.put", principalOf(r).who(), q.Settings)
		return okay, err
	})
	need(A, "POST /notifications/test/{id}", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		for _, c := range a.settings().Channels {
			if c.ID == r.PathValue("id") {
				ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
				defer cancel()
				return okay, a.notifier.send(ctx, c, store.Event{ID: secret.ID("ev"), TS: time.Now().UnixMilli(), Node: a.Cfg.NodeID, Kind: "test", Severity: "info", Title: "Test message from " + brand.Name, Detail: "Notifications through " + c.Name + " work."})
			}
		}
		return nil, consensus.ErrNotFound
	})
}

// cell keeps spreadsheet programs from running text as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func validateSettings(s *model.Settings) error {
	in := func(n, lo, hi int) bool { return n >= lo && n <= hi }
	switch {
	case !slices.Contains([]string{model.PolicyImport, model.PolicyReview, model.PolicyRestore}, s.DriftPolicy):
		return fail(400, "Choose how direct changes are handled")
	case !in(s.ReconcileSeconds, 5, 3600), !in(s.QueryPollSeconds, 2, 300), !in(s.QueryRetentionDays, 1, 365), !in(s.QueryMaxRows, 1000, 50000000), !in(s.MetricSeconds, 15, 3600), !in(s.MetricRetentionDays, 1, 365),
		!in(s.EventRetentionDays, 1, 1825), !in(s.SyncRetentionDays, 1, 365), !in(s.SessionHours, 1, 24*90), !in(s.NotifyCooldownMin, 1, 1440), !in(s.TunnelUniqueLabels, 10, 5000), !in(s.TunnelLabelLength, 8, 200),
		!in(s.BackupHour, 0, 23), !in(s.BackupKeep, 1, 365), !in(s.UpdateHour, 0, 23), !in(s.UpdateWeekday, 0, 6), !in(s.HistoryRevisions, 10, 1000), len(s.Channels) > 20:
		return fail(400, "A value is outside its allowed range")
	}
	if s.Channels == nil {
		s.Channels = []model.Channel{}
	}
	return nil
}

func (a *App) audit(r *http.Request, op, detail string) {
	p := principalOf(r)
	// Local actions share the table with replicated ones; negative keys keep them apart.
	_ = a.DB.Exec("INSERT INTO audit(idx,ts,actor,node,ip,op,detail,error) VALUES((SELECT min(-1,coalesce(min(idx),0)-1) FROM audit),?,?,?,?,?,?,'')", time.Now().UnixMilli(), p.User, a.Cfg.NodeID, p.IP, op, detail)
}

func (a *App) change(r *http.Request, base map[string]uint64, ch map[string]json.RawMessage, msg, source string) (any, error) {
	if len(ch) == 0 {
		return nil, fail(400, "Nothing to change")
	}
	keys := []string{}
	for k, v := range ch {
		n, err := normalizeSection(k, v)
		if err != nil {
			return nil, fail(400, title(k)+": "+err.Error())
		}
		ch[k] = n
		keys = append(keys, title(k))
	}
	sort.Strings(keys)
	if msg = strings.TrimSpace(msg); msg == "" {
		msg = strings.Join(keys, ", ") + " updated"
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	d, err := a.propose(r.Context(), "config.propose", principalOf(r).who(), consensus.Propose{PolicyID: requestedPolicy(r), Base: base, Changes: ch, Message: msg, Source: source})
	if err != nil {
		return nil, err
	}
	return map[string]any{"revision": d}, nil
}

func (a *App) transfer(ctx context.Context, id string) error {
	c := a.C()
	if c.IsLeader() {
		return c.Transfer(id)
	}
	return a.call(ctx, c.Leader(), "transfer", map[string]string{"id": id}, nil)
}

func (a *App) newEnrollToken(ctx context.Context, w who, minutes int, role, policyID, newPolicyName string) (any, error) {
	minutes = min(max(minutes, 5), 7*24*60)
	key := secret.Token(32)
	newPolicyName = strings.TrimSpace(newPolicyName)
	if newPolicyName != "" {
		if len(newPolicyName) > 64 {
			return nil, fail(400, "Policy name must be at most 64 characters")
		}
		policyID = secret.ID("pol")
	}
	if policyID == model.DefaultPolicyID {
		policyID = ""
	}
	t := model.EnrollToken{PolicyID: policyID, NewPolicyName: newPolicyName, ID: secret.ID("tok"), Hash: secret.Hash(key), Role: role, CreatedBy: w.Name, CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Duration(minutes) * time.Minute)}
	b := tokenBody{ID: t.ID, Key: key}
	a.read(func(s *model.State) {
		c, err := pkiFingerprint(s.Cluster.CACert)
		if err == nil {
			b.CA = c
		}
		b.Addrs = append(b.Addrs, a.Cfg.ClusterAddr)
		for _, n := range s.Nodes {
			if n.ID != a.Cfg.NodeID && len(b.Addrs) < 5 {
				b.Addrs = append(b.Addrs, n.ClusterAddr)
			}
		}
	})
	_, err := a.propose(ctx, "enrolltoken.put", w, t)
	return map[string]any{"token": encodeToken(b), "id": t.ID, "expiresAt": t.ExpiresAt}, err
}

// vipFits checks actual interface inventory. Service VIPs are never compared
// with management addresses. Disabled service VIPs may be staged while links
// are being provisioned.
func (a *App) vipFits(v model.VIP) error {
	network := a.serviceNetworks()[v.NetworkID]
	if v.NetworkID != "" {
		if err := network.CheckVIP(v); err != nil {
			return err
		}
		if !v.Enabled {
			return nil
		}
	}
	_, want, err := net.ParseCIDR(v.Address)
	if err != nil {
		return err
	}
	ip := strings.SplitN(v.Address, "/", 2)[0]
	for _, m := range v.Members {
		p, ok := a.peerState(m.Node)
		if !ok || p.Live == nil {
			if v.NetworkID != "" {
				return fmt.Errorf("%s: service interface status is unavailable; retry when the node returns, or save this VIP disabled", a.nodeName(m.Node))
			}
			continue
		}
		on := false
		for _, i := range p.Live.Interfaces {
			if x := net.ParseIP(i.Address); i.Interface == m.Interface && x != nil && want.Contains(x) && i.Up {
				on = true
			}
			if i.Address == ip && (!slices.Contains(p.Live.VIP.Owned, v.ID) || i.Interface != m.Interface) {
				return fmt.Errorf("%s already uses %s as its own address", a.nodeName(m.Node), ip)
			}
		}
		if v.NetworkID != "" {
			if err := serviceAddressReady(network, m.Node, p.Live.Interfaces); err != nil {
				return fmt.Errorf("%s: %w", a.nodeName(m.Node), err)
			}
		} else if !on {
			return fmt.Errorf("%s is not on interface %s of %s. For another subnet or VLAN, create or select a service network and assign its node interfaces first", v.Address, m.Interface, a.nodeName(m.Node))
		}
	}
	return nil
}

// moveVIP performs a controlled failover to a healthy member.
func (a *App) moveVIP(ctx context.Context, w who, id, to string) (any, error) {
	var v model.VIP
	a.read(func(s *model.State) {
		if x := s.VIPs[id]; x != nil {
			v = *x
			v.Members = slices.Clone(x.Members)
		}
	})
	if v.ID == "" {
		return nil, consensus.ErrNotFound
	}
	p, ok := a.peerState(to)
	if !ok || p.Live == nil || !p.Live.AGH.DNSOK {
		return nil, fail(409, "That node is not answering DNS")
	}
	maint, eligible := false, false
	a.read(func(s *model.State) {
		if n := s.Nodes[to]; n != nil {
			maint = n.Maintenance
			eligible = model.PolicyID(n.PolicyID) == model.PolicyID(v.PolicyID) && (n.PolicyID == "" || (s.Status[to] != nil && model.PolicyID(s.Status[to].PolicyID) == model.PolicyID(n.PolicyID) && s.Status[to].Status == "applied" && s.Status[to].Revision > 0))
		}
	})
	if !eligible {
		return nil, fail(409, "That node has not applied the virtual address’s DNS policy")
	}
	if maint {
		return nil, fail(409, "That node is in maintenance mode")
	}
	if v.NetworkID != "" {
		var result serviceCheck
		if err := a.call(ctx, to, "network.check", serviceCheckRequest{ID: v.NetworkID}, &result); err != nil {
			return nil, err
		}
		if !result.Ready {
			return nil, fail(409, result.Error)
		}
	}
	if err := vip.Prefer(&v, to); err != nil {
		return nil, err
	}
	// A deliberate operator move is a manual placement preference.
	v.ManualPlacement = true
	if _, err := a.propose(ctx, "vip.put", w, v); err != nil {
		return nil, err
	}
	t0 := time.Now()
	owns := func(n string) bool {
		var l Live
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		return a.call(c, n, "status", map[string]bool{"fresh": true}, &l) == nil && slices.Contains(l.VIP.Owned, id)
	}
	if !v.Preempt { // the present owners step aside until the target has taken over
		time.Sleep(1500 * time.Millisecond) // lets the new priorities reach every node
		for _, m := range v.Members {
			if m.Node != to {
				_ = a.call(ctx, m.Node, "vip.yield", map[string]any{"id": id, "on": true}, nil)
			}
		}
		defer func() {
			for _, m := range v.Members {
				if m.Node != to {
					_ = a.call(context.WithoutCancel(ctx), m.Node, "vip.yield", map[string]any{"id": id, "on": false}, nil)
				}
			}
		}()
	}
	for time.Since(t0) < 25*time.Second {
		if owns(to) {
			return map[string]any{"ok": true, "ms": time.Since(t0).Milliseconds()}, nil
		}
		time.Sleep(400 * time.Millisecond)
	}
	return nil, errors.New("the address did not move in time; check the health of the target node")
}

func (a *App) validateFeed(ctx context.Context, u, policyID string) (any, error) {
	x, err := url.Parse(u)
	if err != nil || x.Scheme != "https" && x.Scheme != "http" || x.Host == "" {
		return nil, fail(400, "Enter a web address")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	res, err := publicClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the list could not be downloaded: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("the server answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (64<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 64<<20 {
		return nil, errors.New("the list exceeds the 64 MiB validation limit")
	}
	head := bytes.ToLower(b[:min(len(b), 512)])
	if bytes.Contains(head, []byte("<html")) || bytes.Contains(head, []byte("<!doctype")) {
		return nil, errors.New("that address returns a web page, not a filter list")
	}
	rules, title := 0, ""
	broad := false
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if t, ok := strings.CutPrefix(l, "! Title:"); ok && title == "" {
			title = strings.TrimSpace(t)
		}
		if t, ok := strings.CutPrefix(l, "# Title:"); ok && title == "" {
			title = strings.TrimSpace(t)
		}
		if l != "" && l[0] != '!' && l[0] != '#' && l[0] != '[' {
			rules++
			broad = broad || broadFilterRule(l)
		}
	}
	if rules == 0 {
		return nil, errors.New("the file contains no rules")
	}
	dup := ""
	a.read(func(s *model.State) {
		for _, k := range []string{"blocklists", "allowlists"} {
			var ls []agh.List
			if p := s.Policy(policyID); p != nil {
				_ = json.Unmarshal(p.Sections[k].Value, &ls)
			}
			for _, l := range ls {
				if sameFeed(l.URL, u) {
					dup = l.Name
				}
			}
		}
	})
	return map[string]any{"title": title, "rules": rules, "bytes": len(b), "duplicateOf": dup, "broadRules": broad}, nil
}

// sameFeed treats http and https, and a trailing slash, as the same list.
func sameFeed(a, b string) bool {
	n := func(s string) string {
		return strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(s), "https://"), "http://"), "/")
	}
	return n(a) == n(b)
}

// publicClient refuses redirects to other schemes and limits the total time.
var publicClient = &http.Client{Timeout: 60 * time.Second}

func (a *App) bundle(ctx context.Context) ([]byte, error) {
	files := map[string][]byte{}
	put := func(n string, v any) {
		b, _ := json.MarshalIndent(v, "", " ")
		files[n] = secret.RedactJSON(b)
	}
	put("cluster.json", a.clusterView())
	put("nodes.json", a.nodeViews())
	put("networks.json", a.serviceNetworks())
	put("vips.json", vipViews(a))
	put("settings.json", publicSettings(a.settings()))
	put("events.json", fan[[]store.Event](a, ctx, nil, "events", page{Limit: 500}))
	put("sync.json", fan[[]store.SyncTx](a, ctx, nil, "sync.list", page{Limit: 100}))
	put("checks.json", fan[[]Check](a, ctx, nil, "diag", nil))
	for _, u := range []string{"manager", "adguard", "resolver", "failover"} {
		for _, r := range fan[string](a, ctx, nil, "logs", map[string]any{"unit": u, "lines": 500}) {
			if r.OK {
				files["logs/"+u+"-"+r.Node+".txt"] = []byte(secret.RedactText(r.Data))
			}
		}
	}
	return pack(files)
}

func sse(w http.ResponseWriter) (http.Flusher, bool) {
	f, ok := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	return f, ok
}

// keepAlive ends a stream when its session is revoked and keeps proxies from closing it.
func (a *App) keepAlive(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := a.authenticate(nil, r); !ok {
		return false
	}
	a.uiSeen.Store(time.Now().UnixMilli())
	_, err := io.WriteString(w, ": alive\n\n")
	return err == nil
}

func (a *App) streamEvents(w http.ResponseWriter, r *http.Request) (any, error) {
	f, ok := sse(w)
	if !ok {
		return nil, fail(500, "Streaming is not supported")
	}
	ch, stop := a.hub.subscribe()
	defer stop()
	fmt.Fprint(w, "retry: 3000\n\n")
	f.Flush()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil, nil
		case <-a.ctx.Done():
			return nil, nil
		case <-t.C:
			if !a.keepAlive(w, r) {
				return nil, nil
			}
		case m := <-ch:
			b, _ := json.Marshal(m)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return nil, nil
			}
		}
		f.Flush()
	}
}

// streamQueries merges the live streams of every node. Nodes that drop out are
// announced and retried.
func (a *App) streamQueries(w http.ResponseWriter, r *http.Request) (any, error) {
	f, ok := sse(w)
	if !ok {
		return nil, fail(500, "Streaming is not supported")
	}
	fmt.Fprint(w, "retry: 3000\n\n")
	f.Flush()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	out := make(chan []byte, 512)
	send := func(kind string, v any) {
		b, _ := json.Marshal(v)
		select {
		case out <- []byte("event: " + kind + "\ndata: " + string(b) + "\n\n"):
		case <-ctx.Done():
		default:
		}
	}
	for _, id := range a.nodeIDs() {
		go func() {
			if id == a.Cfg.NodeID {
				ch, stop := a.hub.queries()
				defer stop()
				send("node", map[string]any{"node": id, "connected": true})
				for {
					select {
					case <-ctx.Done():
						return
					case q := <-ch:
						send("query", q)
					}
				}
			}
			for ctx.Err() == nil {
				err := a.followPeer(ctx, id, func(q store.Query) { q.Node = id; send("query", q) }, func() { send("node", map[string]any{"node": id, "connected": true}) })
				send("node", map[string]any{"node": id, "connected": false, "error": errText(err)})
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
			}
		}()
	}
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, nil
		case <-a.ctx.Done():
			return nil, nil
		case b := <-out:
			if _, err := w.Write(b); err != nil {
				return nil, nil
			}
			for len(out) > 0 {
				_, _ = w.Write(<-out)
			}
		case <-t.C:
			if !a.keepAlive(w, r) {
				return nil, nil
			}
		}
		f.Flush()
	}
}

func (a *App) followPeer(ctx context.Context, id string, each func(store.Query), up func()) error {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+id+"/rpc-stream/queries", nil)
	if err != nil {
		return err
	}
	res, err := a.rpcc.Do(req)
	if err != nil {
		return errUnreachable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("the node answered %s", res.Status)
	}
	up()
	d := json.NewDecoder(res.Body)
	for {
		var q store.Query
		if err = d.Decode(&q); err != nil {
			return err
		}
		each(q)
	}
}
