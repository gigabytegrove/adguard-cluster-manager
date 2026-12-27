package model

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

type ServiceNetwork struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	CIDR        string                 `json:"cidr"`
	VLAN        int                    `json:"vlan"`
	Enabled     bool                   `json:"enabled"`
	Links       map[string]ServiceLink `json:"links"`
}
type ServiceLink struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
	Parent    string `json:"parent"`
	Mode      string `json:"mode"`
}

var safeLink = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$")
var networkKey = regexp.MustCompile("^net_[0-9a-f]{16}$")

func usable(p netip.Prefix, a netip.Addr) bool {
	if !a.IsGlobalUnicast() || a.Is4In6() || !p.Contains(a) || a == p.Masked().Addr() {
		return false
	}
	if a.Is4() {
		b := a.As4()
		for i := p.Bits(); i < 32; i++ {
			if b[i/8]&(128>>uint(i%8)) == 0 {
				return true
			}
		}
		return false
	}
	return true
}
func (s *State) PutNetwork(n ServiceNetwork) error {
	p, e := netip.ParsePrefix(n.CIDR)
	if e != nil || p.Masked().String() != n.CIDR || p.Bits() == 0 || !networkKey.MatchString(n.ID) || strings.TrimSpace(n.Name) == "" || len(n.Name) > 64 || len(n.Description) > 512 || n.VLAN < 0 || n.VLAN > 4094 || len(n.Links) == 0 {
		return fmt.Errorf("provide a name, canonical network CIDR, optional VLAN 1–4094 and at least one node")
	}
	for id, x := range s.Networks {
		if id == n.ID {
			continue
		}
		q, _ := netip.ParsePrefix(x.CIDR)
		if p.Overlaps(q) || strings.EqualFold(x.Name, n.Name) || n.VLAN != 0 && n.VLAN == x.VLAN {
			return fmt.Errorf("network conflicts with %s", x.Name)
		}
		for k, b := range n.Links {
			if b.Interface == x.Links[k].Interface {
				return fmt.Errorf("interface already assigned to %s", x.Name)
			}
		}
	}
	for _, node := range s.Nodes {
		host, _, _ := net.SplitHostPort(node.ClusterAddr)
		ip, _ := netip.ParseAddr(host)
		if p.Contains(ip) {
			return fmt.Errorf("use the existing cluster network for management addresses")
		}
	}
	seen := map[netip.Addr]bool{}
	for id, b := range n.Links {
		ip, err := netip.ParseAddr(b.Address)
		if s.Nodes[id] == nil || !s.Nodes[id].VIPCapable || err != nil || ip.String() != b.Address || !usable(p, ip) || seen[ip] || !safeLink.MatchString(b.Interface) || b.Interface == "lo" {
			return fmt.Errorf("invalid interface, node or duplicate/unusable fixed address on %s", id)
		}
		seen[ip] = true
		switch b.Mode {
		case "existing":
			if b.Parent != "" {
				return fmt.Errorf("existing links cannot have a managed parent")
			}
		case "attached":
			if n.VLAN == 0 || !safeLink.MatchString(b.Parent) || b.Parent == "lo" || b.Parent == b.Interface || len(b.Interface) > 10 || !ip.Is4() {
				return fmt.Errorf("managed address on an existing VLAN requires an IPv4 tag, parent and interface name of at most 10 characters")
			}
		case "static", "dhcp":
			if n.VLAN == 0 || !safeLink.MatchString(b.Parent) || b.Parent == "lo" || strings.HasPrefix(b.Parent, "agcm") || b.Interface != fmt.Sprintf("agcm%d", n.VLAN) || !ip.Is4() {
				return fmt.Errorf("managed links require an IPv4 VLAN and valid parent")
			}
		default:
			return fmt.Errorf("invalid address method")
		}
	}
	for _, v := range s.VIPs {
		q, _ := netip.ParsePrefix(v.Address)
		if v.NetworkID != n.ID && p.Overlaps(q) {
			return fmt.Errorf("network overlaps %s", v.Name)
		}
		if v.NetworkID == n.ID {
			if err := n.CheckVIP(*v); err != nil {
				return err
			}
			for _, m := range v.Members {
				if s.Networks[n.ID].Links[m.Node] != n.Links[m.Node] {
					return fmt.Errorf("remove affected VIP membership before readdressing")
				}
			}
		}
	}
	if s.Networks == nil {
		s.Networks = map[string]ServiceNetwork{}
	}
	s.Networks[n.ID] = n
	return nil
}
func (n ServiceNetwork) CheckVIP(v VIP) error {
	p, err := netip.ParsePrefix(v.Address)
	if v.Enabled && v.Unicast && len(v.Members) < 2 {
		return fmt.Errorf("unicast service networks need two members")
	}
	if err != nil || n.ID == "" || v.NetworkID != n.ID || p.Masked().String() != n.CIDR || !usable(p, p.Addr()) || v.Enabled && !n.Enabled {
		return fmt.Errorf("check service network, enabled state and VIP prefix")
	}
	for _, b := range n.Links {
		if b.Address == p.Addr().String() {
			return fmt.Errorf("VIP conflicts with a fixed service address")
		}
	}
	seen := map[string]bool{}
	if len(v.Members) == 0 {
		return fmt.Errorf("select at least one service-network node")
	}
	for _, m := range v.Members {
		b, ok := n.Links[m.Node]
		if seen[m.Node] || !ok || m.Interface != b.Interface {
			return fmt.Errorf("select the assigned service interface on %s", m.Node)
		}
		seen[m.Node] = true
	}
	return nil
}
func (s *State) CheckNetworkVIP(v VIP) error {
	if v.NetworkID != "" {
		return s.Networks[v.NetworkID].CheckVIP(v)
	}
	p, _ := netip.ParsePrefix(v.Address)
	for _, n := range s.Networks {
		q, _ := netip.ParsePrefix(n.CIDR)
		if p.Overlaps(q) {
			return fmt.Errorf("select network %s", n.Name)
		}
	}
	return nil
}

