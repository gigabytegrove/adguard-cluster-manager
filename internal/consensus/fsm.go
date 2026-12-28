// Package consensus wraps HashiCorp Raft and the replicated cluster state.
package consensus

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/hashicorp/raft"
)

// Command is one replicated change. Every value that could differ between
// nodes (time, identifiers) is chosen by the proposer so replay is deterministic.
type Command struct {
	Op    string          `json:"op"`
	Actor string          `json:"actor"`
	Node  string          `json:"node"`
	IP    string          `json:"ip,omitempty"`
	At    time.Time       `json:"at"`
	Data  json.RawMessage `json:"data"`
}

type Result struct {
	Index uint64          `json:"index"`
	Data  json.RawMessage `json:"data,omitempty"`
}

var (
	ErrConflict = errors.New("someone else changed this setting first; reload and review the current value")
	ErrNotFound = errors.New("not found")
)

type reply struct {
	data any
	err  error
}

type FSM struct {
	mu      sync.RWMutex
	st      *model.State
	last    *model.State // state saved before a restart, see view
	onApply func(index uint64, c Command, err error)

	cache string
	dirty chan struct{}
}

// NewFSM creates the state machine. cache names a file that keeps the last applied
// state. Raft replays its log only after an election, and an election needs the
// member list for authentication, so without this copy a cluster could not start
// again after every node lost power. It also keeps sign-in and the last
// configuration available while there is no majority.
func NewFSM(cache string, onApply func(uint64, Command, error)) *FSM {
	f := &FSM{st: model.NewState(), onApply: onApply, cache: cache, dirty: make(chan struct{}, 1)}
	if b, err := os.ReadFile(cache); err == nil && cache != "" {
		s := model.NewState()
		if json.Unmarshal(b, s) == nil && s.Cluster.ID != "" {
			f.last = s
		}
	}
	return f
}

