package consensus

import (
	"testing"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)

func TestAutoVIPAppend(t *testing.T) {
	r := newRig(t, "")
	r.ok("enrolltoken.put", model.EnrollToken{ID: "k", Hash: "h", ExpiresAt: time.Unix(5000, 0)})
	r.ok("node.enroll", Enroll{TokenID: "k", Hash: "h", Node: model.Node{ID: "b", ClusterAddr: "10.17.4.100:8444", VIPCapable: true}})
	v := model.VIP{ID: "v", Address: "10.17.4.50/24", VRID: 53, Enabled: true, AutoMembers: true, Members: []model.VIPMember{{Node: "a", Interface: "eth0", Priority: 200}}}
	r.ok("vip.put", v)
	p := AutoVIPMember{ID: "v", Address: v.Address, ClusterAddr: "10.17.4.100:8444", Member: model.VIPMember{Node: "b", Interface: "eth0"}}
	r.ok("vip.member.add", p)
	r.ok("vip.member.add", p)
	r.f.Read(func(s *model.State) {
		got := s.VIPs["v"]
		if len(got.Members) != 2 || got.Members[0].Node != "a" || got.Members[1].Node != "b" || got.Members[1].Priority != 190 || got.Members[1].ActivateAfter != time.Unix(1060, 0).UnixMilli() {
			t.Fatalf("unexpected membership: %+v", got.Members)
		}
	})
	v.AutoMembers = false
	r.ok("vip.put", v)
	r.fails("changed this setting first", "vip.member.add", p)
}
