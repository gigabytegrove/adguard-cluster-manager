package consensus

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/hashicorp/raft"
)

type rig struct {
	t *testing.T
	f *FSM
	i uint64
}

func (r *rig) do(op string, data any) error {
	r.i++
	return r.at(op, data, time.Unix(1000, 0))
}
func (r *rig) at(op string, data any, at time.Time) error {
	d, _ := json.Marshal(data)
	b, _ := json.Marshal(Command{Op: op, Actor: "t", Node: "a", At: at, Data: d})
	return r.f.Apply(&raft.Log{Index: r.i, Data: b}).(reply).err
}
func (r *rig) ok(op string, data any) {
	r.t.Helper()
	if err := r.do(op, data); err != nil {
		r.t.Fatal(op, err)
	}
}
func (r *rig) fails(want, op string, data any) {
	r.t.Helper()
	if err := r.do(op, data); err == nil || !strings.Contains(err.Error(), want) {
		r.t.Fatalf("%s: got %v, want %q", op, err, want)
	}
}

func newRig(t *testing.T, cache string) *rig {
	r := &rig{t: t, f: NewFSM(cache, nil)}
	r.ok("cluster.bootstrap", Bootstrap{Cluster: model.Cluster{ID: "c"}, Node: model.Node{ID: "a", Role: model.RoleVoter, CertFP: "fa", ClusterAddr: "1:1"}, User: model.User{Name: "admin", Role: model.RoleAdmin},
		Sections: map[string]json.RawMessage{"rules": json.RawMessage(`["x"]`)}})
	return r
}

func TestEnrollmentTokenRules(t *testing.T) {
	r := newRig(t, "")
	exp := time.Unix(2000, 0)
	r.ok("enrolltoken.put", model.EnrollToken{ID: "k", Hash: "h", ExpiresAt: exp})
	n := func(id, addr string) Enroll {
		return Enroll{TokenID: "k", Hash: "h", Node: model.Node{ID: id, CertFP: "f" + id, ClusterAddr: addr}}
	}
	bad := n("b", "2:1")
	bad.Hash = "wrong"
	r.fails("not valid", "node.enroll", bad)
	r.fails("already belongs", "node.enroll", n("b", "1:1"))
	r.i++
	if err := r.at("node.enroll", n("b", "2:1"), exp.Add(time.Second)); err == nil {
		t.Fatal("expired token accepted")
	}
	r.ok("node.enroll", n("b", "2:1"))
	r.fails("already been used", "node.enroll", n("d", "3:1"))
}

func TestConcurrentEditsConflict(t *testing.T) {
	r := newRig(t, "")
	p := func(base uint64, v string) Propose {
		return Propose{Base: map[string]uint64{"rules": base}, Changes: map[string]json.RawMessage{"rules": json.RawMessage(v)}}
	}
	r.ok("config.propose", p(1, `["y"]`))
	r.fails("changed this setting first", "config.propose", p(1, `["z"]`))
	r.f.Read(func(s *model.State) {
		if string(s.Sections["rules"].Value) != `["y"]` || s.Revision != 2 || len(s.History) != 2 || string(s.History[1].Before["rules"]) != `["x"]` {
			t.Errorf("unexpected state %+v", s.Sections)
		}
	})
	r.ok("config.propose", p(2, `["y"]`)) // nothing changed, so no revision
	r.f.Read(func(s *model.State) {
		if s.Revision != 2 {
			t.Error("a no-op created a revision")
		}
	})
}

func TestLastAdminAndVoterAreProtected(t *testing.T) {
	r := newRig(t, "")
	r.fails("last administrator", "user.delete", Key{ID: "admin"})
	r.fails("last administrator", "user.put", model.User{Name: "admin", Role: model.RoleViewer})
	r.fails("last voting", "node.remove", Key{ID: "a"})
	role := model.RoleNonVoter
	r.fails("last voting", "node.patch", NodePatch{ID: "a", Role: &role})
}

func TestRemovedNodeIsRevokedEverywhere(t *testing.T) {
	r := newRig(t, "")
	r.ok("enrolltoken.put", model.EnrollToken{ID: "k", Hash: "h", ExpiresAt: time.Unix(5000, 0)})
	r.ok("node.enroll", Enroll{TokenID: "k", Hash: "h", Node: model.Node{ID: "b", CertFP: "f1", ClusterAddr: "2:1"}})
	fp := "f2"
	r.ok("node.patch", NodePatch{ID: "b", CertFP: &fp})
	r.ok("vip.put", model.VIP{ID: "v", Address: "9", VRID: 1, Members: []model.VIPMember{{Node: "a"}, {Node: "b"}}})
	r.ok("node.remove", Key{ID: "b"})
	r.f.Read(func(s *model.State) {
		if _, x := s.Revoked["f1"]; !x {
			t.Error("previous certificate is still usable")
		}
		if _, x := s.Revoked["f2"]; !x {
			t.Error("current certificate is still usable")
		}
		if len(s.VIPs["v"].Members) != 1 {
			t.Error("removed node still belongs to a virtual address")
		}
	})
}

