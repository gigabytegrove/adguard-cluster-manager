package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/nodecfg"
	"github.com/hashicorp/raft"
)

func TestPolicyConfigurationAPIAndVIPAdmission(t *testing.T) {
	f := consensus.NewFSM("", nil)
	idx := uint64(0)
	apply := func(op string, data any) {
		t.Helper()
		idx++
		b, _ := json.Marshal(data)
		c, _ := json.Marshal(consensus.Command{Op: op, Data: b, At: time.Unix(100, 0)})
		f.Apply(&raft.Log{Index: idx, Data: c})
	}
	version := model.PolicyVersion
	apply("cluster.bootstrap", consensus.Bootstrap{Cluster: model.Cluster{ID: "test"}, Node: model.Node{ID: "a", Version: version, Role: model.RoleVoter, VIPCapable: true, ClusterAddr: "1:1"}, Sections: map[string]json.RawMessage{"rules": json.RawMessage(`["home"]`)}})
	apply("policy.put", consensus.PolicyPut{ID: "kids", Name: "Kids", Sections: map[string]json.RawMessage{"rules": json.RawMessage(`["kids"]`)}})
	apply("enrolltoken.put", model.EnrollToken{ID: "k", Hash: "h", ExpiresAt: time.Unix(200, 0), PolicyID: "kids"})
	apply("node.enroll", consensus.Enroll{TokenID: "k", Hash: "h", PreviewRevision: 1, Node: model.Node{ID: "b", Version: version, VIPCapable: true, ClusterAddr: "2:1"}})
	apply("vip.put", model.VIP{ID: "vip-kids", PolicyID: "kids", Address: "172.23.0.2/24", Enabled: true, Members: []model.VIPMember{{Node: "b", Interface: "eth0"}}})
	apply("vip.put", model.VIP{ID: "vip-home", Address: "192.168.0.2/24", Enabled: true, Members: []model.VIPMember{{Node: "a", Interface: "eth0"}}})
	a := &App{Cfg: &nodecfg.Config{NodeID: "b"}}
	a.setFSM(f)
	in, _ := a.vipInput()
	for _, v := range in.VIPs {
		if v.ID == "vip-kids" {
			t.Fatal("unverified node was eligible for its VIP")
		}
	}
	apply("status.ack", model.ApplyStatus{Node: "b", PolicyID: "kids", Revision: 1, Status: "applied"})
	in, _ = a.vipInput()
	found := false
	for _, v := range in.VIPs {
		if v.ID == "vip-kids" && len(v.Members) == 1 && v.Members[0].Node == "b" {
			found = true
		}
	}
	if !found {
		t.Fatal("verified policy member was not eligible")
	}
	// The actual API handlers must expose only the requested policy's data.
	routes := map[string]handler{}
	a.apiRoutes(func(string, handler) {}, func(_ string, p string, h handler) { routes[p] = h })
	a.policyRoutes(func(_ string, p string, h handler) { routes[p] = h })
	for id, want := range map[string]string{"default": `["home"]`, "kids": `["kids"]`} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
		req.Header.Set("X-AGCM-Policy", id)
		out, e := routes["GET /config"](httptest.NewRecorder(), req)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(out)
		var config struct {
			PolicyID string
			Sections map[string]model.Section
		}
		if e = json.Unmarshal(b, &config); e != nil || config.PolicyID != id || string(config.Sections["rules"].Value) != want {
			t.Fatalf("%s: %s (%v)", id, b, e)
		}
	}
}