// Persist writes the cache after changes until stop closes, then once more.
func (f *FSM) Persist(stop <-chan struct{}) {
	save := func() {
		f.mu.RLock()
		b, err := json.Marshal(f.view())
		f.mu.RUnlock()
		if err == nil {
			_ = secret.WriteFile(f.cache, b, 0o600)
		}
	}
	for {
		select {
		case <-stop:
			select {
			case <-f.dirty:
				save()
			default:
			}
			return
		case <-f.dirty:
			save()
			select { // bursts are written together
			case <-stop:
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
}

// view is the saved state until the replayed log has caught up with it.
func (f *FSM) view() *model.State {
	if f.last != nil && f.st.Index < f.last.Index {
		return f.last
	}
	return f.st
}

// Read gives fn the live state. fn must not modify or retain it.
func (f *FSM) Read(fn func(*model.State)) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	fn(f.view())
}

// Copy returns an independent copy of the state.
func (f *FSM) Copy() *model.State {
	f.mu.RLock()
	b, _ := json.Marshal(f.view())
	f.mu.RUnlock()
	s := model.NewState()
	_ = json.Unmarshal(b, s)
	return s
}

func (f *FSM) Apply(l *raft.Log) any {
	var c Command
	if err := json.Unmarshal(l.Data, &c); err != nil {
		return reply{err: err}
	}
	f.mu.Lock()
	d, err := apply(f.st, c)
	f.st.Index = l.Index
	if f.last != nil && f.st.Index >= f.last.Index {
		f.last = nil
	}
	f.mu.Unlock()
	f.touch()
	if f.onApply != nil {
		f.onApply(l.Index, c, err)
	}
	return reply{d, err}
}

func (f *FSM) touch() {
	select {
	case f.dirty <- struct{}{}:
	default:
	}
}

type snap struct{ b []byte }

func (s snap) Persist(k raft.SnapshotSink) error {
	if _, err := k.Write(s.b); err != nil {
		_ = k.Cancel()
		return err
	}
	return k.Close()
}
func (snap) Release() {}

func (f *FSM) Snapshot() (raft.FSMSnapshot, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	b, err := json.Marshal(f.st)
	return snap{b}, err
}

func (f *FSM) Restore(r io.ReadCloser) error {
	defer r.Close()
	s := model.NewState()
	if err := json.NewDecoder(r).Decode(s); err != nil {
		return err
	}
	f.mu.Lock()
	f.st = s
	f.mu.Unlock()
	f.touch()
	if f.onApply != nil {
		f.onApply(0, Command{Op: "snapshot.restore"}, nil)
	}
	return nil
}

// Payloads.
type (
	Bootstrap struct {
		Cluster  model.Cluster              `json:"cluster"`
		Node     model.Node                 `json:"node"`
		User     model.User                 `json:"user"`
		Sections map[string]json.RawMessage `json:"sections"`
	}
	Enroll struct {
		Seed               map[string]json.RawMessage `json:"seed,omitempty"`
		PreviewRevision    uint64                     `json:"previewRevision,omitempty"`
		ExpectedPolicyID   string                     `json:"expectedPolicyId,omitempty"`
		ExpectedPolicyName string                     `json:"expectedPolicyName,omitempty"`
		ExpectedNewPolicy  bool                       `json:"expectedNewPolicy,omitempty"`
		ExpectedClusterID  string                     `json:"expectedClusterId,omitempty"`
		TokenID            string                     `json:"tokenId"`
		Hash               string                     `json:"tokenHash"`
		Node               model.Node                 `json:"node"`
	}
	NodePatch struct {
		ID             string     `json:"id"`
		Name           *string    `json:"name,omitempty"`
		Role           *string    `json:"role,omitempty"`
		RolePinned     *bool      `json:"rolePinned,omitempty"`
		Maintenance    *bool      `json:"maintenance,omitempty"`
		MaintenanceWhy *string    `json:"maintenanceWhy,omitempty"`
		LocalSections  *[]string  `json:"localSections,omitempty"`
		ClusterAddr    *string    `json:"clusterAddr,omitempty"`
		MgmtAddr       *string    `json:"mgmtAddr,omitempty"`
		Version        *string    `json:"version,omitempty"`
		VIPCapable     *bool      `json:"vipCapable,omitempty"`
		VIPReason      *string    `json:"vipReason,omitempty"`
		CertFP         *string    `json:"certFp,omitempty"`
		CertExpires    *time.Time `json:"certExpires,omitempty"`
		DropPrevCert   bool       `json:"dropPrevCert,omitempty"`
	}
	Propose struct {
		PolicyID     string                     `json:"policyId,omitempty"`
		ExpectedNode string                     `json:"expectedNode,omitempty"`
		Base         map[string]uint64          `json:"base"` // section revisions the author saw
		Changes      map[string]json.RawMessage `json:"changes"`
		Message      string                     `json:"message"`
		Source       string                     `json:"source"`
		Pending      string                     `json:"pending,omitempty"` // pending change accepted by this proposal
	}
	Override struct {
		PolicyID string          `json:"policyId,omitempty"`
		Node     string          `json:"node"`
		Section  string          `json:"section"`
		Value    json.RawMessage `json:"value"`
	}
	Resolve struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	Key struct {
		ID     string    `json:"id"`
		Expiry time.Time `json:"expiry,omitzero"`
	}
)

func decode[T any](c Command) (T, error) {
	var v T
	err := json.Unmarshal(c.Data, &v)
	return v, err
}

func apply(s *model.State, c Command) (any, error) {
	if s.Cluster.ID == "" && c.Op != "cluster.bootstrap" {
		return nil, errors.New("cluster is not initialised")
	}
	switch c.Op {
	case "policy.put", "policy.delete", "policy.assign":
		return applyPolicy(s, c)
	case "cluster.bootstrap":
		p, err := decode[Bootstrap](c)
		if err != nil {
			return nil, err
		}
		if s.Cluster.ID != "" {
			return nil, errors.New("cluster already exists")
		}
		s.Cluster = p.Cluster
		s.Nodes[p.Node.ID] = &p.Node
		s.Users[p.User.Name] = &p.User
		commit(s, c, p.Sections, "Cluster created", "setup")
		return s.Revision, nil

	case "cluster.rename":
		p, err := decode[Key](c)
		if err != nil || p.ID == "" {
			return nil, errors.New("a cluster name is required")
		}
		s.Cluster.Name = p.ID
		return nil, nil

	case "cluster.recover": // written by the offline recovery command
		p, err := decode[Key](c)
		if err != nil {
			return nil, err
		}
		for id, n := range s.Nodes {
			if id != p.ID {
				s.Revoked[n.CertFP] = c.At
				if n.PrevCertFP != "" {
					s.Revoked[n.PrevCertFP] = c.At
				}
				dropNode(s, id)
			}
		}
		if n := s.Nodes[p.ID]; n != nil {
			n.Role = model.RoleVoter
		}
		s.Cluster.Generation++
		return nil, nil

	case "node.enroll":
		p, err := decode[Enroll](c)
		if err != nil {
			return nil, err
		}
		t := s.EnrollTokens[p.TokenID]
		switch {
		case t == nil || t.Hash != p.Hash:
			return nil, errors.New("enrollment token is not valid")
		case t.UsedBy != "":
			return nil, errors.New("enrollment token has already been used")
		case c.At.After(t.ExpiresAt):
			return nil, errors.New("enrollment token has expired")
		case s.Nodes[p.Node.ID] != nil:
			return nil, errors.New("this node is already a member")
		}
		for _, n := range s.Nodes {
			if n.ClusterAddr == p.Node.ClusterAddr {
				return nil, fmt.Errorf("address %s already belongs to node %s", n.ClusterAddr, n.Name)
			}
		}
		if (s.PolicyMode || len(s.Policies) > 0 || model.PolicyID(t.PolicyID) != model.DefaultPolicyID) && !model.SupportsPolicies(p.Node.Version) {
			return nil, errors.New("update the joining node before enrolling in a policy-enabled cluster")
		}
		if p.ExpectedClusterID != "" {
			name := t.NewPolicyName
			if name == "" {
				if pol := s.Policy(t.PolicyID); pol != nil {
					name = pol.Name
				}
			}
			if s.Cluster.ID != p.ExpectedClusterID || model.PolicyID(t.PolicyID) != p.ExpectedPolicyID || name != p.ExpectedPolicyName || (t.NewPolicyName != "") != p.ExpectedNewPolicy {
				return nil, errors.New("the reviewed enrollment destination changed")
			}
		}
		if t.NewPolicyName != "" {
			if !s.PoliciesReady() || s.Policy(t.PolicyID) != nil || len(p.Seed) == 0 {
				return nil, ErrConflict
			}
			scoped := model.NewState()
			scoped.Settings = s.Settings
			commit(scoped, c, p.Seed, "Policy adopted from new node", "setup")
			if s.Policies == nil {
				s.Policies = map[string]*model.DNSPolicy{}
			}
			s.Policies[t.PolicyID] = &model.DNSPolicy{ID: t.PolicyID, Name: t.NewPolicyName, Revision: scoped.Revision, Sections: scoped.Sections, History: scoped.History}
			s.PolicyMode = true
		} else {
			pol := s.Policy(t.PolicyID)
			if pol == nil {
				return nil, ErrNotFound
			}
			if (s.PolicyMode || p.ExpectedClusterID != "") && p.PreviewRevision != pol.Revision {
				return nil, ErrConflict
			}
		}
		p.Node.PolicyID = t.PolicyID
		t.UsedBy = p.Node.ID
		p.Node.Role = model.RoleNonVoter // promoted by the leader once it has caught up
		if t.Role != "" {
			p.Node.RolePinned = true
			p.Node.Role = t.Role
		}
		s.Nodes[p.Node.ID] = &p.Node
		return nil, nil

	case "node.patch":
		p, err := decode[NodePatch](c)
		if err != nil {
			return nil, err
		}
		n := s.Nodes[p.ID]
		if n == nil {
			return nil, ErrNotFound
		}
		if p.Role != nil {
			if *p.Role != model.RoleVoter && *p.Role != model.RoleNonVoter {
				return nil, errors.New("unknown role")
			}
			if *p.Role == model.RoleNonVoter && n.Role == model.RoleVoter && s.Voters() == 1 {
				return nil, errors.New("the last voting node cannot be demoted")
			}
		}
		if p.Version != nil && s.PolicyMode && !model.SupportsPolicies(*p.Version) {
			return nil, errors.New("policy-enabled clusters require version 1.1.0 or newer")
		}
		if p.LocalSections != nil && model.PolicyID(n.PolicyID) != model.DefaultPolicyID && len(*p.LocalSections) > 0 {
			return nil, errors.New("independent policies do not permit local section exceptions")
		}
		if p.Maintenance != nil && !*p.Maintenance && n.PolicyID != "" {
			a := s.Status[n.ID]
			pol := s.NodePolicy(n.ID)
			if a == nil || pol == nil || model.PolicyID(a.PolicyID) != pol.ID || a.Revision != pol.Revision || a.Status != "applied" {
				return nil, errors.New("wait for the assigned policy to finish synchronizing before returning to service")
			}
		}
		set(&n.Name, p.Name)
		set(&n.Role, p.Role)
		set(&n.RolePinned, p.RolePinned)
		set(&n.Maintenance, p.Maintenance)
		set(&n.MaintenanceWhy, p.MaintenanceWhy)
		set(&n.LocalSections, p.LocalSections)
		set(&n.ClusterAddr, p.ClusterAddr)
		set(&n.MgmtAddr, p.MgmtAddr)
		set(&n.Version, p.Version)
		set(&n.VIPCapable, p.VIPCapable)
		set(&n.VIPReason, p.VIPReason)
		if p.CertFP != nil && *p.CertFP != n.CertFP {
			if n.PrevCertFP != "" {
				s.Revoked[n.PrevCertFP] = c.At
			}
			n.PrevCertFP, n.CertFP = n.CertFP, *p.CertFP
		}
		set(&n.CertExpires, p.CertExpires)
		if p.DropPrevCert && n.PrevCertFP != "" {
			s.Revoked[n.PrevCertFP] = c.At
			n.PrevCertFP = ""
		}
		return nil, nil

	case "node.remove":
		p, err := decode[Key](c)
		if err != nil {
			return nil, err
		}
		n := s.Nodes[p.ID]
		if n == nil {
			return nil, ErrNotFound
		}
		if n.Role == model.RoleVoter && s.Voters() == 1 {
			return nil, errors.New("the last voting node cannot be removed")
		}
		s.Revoked[n.CertFP] = c.At
		if n.PrevCertFP != "" {
			s.Revoked[n.PrevCertFP] = c.At
		}
		dropNode(s, p.ID)
		return nil, nil

	case "enrolltoken.put":
		p, err := decode[model.EnrollToken](c)
		if err != nil {
			return nil, err
		}
		for id, t := range s.EnrollTokens { // forget long-expired tokens
			if c.At.Sub(t.ExpiresAt) > 30*24*time.Hour {
				delete(s.EnrollTokens, id)
			}
		}
		if p.NewPolicyName != "" {
			if !s.PoliciesReady() || s.Policy(p.PolicyID) != nil || len(p.NewPolicyName) > 64 {
				return nil, errors.New("invalid new policy enrollment")
			}
		} else if s.Policy(p.PolicyID) == nil {
			return nil, ErrNotFound
		}
		s.EnrollTokens[p.ID] = &p
		return nil, nil
	case "enrolltoken.delete":
		p, err := decode[Key](c)
		delete(s.EnrollTokens, p.ID)
		return nil, err

	case "config.propose":
		p, err := decode[Propose](c)
		if err != nil {
			return nil, err
		}
		id := model.PolicyID(p.PolicyID)
		pol := s.Policy(id)
		if pol == nil {
			return nil, ErrNotFound
		}
		if p.ExpectedNode != "" {
			n := s.Nodes[p.ExpectedNode]
			if n == nil || model.PolicyID(n.PolicyID) != id {
				return nil, ErrConflict
			}
		}
		for k := range p.Changes {
			if b, ok := p.Base[k]; ok && pol.Sections[k].Revision != b {
				return nil, fmt.Errorf("%w (%s)", ErrConflict, k)
			}
		}
		if p.Pending != "" {
			x := s.Pending[p.Pending]
			if x == nil || x.Status != "open" || model.PolicyID(x.PolicyID) != id || s.NodePolicy(x.Node) == nil || s.NodePolicy(x.Node).ID != id {
				return nil, ErrConflict
			}
			resolve(x, "accepted", c)
		}
		if id == model.DefaultPolicyID {
			commit(s, c, p.Changes, p.Message, p.Source)
			return s.Revision, nil
		}
		// Reuse exactly the same canonical history/retention logic for every policy.
		scoped := &model.State{Sections: pol.Sections, Revision: pol.Revision, History: pol.History, Settings: s.Settings}
		commit(scoped, c, p.Changes, p.Message, p.Source)
		pol.Sections, pol.Revision, pol.History = scoped.Sections, scoped.Revision, scoped.History
		return pol.Revision, nil

	case "override.put":
		p, err := decode[Override](c)
		if err != nil {
			return nil, err
		}
		if s.Nodes[p.Node] == nil {
			return nil, ErrNotFound
		}
		if model.PolicyID(s.Nodes[p.Node].PolicyID) != model.DefaultPolicyID || model.PolicyID(p.PolicyID) != model.DefaultPolicyID {
			return nil, errors.New("node overrides are only supported in the legacy default policy")
		}
		if s.Overrides[p.Node] == nil {
			s.Overrides[p.Node] = map[string]model.Section{}
		}
		s.Overrides[p.Node][p.Section] = model.Section{Value: p.Value, Revision: s.Overrides[p.Node][p.Section].Revision + 1, UpdatedAt: c.At, By: c.Actor, Origin: c.Node}
		return nil, nil
	case "override.delete":
		p, err := decode[Override](c)
		if err != nil {
			return nil, err
		}
		delete(s.Overrides[p.Node], p.Section)
		return nil, nil

	case "pending.put":
		p, err := decode[model.Pending](c)
		if err != nil {
			return nil, err
		}
		if s.Nodes[p.Node] == nil {
			return nil, ErrNotFound
		}
		if model.PolicyID(p.PolicyID) != model.PolicyID(s.Nodes[p.Node].PolicyID) {
			return nil, ErrConflict
		}
		for id, x := range s.Pending {
			if x.Node == p.Node && x.Section == p.Section {
				if x.Status == "open" && x.LocalHash == p.LocalHash && x.ClusterRev == p.ClusterRev && x.Kind == p.Kind {
					return x.ID, nil
				}
				delete(s.Pending, id)
			}
		}
		p.Status = "open"
		s.Pending[p.ID] = &p
		return p.ID, nil
	case "pending.resolve":
		p, err := decode[Resolve](c)
		if err != nil {
			return nil, err
		}
		x := s.Pending[p.ID]
		if x == nil || x.Status != "open" {
			return nil, errors.New("this change has already been resolved")
		}
		resolve(x, p.Status, c)
		return nil, nil
	case "pending.clear":
		p, err := decode[Key](c)
		delete(s.Pending, p.ID)
		return nil, err

	case "status.ack":
		p, err := decode[model.ApplyStatus](c)
		if err != nil {
			return nil, err
		}
		if n := s.Nodes[p.Node]; n != nil && model.PolicyID(n.PolicyID) == model.PolicyID(p.PolicyID) {
			s.Status[p.Node] = &p
		}
		return nil, nil

	case "network.put":
		n, err := decode[model.ServiceNetwork](c)
		if err != nil {
			return nil, err
		}
		return nil, s.PutNetwork(n)
	case "network.delete":
		k, err := decode[Key](c)
		if err != nil {
			return nil, err
		}
		for _, v := range s.VIPs {
			if v.NetworkID == k.ID {
				return nil, errors.New("remove the network's virtual addresses first")
			}
		}
		delete(s.Networks, k.ID)
		return nil, nil
	case "vip.put":
		p, err := decode[model.VIP](c)
		if err != nil {
			return nil, err
		}
		for _, v := range s.VIPs {
			if v.ID != p.ID && strings.SplitN(v.Address, "/", 2)[0] == strings.SplitN(p.Address, "/", 2)[0] {
				return nil, errors.New("that virtual address is already configured")
			}
			if v.ID != p.ID && v.NetworkID == p.NetworkID && v.VRID == p.VRID {
				return nil, fmt.Errorf("router ID %d is already used by %s", p.VRID, v.Name)
			}
		}
		if err := s.CheckPolicyVIP(p); err != nil {
			return nil, err
		}
		if old := s.VIPs[p.ID]; old != nil && model.PolicyID(old.PolicyID) != model.PolicyID(p.PolicyID) {
			return nil, errors.New("create a new VIP to change its DNS policy")
		}
		if err := s.CheckNetworkVIP(p); err != nil {
			return nil, err
		}
		s.VIPs[p.ID] = &p
		return nil, nil
	case "vip.member.add":
		p, err := decode[AutoVIPMember](c)
		if err != nil {
			return nil, err
		}
		v := s.VIPs[p.ID]
		n := s.Nodes[p.Member.Node]
		if v == nil || n == nil {
			return nil, ErrNotFound
		}
		if model.PolicyID(v.PolicyID) != model.PolicyID(n.PolicyID) {
			return nil, ErrConflict
		}
		if !v.Enabled || !v.AutoMembers || v.Address != p.Address || n.ClusterAddr != p.ClusterAddr || !n.VIPCapable || n.Maintenance {
			return nil, ErrConflict
		}
		if slices.ContainsFunc(v.Members, func(m model.VIPMember) bool { return m.Node == p.Member.Node }) {
			return nil, nil
		}
		if p.Member.Interface == "" {
			return nil, errors.New("a network interface is required")
		}
		if v.NetworkID != "" && s.Networks[v.NetworkID].Links[p.Member.Node].Interface != p.Member.Interface {
			return nil, ErrConflict
		}
		p.Member.Priority = max(110, 200-10*len(v.Members))
		p.Member.ActivateAfter = c.At.Add(60 * time.Second).UnixMilli()
		v.Members = append(v.Members, p.Member)
		return nil, nil
	case "vip.balance":
		p, err := decode[AutoVIPBalance](c)
		if err != nil {
			return nil, err
		}
		v := s.VIPs[p.Expected.ID]
		if v == nil || !reflect.DeepEqual(*v, p.Expected) || !v.Enabled || !v.AutoMembers || v.ManualPlacement || len(v.Members) < 2 {
			return nil, ErrConflict
		}
		i := slices.IndexFunc(v.Members, func(m model.VIPMember) bool { return m.Node == p.Preferred })
		n := s.Nodes[p.Preferred]
		if i < 0 || n == nil || model.PolicyID(v.PolicyID) != model.PolicyID(n.PolicyID) || !n.VIPCapable || n.Maintenance || v.Members[i].ActivateAfter > c.At.UnixMilli() {
			return nil, ErrConflict
		}
		m := v.Members[i]
		v.Members = append([]model.VIPMember{m}, slices.Delete(slices.Clone(v.Members), i, i+1)...)
		for i := range v.Members {
			v.Members[i].Priority = max(110, 200-10*i)
		}
		// Do not force the existing owner into FAULT. VRRP handles the
		// takeover after the preferred member is healthy and stable.
		v.Preempt = true
		v.PreemptDelay = max(30, v.PreemptDelay)
		return nil, nil
	case "vip.delete":
		p, err := decode[Key](c)
		delete(s.VIPs, p.ID)
		return nil, err

	case "user.put":
		p, err := decode[model.User](c)
		if err != nil {
			return nil, err
		}
		if old := s.Users[p.Name]; old != nil && old.Role == model.RoleAdmin && !old.Disabled && (p.Role != model.RoleAdmin || p.Disabled) && admins(s) == 1 {
			return nil, errors.New("the last administrator cannot be demoted or disabled")
		}
		s.Users[p.Name] = &p
		return nil, nil
	case "user.delete":
		p, err := decode[Key](c)
		if err != nil {
			return nil, err
		}
		if u := s.Users[p.ID]; u != nil && u.Role == model.RoleAdmin && !u.Disabled && admins(s) == 1 {
			return nil, errors.New("the last administrator cannot be deleted")
		}
		delete(s.Users, p.ID)
		return nil, nil
	case "apitoken.put":
		p, err := decode[model.APIToken](c)
		s.APITokens[p.ID] = &p
		return nil, err
	case "apitoken.delete":
		p, err := decode[Key](c)
		delete(s.APITokens, p.ID)
		return nil, err
	case "session.revoke":
		p, err := decode[Key](c)
		for id, t := range s.RevokedSessions {
			if c.At.After(t) {
				delete(s.RevokedSessions, id)
			}
		}
		s.RevokedSessions[p.ID] = p.Expiry
		return nil, err

	case "setup.complete":
		p, err := decode[Key](c)
		if err != nil {
			return nil, err
		}
		if !s.SetupCompletionReady() {
			return nil, errors.New("upgrade every cluster member to 1.1.7 or newer first")
		}
		id := model.PolicyID(p.ID)
		if s.Policy(id) == nil {
			return nil, errors.New("unknown DNS policy")
		}
		if s.SetupCompleted == nil {
			s.SetupCompleted = make(map[string]bool)
		}
		s.SetupCompleted[id] = true
		return nil, nil
	case "settings.put":
		p, err := decode[model.Settings](c)
		if err != nil {
			return nil, err
		}
		s.Settings = p
		return nil, nil
	case "plan.put":
		p, err := decode[model.UpdatePlan](c)
		if err != nil {
			return nil, err
		}
		if s.Plan != nil && s.Plan.Status == "running" && s.Plan.ID != p.ID {
			return nil, errors.New("another update is already running")
		}
		if s.Plan != nil && s.Plan.ID == p.ID && s.Plan.Status == "cancelled" && p.Status == "running" {
			return nil, errors.New("the update was cancelled")
		}
		s.Plan = &p
		return nil, nil
	}
	return nil, fmt.Errorf("unsupported operation %q; update this node", c.Op)
}

func resolve(x *model.Pending, status string, c Command) {
	at := c.At
	x.Status, x.ResolvedBy, x.ResolvedAt = status, c.Actor, &at
}

func dropNode(s *model.State, id string) {
	delete(s.Nodes, id)
	delete(s.Overrides, id)
	delete(s.Status, id)
	for key, network := range s.Networks {
		delete(network.Links, id)
		if len(network.Links) == 0 {
			network.Enabled = false
			s.Networks[key] = network
		}
	}
	for k, p := range s.Pending {
		if p.Node == id {
			delete(s.Pending, k)
		}
	}
	for _, v := range s.VIPs {
		v.Members = slices.DeleteFunc(v.Members, func(m model.VIPMember) bool { return m.Node == id })
	}
}

func admins(s *model.State) (n int) {
	for _, u := range s.Users {
		if u.Role == model.RoleAdmin && !u.Disabled {
			n++
		}
	}
	return
}

func set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func commit(s *model.State, c Command, changes map[string]json.RawMessage, msg, source string) bool {
	r := model.Revision{Revision: s.Revision + 1, At: c.At, Proposed: c.At, By: c.Actor, Origin: c.Node, Message: msg, Source: source,
		Before: map[string]json.RawMessage{}, After: map[string]json.RawMessage{}}
	for k, v := range changes {
		old := s.Sections[k]
		if string(old.Value) == string(v) {
			continue
		}
		if old.Value != nil {
			r.Before[k] = old.Value
		}
		r.After[k] = v
		r.Changed = append(r.Changed, k)
		s.Sections[k] = model.Section{Value: v, Revision: r.Revision, UpdatedAt: c.At, By: c.Actor, Origin: c.Node}
	}
	if len(r.Changed) == 0 {
		return false
	}
	sort.Strings(r.Changed)
	s.Revision = r.Revision
	s.History = append(s.History, r)
	if n := max(10, s.Settings.HistoryRevisions); len(s.History) > n {
		s.History = slices.Clone(s.History[len(s.History)-n:])
	}
	return true
}