// A cold start of every node must know the members before any election.
func TestSavedStateServesUntilReplayCatchesUp(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	r := newRig(t, file)
	r.ok("config.propose", Propose{Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["new"]`)}})
	stop := make(chan struct{})
	close(stop)
	r.f.Persist(stop)

	g := &rig{t: t, f: NewFSM(file, nil)}
	see := func() (v string) {
		g.f.Read(func(s *model.State) { v = string(s.Sections["rules"].Value) })
		return
	}
	if see() != `["new"]` {
		t.Fatal("saved state was not used after restart")
	}
	g.ok("cluster.bootstrap", Bootstrap{Cluster: model.Cluster{ID: "c"}, Sections: map[string]json.RawMessage{"rules": json.RawMessage(`["x"]`)}})
	if see() != `["new"]` {
		t.Fatal("replay exposed an older state")
	}
	g.ok("config.propose", Propose{Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["new"]`)}})
	g.ok("config.propose", Propose{Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["newer"]`)}})
	if see() != `["newer"]` {
		t.Fatal("live state was not used after catching up")
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	r := newRig(t, "")
	s, _ := r.f.Snapshot()
	b := s.(snap).b
	g := NewFSM("", nil)
	if err := g.Restore(io.NopCloser(bytes.NewReader(b))); err != nil {
		t.Fatal(err)
	}
	x, _ := json.Marshal(g.Copy())
	if !bytes.Equal(x, b) {
		t.Error("snapshot changed the state")
	}
}

func TestVoterBalance(t *testing.T) {
	for n, w := range map[int]int{1: 1, 2: 1, 3: 3, 4: 3, 5: 5, 6: 5, 9: 5} {
		if TargetVoters(n) != w {
			t.Errorf("%d nodes: %d voters", n, TargetVoters(n))
		}
	}
	st := model.NewState()
	add := func(id, role string, d int) {
		st.Nodes[id] = &model.Node{ID: id, Role: role, JoinedAt: time.Unix(int64(d), 0)}
	}
	add("a", "voter", 1)
	add("b", "nonvoter", 2)
	up := func(string) bool { return true }
	if id, _ := BalanceRoles(st, "a", up); id != "" {
		t.Error("two nodes must keep one voter")
	}
	add("c", "nonvoter", 3)
	if id, r := BalanceRoles(st, "a", func(s string) bool { return s != "c" }); id != "" {
		t.Error("must wait until both nodes can be promoted, got", id, r)
	}
	if id, r := BalanceRoles(st, "a", up); id != "b" || r != "voter" {
		t.Error("expected b to be promoted", id, r)
	}
	st.Nodes["b"].Role, st.Nodes["c"].Role = "voter", "voter"
	delete(st.Nodes, "a")
	if id, r := BalanceRoles(st, "b", up); id != "c" || r != "nonvoter" {
		t.Error("two remaining voters should become one", id, r)
	}
}

func TestReviewedEnrollmentRejectsChangedIdentityAndRevision(t *testing.T) {
	r := newRig(t, "")
	r.ok("enrolltoken.put", model.EnrollToken{ID: "k", Hash: "h", ExpiresAt: time.Unix(2000, 0)})
	p := Enroll{TokenID: "k", Hash: "h", Node: model.Node{ID: "b", CertFP: "fb", ClusterAddr: "2:1"}, ExpectedClusterID: "c", ExpectedPolicyID: model.DefaultPolicyID, ExpectedPolicyName: "Default", PreviewRevision: 1}
	wrong := p
	wrong.ExpectedClusterID = "other"
	r.fails("reviewed enrollment destination changed", "node.enroll", wrong)
	wrong = p
	wrong.ExpectedPolicyID = "kidsafe"
	r.fails("reviewed enrollment destination changed", "node.enroll", wrong)
	wrong = p
	wrong.ExpectedPolicyName = "Other"
	r.fails("reviewed enrollment destination changed", "node.enroll", wrong)
	r.ok("config.propose", Propose{Base: map[string]uint64{"rules": 1}, Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["y"]`)}})
	if err := r.do("node.enroll", p); err == nil {
		t.Fatal("stale review accepted in legacy default policy")
	}
	p.PreviewRevision = 2
	r.ok("node.enroll", p)
	r.f.Read(func(s *model.State) {
		if pol := s.NodePolicy("b"); pol == nil || pol.ID != model.DefaultPolicyID {
			t.Fatal("wrong policy assignment")
		}
	})
}
