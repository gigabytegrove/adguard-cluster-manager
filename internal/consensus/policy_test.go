package consensus

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)

func policyRig(t *testing.T) *rig {
	r := newRig(t, "")
	version := model.PolicyVersion
	r.ok("node.patch", NodePatch{ID: "a", Version: &version})
	r.ok("policy.put", PolicyPut{ID: "kids", Name: "Kids", Source: model.DefaultPolicyID, Sections: map[string]json.RawMessage{"rules": json.RawMessage(`["kids"]`)}})
	r.ok("enrolltoken.put", model.EnrollToken{ID: "k", Hash: "h", PolicyID: "kids", ExpiresAt: time.Unix(2000, 0)})
	r.ok("node.enroll", Enroll{TokenID: "k", Hash: "h", PreviewRevision: 1, Node: model.Node{ID: "b", Version: version, CertFP: "fb", ClusterAddr: "2:1", VIPCapable: true}})
	return r
}

func TestPolicyIndependentRevisionsAndSnapshot(t *testing.T) {
	r := policyRig(t)
	r.ok("config.propose", Propose{PolicyID: "kids", ExpectedNode: "b", Base: map[string]uint64{"rules": 1}, Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["safe"]`)}})
	r.fails("changed this setting first", "config.propose", Propose{PolicyID: "kids", Base: map[string]uint64{"rules": 1}, Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["bad"]`)}})
	r.fails("changed this setting first", "config.propose", Propose{PolicyID: "kids", ExpectedNode: "a", Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["bad"]`)}})
	s := r.f.Copy()
	if s.Revision != 1 || s.Policy("kids").Revision != 2 || len(s.History) != 1 || len(s.Policy("kids").History) != 2 {
		t.Fatal("revision or history leaked between policies")
	}
	for id, want := range map[string]string{"a": `["x"]`, "b": `["safe"]`} {
		v, _, ok := s.Desired(id, "rules")
		if !ok || string(v) != want {
			t.Fatalf("%s: %s", id, v)
		}
	}
	snapshot, _ := r.f.Snapshot()
	restored := NewFSM("", nil)
	if err := restored.Restore(io.NopCloser(bytes.NewReader(snapshot.(snap).b))); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := restored.Copy().Desired("b", "rules"); string(v) != `["safe"]` {
		t.Fatal("snapshot lost policy")
	}
}
func TestPolicyVIPAndDriftIsolation(t *testing.T) {
	r := policyRig(t)
	vip := model.VIP{ID: "vip", PolicyID: "kids", Address: "172.23.0.2/24", Enabled: true, AutoMembers: true, Members: []model.VIPMember{{Node: "b", Interface: "eth0"}}}
	r.ok("vip.put", vip)
	vip.Members = append(vip.Members, model.VIPMember{Node: "a", Interface: "eth0"})
	r.fails("does not belong", "vip.put", vip)
	r.fails("changed this setting first", "vip.member.add", AutoVIPMember{ID: "vip", Address: vip.Address, ClusterAddr: "1:1", Member: model.VIPMember{Node: "a", Interface: "eth0"}})
	r.fails("changed this setting first", "pending.put", model.Pending{ID: "p", Node: "b", Section: "rules"})
	r.ok("pending.put", model.Pending{ID: "p", Node: "b", PolicyID: "kids", Section: "rules", ClusterRev: 1})
	r.fails("changed this setting first", "config.propose", Propose{Pending: "p", Changes: map[string]json.RawMessage{"rules": json.RawMessage(`["bad"]`)}})
	r.fails("only supported", "override.put", Override{Node: "b", PolicyID: "kids", Section: "rules", Value: json.RawMessage(`[]`)})
	r.fails("reassign", "policy.delete", Key{ID: "kids"})
	yes := true
	r.ok("node.patch", NodePatch{ID: "b", Maintenance: &yes})
	r.fails("VIP member", "policy.assign", PolicyAssignment{Node: "b", Expected: "kids", PolicyID: "default"})
	r.ok("vip.delete", Key{ID: "vip"})
	r.ok("policy.assign", PolicyAssignment{Node: "b", Expected: "kids", PolicyID: "default"})
	r.ok("status.ack", model.ApplyStatus{Node: "b", PolicyID: "kids", Revision: 1, Status: "applied"})
	no := false
	r.fails("finish synchronizing", "node.patch", NodePatch{ID: "b", Maintenance: &no})
	r.ok("status.ack", model.ApplyStatus{Node: "b", PolicyID: "default", Revision: 1, Status: "applied"})
	r.ok("node.patch", NodePatch{ID: "b", Maintenance: &no})
	if len(r.f.Copy().Pending) != 0 {
		t.Fatal("stale pending changes survived reassignment")
	}
	r.ok("policy.delete", Key{ID: "kids"})
}
func TestPolicyUpgradeAndAdoption(t *testing.T) {
	r := newRig(t, "")
	r.fails("upgrade every", "policy.put", PolicyPut{ID: "p", Name: "Kids"})
	version := model.PolicyVersion
	r.ok("node.patch", NodePatch{ID: "a", Version: &version})
	r.ok("enrolltoken.put", model.EnrollToken{ID: "k", Hash: "h", PolicyID: "p", NewPolicyName: "Adopted", ExpiresAt: time.Unix(2000, 0)})
	e := Enroll{TokenID: "k", Hash: "h", Seed: map[string]json.RawMessage{"rules": json.RawMessage(`["adopted"]`)}, Node: model.Node{ID: "b", Version: "1.0.7", CertFP: "fb", ClusterAddr: "2:1"}}
	r.fails("update the joining", "node.enroll", e)
	e.Node.Version = version
	r.ok("node.enroll", e)
	s := r.f.Copy()
	if !s.PolicyMode || s.Policy("p") == nil || s.Policy("p").Name != "Adopted" || string(s.Policy("p").Sections["rules"].Value) != `["adopted"]` || string(s.Sections["rules"].Value) != `["x"]` {
		t.Fatal("adoption modified existing policy or did not preserve source")
	}
}
