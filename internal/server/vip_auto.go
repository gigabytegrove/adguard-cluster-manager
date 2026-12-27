package server

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sort"
	"time"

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
	if model.PolicyID(n.PolicyID) != model.PolicyID(v.PolicyID) || !n.VIPCapable || n.Maintenance || l == nil || !l.VIP.Supported || !l.AGH.DNSOK {
		return ""
	}
	if n.PolicyID != "" && (model.PolicyID(l.Sync.PolicyID) != model.PolicyID(n.PolicyID) || l.Sync.Status != "synced" || l.Sync.Revision == 0) {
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
	networks := a.serviceNetworks()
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
			host := hostOf(nodes[i].ClusterAddr)
			if v.NetworkID != "" {
				host = networks[v.NetworkID].Links[m.Node].Address
			}
			x, e := netip.ParseAddr(host)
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
			candidate := n
			if v.NetworkID != "" {
				b, ok := networks[v.NetworkID].Links[n.ID]
				if !ok {
					continue
				}
				candidate.ClusterAddr = net.JoinHostPort(b.Address, "1")
			}
			iface := autoVIPInterface(v, candidate, state.Live)
			if v.NetworkID != "" && iface != networks[v.NetworkID].Links[n.ID].Interface {
				continue
			}
			if iface == "" {
				continue
			}
			if v.NetworkID != "" {
				var result serviceCheck
				req := serviceCheckRequest{ID: v.NetworkID}
				for _, m := range v.Members {
					req.Peers = append(req.Peers, m.Node)
				}
				if err := a.call(ctx, n.ID, "network.check", req, &result); err != nil || !result.Ready {
					continue
				}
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

// planVIPPlacement spreads preferred owners within each network. Count pinned
// and temporarily unavailable groups first. Retain the current preferred
// member in a tie, minimizing unnecessary ownership changes.
func planVIPPlacement(groups []model.VIP, ready func(model.VIP) bool) (model.VIP, string) {
	groups = slices.Clone(groups)
	sort.Slice(groups, func(i, j int) bool {
		a, ea := netip.ParsePrefix(groups[i].Address)
		b, eb := netip.ParsePrefix(groups[j].Address)
		if ea == nil && eb == nil && a.Addr() != b.Addr() {
			return a.Addr().Less(b.Addr())
		}
		return groups[i].ID < groups[j].ID
	})
	type key struct{ subnet, node string }
	counts := map[key]int{}
	eligible := map[string]bool{}
	subnet := func(v model.VIP) string {
		p, err := netip.ParsePrefix(v.Address)
		if err != nil {
			return ""
		}
		return p.Masked().String()
	}
	for _, v := range groups {
		if !v.Enabled || len(v.Members) == 0 || subnet(v) == "" {
			continue
		}
		if v.AutoMembers && !v.ManualPlacement && len(v.Members) > 1 && ready(v) {
			eligible[v.ID] = true
		} else {
			counts[key{subnet(v), v.Members[0].Node}]++
		}
	}
	for _, v := range groups {
		if !eligible[v.ID] {
			continue
		}
		net := subnet(v)
		best := v.Members[0].Node
		for _, m := range v.Members[1:] {
			if counts[key{net, m.Node}] < counts[key{net, best}] {
				best = m.Node
			}
		}
		counts[key{net, best}]++
		if best != v.Members[0].Node || !v.Preempt || v.PreemptDelay < 30 {
			return v, best
		}
	}
	return model.VIP{}, ""
}

// Balancing requires consensus; already configured VRRP failover never does.
// Wait for every eligible member to finish admission and actually run VRRP.
// Never rebalance an unassigned or conflicting address during an outage.
func (a *App) balanceVIPPlacement(ctx context.Context) {
	var groups []model.VIP
	allUpdated := true
	maintenance := map[string]bool{}
	policies := map[string]string{}
	a.read(func(s *model.State) {
		for _, n := range s.Nodes {
			if !agh.AtLeast(n.Version, "1.0.1") {
				allUpdated = false
			}
			maintenance[n.ID] = n.Maintenance
			policies[n.ID] = n.PolicyID
		}
		for _, v := range s.VIPs {
			x := *v
			x.Members = slices.Clone(v.Members)
			groups = append(groups, x)
		}
	})
	if !allUpdated {
		return
	}
	now := time.Now().UnixMilli()
	v, preferred := planVIPPlacement(groups, func(v model.VIP) bool {
		owners := 0
		for _, m := range v.Members {
			if maintenance[m.Node] || m.ActivateAfter > now {
				return false
			}
			p, ok := a.peerState(m.Node)
			if !ok || p.Live == nil || !p.Live.AGH.DNSOK || !p.Live.VIP.Supported || !p.Live.VIP.Running || slices.Contains(p.Live.VIP.Duplicate, v.ID) {
				return false
			}
			if model.PolicyID(policies[m.Node]) != model.PolicyID(v.PolicyID) || (policies[m.Node] != "" && (model.PolicyID(p.Live.Sync.PolicyID) != model.PolicyID(v.PolicyID) || p.Live.Sync.Status != "synced" || p.Live.Sync.Revision == 0)) {
				return false
			}
			if p.Live.VIP.NetworkErrors[v.NetworkID] != "" || (p.Live.VIP.Error != "" && len(p.Live.VIP.NetworkErrors) == 0) {
				return false
			}
			if slices.Contains(p.Live.VIP.Owned, v.ID) {
				owners++
			}
		}
		return owners == 1
	})
	if preferred == "" {
		return
	}
	if _, err := a.propose(ctx, "vip.balance", system, consensus.AutoVIPBalance{Expected: v, Preferred: preferred}); err != nil {
		a.Log.Warn("automatic virtual address placement will be retried", "vip", v.ID, "error", err)
	}
}
