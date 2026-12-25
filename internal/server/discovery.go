package server

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/hashicorp/mdns"
)

// Discovered is an unauthenticated announcement heard on the local network. It is
// shown to the user and never grants trust.
type Discovered struct {
	Node        string `json:"node"`
	Name        string `json:"name"`
	Cluster     string `json:"cluster,omitempty"`
	ClusterName string `json:"clusterName,omitempty"`
	Address     string `json:"address"`
	Mgmt        string `json:"mgmt"`
	ClusterAddr string `json:"clusterAddr"`
	Version     string `json:"version"`
	Platform    string `json:"platform"`
	Open        bool   `json:"open"` // waiting to be set up
	VIP         bool   `json:"vip"`
	Seen        int64  `json:"seen"`
}

type discoveryTable struct {
	mu sync.Mutex
	m  map[string]Discovered
}

func (a *App) discoveredList() []Discovered {
	a.discovered.mu.Lock()
	defer a.discovered.mu.Unlock()
	out := []Discovered{}
	for k, d := range a.discovered.m {
		if time.Since(time.UnixMilli(d.Seen)) > 5*time.Minute {
			delete(a.discovered.m, k)
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func txtSafe(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

func (a *App) announcement() []string {
	cid, cname := "", ""
	a.read(func(s *model.State) { cid, cname = s.Cluster.ID, s.Cluster.Name })
	open, ok := "0", "0"
	if a.C() == nil {
		open = "1"
	}
	if y, _ := a.vip.Supported(); y {
		ok = "1"
	}
	return []string{"v=1", "id=" + a.Cfg.NodeID, "name=" + txtSafe(a.Cfg.NodeName), "cid=" + cid, "cname=" + txtSafe(cname), "ver=" + brand.Version, "open=" + open, "vip=" + ok,
		fmt.Sprintf("mport=%d", portOf(a.Cfg.MgmtListen, brand.DefaultMgmtPort)), "os=" + runtimeOS()}
}

var badHost = regexp.MustCompile(`[^A-Za-z0-9-]+`)

func (a *App) discoveryLoop() {
	var servers []*mdns.Server
	stop := func() {
		for _, s := range servers {
			_ = s.Shutdown()
		}
		servers = nil
	}
	defer stop()
	last := ""
	silent := log.New(io.Discard, "", 0)
	for {
		ifs := multicastInterfaces()
		key := strings.Join(a.announcement(), "|")
		for _, i := range ifs {
			key += "|" + i.iface.Name + i.ip.String()
		}
		if key != last {
			stop()
			last = key
			if a.settings().DiscoveryAdvertise {
				for _, i := range ifs {
					host := strings.Trim(badHost.ReplaceAllString(a.Cfg.NodeName, "-"), "-")
					if host == "" {
						host = "node"
					}
					svc, err := mdns.NewMDNSService(a.Cfg.NodeID, brand.MDNSService, "", host+"-"+a.Cfg.NodeID[5:11]+".local.", portOf(a.Cfg.ClusterListen, brand.DefaultClusterPort), []net.IP{i.ip}, a.announcement())
					if err != nil {
						continue
					}
					if s, err := mdns.NewServer(&mdns.Config{Zone: svc, Iface: &i.iface, Logger: silent}); err == nil {
						servers = append(servers, s)
					}
				}
			}
		}
		for _, i := range ifs {
			a.browse(i.iface, silent)
		}
		d := 90 * time.Second
		if a.C() == nil || a.uiActive() {
			d = 10 * time.Second
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(d):
		}
	}
}

type mcast struct {
	iface net.Interface
	ip    net.IP
}

func multicastInterfaces() (out []mcast) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0 || i.Flags&net.FlagLoopback != 0 || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "veth") || strings.HasPrefix(i.Name, "br-") {
			continue
		}
		as, _ := i.Addrs()
		for _, x := range as {
			if n, ok := x.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLinkLocalUnicast() {
				out = append(out, mcast{i, n.IP.To4()})
				break // the first address is the stable one; virtual addresses are added later
			}
		}
	}
	return
}

func (a *App) browse(i net.Interface, l *log.Logger) {
	ch := make(chan *mdns.ServiceEntry, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range ch {
			f := map[string]string{}
			for _, x := range e.InfoFields {
				k, v, _ := strings.Cut(x, "=")
				f[k] = v
			}
			if f["v"] != "1" || f["id"] == "" || f["id"] == a.Cfg.NodeID || e.AddrV4 == nil || !strings.HasPrefix(f["id"], "node_") {
				continue
			}
			ip := e.AddrV4.String()
			d := Discovered{Node: f["id"], Name: txtSafe(f["name"]), Cluster: f["cid"], ClusterName: txtSafe(f["cname"]), Address: ip, Mgmt: net.JoinHostPort(ip, f["mport"]), ClusterAddr: net.JoinHostPort(ip, fmt.Sprint(e.Port)),
				Version: txtSafe(f["ver"]), Platform: txtSafe(f["os"]), Open: f["open"] == "1", VIP: f["vip"] == "1", Seen: time.Now().UnixMilli()}
			a.discovered.mu.Lock()
			if a.discovered.m == nil {
				a.discovered.m = map[string]Discovered{}
			}
			if len(a.discovered.m) < 500 { // announcements are untrusted input
				a.discovered.m[d.Node] = d
			}
			a.discovered.mu.Unlock()
		}
	}()
	ctx, cancel := context.WithTimeout(a.ctx, 4*time.Second)
	defer cancel()
	_ = mdns.QueryContext(ctx, &mdns.QueryParam{Service: brand.MDNSService, Domain: "local", Timeout: 2 * time.Second, Interface: &i, Entries: ch, DisableIPv6: true, Logger: l})
	close(ch)
	<-done
}

// openNodes are discovered machines that are not members yet.
func (a *App) openNodes() []Discovered {
	ids := a.nodeIDs()
	return slices.DeleteFunc(a.discoveredList(), func(d Discovered) bool { return slices.Contains(ids, d.Node) })
}