// MatchServiceNetwork resolves only a configured, exact CIDR. It never guesses
// the 802.1Q tag or assigns permanent addresses from the VIP address.
func MatchServiceNetwork(networks map[string]ServiceNetwork, address string) (ServiceNetwork, bool) {
	p, err := netip.ParsePrefix(address)
	if err != nil {
		return ServiceNetwork{}, false
	}
	for _, n := range networks {
		if p.Masked().String() == n.CIDR {
			return n, true
		}
	}
	return ServiceNetwork{}, false
}

// BindServiceVIP assigns the configured interfaces, never the management
// interface, when automatic membership is selected. Preserve existing order and
// admission timers. New groups start at different preferred nodes.
func BindServiceVIP(v *VIP, n ServiceNetwork, nodes map[string]*Node, offset int) error {
	if v.NetworkID != n.ID || n.ID == "" {
		return fmt.Errorf("select a service network")
	}
	if !v.AutoMembers {
		return nil
	}
	if offset < 0 {
		offset = 0
	}
	ids := make([]string, 0, len(n.Links))
	for id := range n.Links {
		if node := nodes[id]; node != nil && node.VIPCapable && PolicyID(node.PolicyID) == PolicyID(v.PolicyID) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := nodes[ids[i]], nodes[ids[j]]
		if a.JoinedAt.Equal(b.JoinedAt) {
			return ids[i] < ids[j]
		}
		return a.JoinedAt.Before(b.JoinedAt)
	})
	if len(ids) == 0 {
		return fmt.Errorf("no eligible nodes on service network %s", n.Name)
	}
	k := offset % len(ids)
	ids = append(append([]string{}, ids[k:]...), ids[:k]...)
	old := v.Members
	v.Members = nil
	seen := map[string]bool{}
	for _, m := range old {
		if !seen[m.Node] && nodes[m.Node] != nil && nodes[m.Node].VIPCapable && PolicyID(nodes[m.Node].PolicyID) == PolicyID(v.PolicyID) {
			if b, ok := n.Links[m.Node]; ok {
				m.Interface = b.Interface
				v.Members = append(v.Members, m)
				seen[m.Node] = true
			}
		}
	}
	for _, id := range ids {
		if !seen[id] {
			v.Members = append(v.Members, VIPMember{Node: id, Interface: n.Links[id].Interface})
		}
	}
	return nil
}
