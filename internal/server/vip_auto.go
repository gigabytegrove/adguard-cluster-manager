package server

import (
	"context"
	"net/netip"
	"slices"
	"sort"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

const autoVIPVersion = "1.0.0"

func (a *App) autoVIPReady() (ready bool) {
	a.read(func(s *model.State) {
		ready = len(s.Nodes) > 0
		for _, n := range s.Nodes {
			if !agh.AtLeast(n.Version, autoVIPVersion) {
				ready = false
			}
		}
	})
	return
}

// autoVIPInterface selects only the interface carrying the node's fixed cluster
// address, with the same address family and subnet as the virtual address.
// A matching IP subnet is not proof of Layer 2 connectivity; the administrator
// enables automatic membership only for a shared Layer 2 segment.
func autoVIPInterface(v model.VIP, n model.Node, l *Live) string {
	if !n.VIPCapable || n.Maintenance || l == nil || !l.VIP.Supported || !l.AGH.DNSOK {
		return ""
	}
	p, err := netip.ParsePrefix(v.Address)
	if err != nil {
		return ""
	}
	fixed, err := netip.ParseAddr(hostOf(n.ClusterAddr))
	if err != nil || fixed == p.Addr() || !p.Contains(fixed) {
		return ""
	}
	iface := ""
	for _, i := range l.Interfaces {
		if ip, err := netip.ParseAddr(i.Address); err == nil && ip == p.Addr() {
			return "" // never automatically adopt a node already using the VIP
		}
		if i.Up && i.Address == fixed.String() {
			if q, err := netip.ParsePrefix(i.Prefix); err == nil && q.Masked() == p.Masked() {
				if iface != "" && iface != i.Interface {
					return "" // ambiguous interface
				}
				iface = i.Interface
			}
		}
	}
	return iface
}

func (a *App) includeVIPMembers(ctx context.Context) {
	if !a.autoVIPReady() {
		return // all replicas must understand the new replicated operation
	}
	var groups []model.VIP
	var nodes []model.Node
	a.read(func(s *model.State) {
		for _, v := range s.VIPs {
			if v.Enabled && v.AutoMembers {
				x := *v
				x.Members = slices.Clone(v.Members)
				groups = append(groups, x)
			}
		}
		for _, n := range s.Nodes {
			nodes = append(nodes, *n)
		}
	})
	sort.Slice(groups, func(i, j int) bool { return groups[i].ID < groups[j].ID })
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].JoinedAt.Equal(nodes[j].JoinedAt) {
			return nodes[i].ID < nodes[j].ID
		}
		return nodes[i].JoinedAt.Before(nodes[j].JoinedAt)
	})
	for _, v := range groups {
		p, err := netip.ParsePrefix(v.Address)
		if err != nil || len(v.Members) == 0 {
			continue
		}
		// Do not extend a group whose existing fixed peer addresses do not
		// belong to the selected network.
		same := true
		for _, m := range v.Members {
			i := slices.IndexFunc(nodes, func(n model.Node) bool { return n.ID == m.Node })
			if i < 0 {
				same = false
				break
			}
			x, e := netip.ParseAddr(hostOf(nodes[i].ClusterAddr))
			if e != nil || !p.Contains(x) || x == p.Addr() {
				same = false
				break
			}
		}
		if !same {
			continue
		}
		for _, n := range nodes {
			if slices.ContainsFunc(v.Members, func(m model.VIPMember) bool { return m.Node == n.ID }) {
				continue
			}
			state, ok := a.peerState(n.ID)
			if !ok {
				continue
			}
			iface := autoVIPInterface(v, n, state.Live)
			if iface == "" {
				continue
			}
			member := model.VIPMember{Node: n.ID, Interface: iface}
			check := v
			check.Members = append(slices.Clone(v.Members), member)
			lookup := make(map[string]*model.Node, len(nodes))
			for i := range nodes {
				lookup[nodes[i].ID] = &nodes[i]
			}
			if err := vip.Validate(&check, lookup); err != nil {
				continue
			}
			if _, err := a.propose(ctx, "vip.member.add", system, consensus.AutoVIPMember{
				ID: v.ID, Address: v.Address, ClusterAddr: n.ClusterAddr, Member: member,
			}); err != nil {
				a.Log.Warn("automatic virtual address membership will be retried", "vip", v.ID, "node", n.Name, "error", err)
			}
			break // reevaluate the committed group on the next leader cycle
		}
	}
}
