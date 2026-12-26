package server

import (
	"testing"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
)

func TestAutoVIPInterface(t *testing.T) {
	v := model.VIP{Address: "10.17.4.50/24"}
	n := model.Node{ClusterAddr: "10.17.4.100:8444", VIPCapable: true}
	l := Live{
		AGH: AGHLive{DNSOK: true},
		VIP: VIPLive{Supported: true},
		Interfaces: []platform.IfaceAddr{{Interface: "eth0", Address: "10.17.4.100", Prefix: "10.17.4.100/24", Up: true}},
	}
	if got := autoVIPInterface(v, n, &l); got != "eth0" {
		t.Fatalf("eligible node: got %q", got)
	}
	for _, tc := range []struct {
		name string
		edit func(*model.Node, *Live)
	}{
		{"different subnet", func(n *model.Node, l *Live) { n.ClusterAddr = "10.17.5.100:8444" }},
		{"wrong prefix", func(n *model.Node, l *Live) { l.Interfaces[0].Prefix = "10.17.4.100/16" }},
		{"interface down", func(n *model.Node, l *Live) { l.Interfaces[0].Up = false }},
		{"DNS unhealthy", func(n *model.Node, l *Live) { l.AGH.DNSOK = false }},
		{"no VRRP", func(n *model.Node, l *Live) { l.VIP.Supported = false }},
		{"maintenance", func(n *model.Node, l *Live) { n.Maintenance = true }},
		{"address conflict", func(n *model.Node, l *Live) {
			l.Interfaces = append(l.Interfaces, platform.IfaceAddr{Interface: "eth1", Address: "10.17.4.50", Prefix: "10.17.4.50/24", Up: true})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, y := n, l
			y.Interfaces = append([]platform.IfaceAddr(nil), l.Interfaces...)
			tc.edit(&x, &y)
			if got := autoVIPInterface(v, x, &y); got != "" {
				t.Errorf("ineligible node accepted: %s", got)
			}
		})
	}
}
