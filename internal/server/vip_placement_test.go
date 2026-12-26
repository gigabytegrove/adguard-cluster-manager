package server

import (
	"testing"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)

func TestPlanVIPPlacement(t *testing.T) {
	members := []model.VIPMember{{Node:"a", Priority:200},{Node:"b", Priority:190}}
	v := func(id, addr string) model.VIP {
		return model.VIP{ID:id, Address:addr, Enabled:true, AutoMembers:true, Members:members, Preempt:true, PreemptDelay:30}
	}
	first, second := v("first","10.20.0.2/24"), v("second","10.20.0.3/24")
	ready := func(model.VIP) bool { return true }
	got, node := planVIPPlacement([]model.VIP{second,first},ready)
	if got.ID != "second" || node != "b" { t.Fatalf("expected split ownership, got %s %s",got.ID,node) }
	second.Members = []model.VIPMember{members[1],members[0]}
	if got,node = planVIPPlacement([]model.VIP{first,second},ready); node != "" { t.Fatalf("already balanced: %s %s",got.ID,node) }
	second = v("second","10.20.0.3/24")
	second.ManualPlacement = true
	got,node = planVIPPlacement([]model.VIP{first,second},ready)
	if got.ID != "first" || node != "b" { t.Fatalf("manual placement not respected: %s %s",got.ID,node) }
	if got,node = planVIPPlacement([]model.VIP{first,second},func(model.VIP)bool{return false}); node != "" { t.Fatalf("unready group moved: %s %s",got.ID,node) }
}
