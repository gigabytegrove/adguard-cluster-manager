package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/resolver"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

type page struct {
	Before int64  `json:"before"`
	Limit  int    `json:"limit"`
	Class  string `json:"class"`
	ID     string `json:"id"`
	Name   string `json:"name"`
}

type Check struct {
	Node   string `json:"node"`
	Group  string `json:"group"`
	Name   string `json:"name"`
	Status string `json:"status"` // pass, warn, fail, skip
	Detail string `json:"detail"`
	Micros int64  `json:"us,omitempty"`
}

func normalizeSection(k string, v json.RawMessage) (json.RawMessage, error) {
	if k == resolverSection {
		x, err := resolver.Normalize(v)
		return agh.Canon(x), err
	}
	s := agh.Find(k)
	if s == nil {
		return nil, fmt.Errorf("unknown section %q", k)
	}
	x, err := s.Normalize(v)
	return agh.Canon(x), err
}

func (a *App) registerRPC() {
	type none struct{}
	// Every method listed here may be called only by an authenticated cluster member.
	a.methods = map[string]rpcFn{
		"propose": handle(func(ctx context.Context, _ string, c consensus.Command) (any, error) {
			cl := a.C()
			if cl == nil || !cl.IsLeader() {
				return nil, consensus.ErrNoLeader
			}
			if c.Op == "cluster.bootstrap" || c.Op == "cluster.recover" {
				return nil, errors.New("not allowed")
			}
			return cl.ApplyLocal(c)
		}),
		"status": handle(func(ctx context.Context, _ string, in struct{ Fresh bool }) (any, error) {
			var l *Live
			if in.Fresh {
				l = a.collect(ctx, false)
			} else {
				l = a.live.Load()
			}
			if l == nil {
				return nil, errors.New("the node is still starting")
			}
			x := *l
			x.Now = time.Now().UnixMilli()
			if c := a.C(); c != nil {
				x.Raft, x.Leader, x.Sync = c.Info(), c.Leader(), a.rec.state()
			}
			return x, nil
		}),
		"network.check": handle(func(ctx context.Context, _ string, q serviceCheckRequest) (any, error) {
			return a.checkService(ctx, q), nil
		}),
		"queries": handle(func(ctx context.Context, _ string, f store.QueryFilter) (any, error) { return a.DB.Queries(ctx, f) }),
		"events": handle(func(ctx context.Context, _ string, p page) (any, error) {
			es, err := a.DB.Events(ctx, p.Class, p.Before, p.Limit)
			for i := range es {
				es[i].Node = a.Cfg.NodeID
			}
			return es, err
		}),
		"sync.list": handle(func(ctx context.Context, _ string, p page) (any, error) {
			return a.DB.SyncList(ctx, p.Before, p.Limit)
		}),
		"sync.get": handle(func(ctx context.Context, _ string, p page) (any, error) { return a.DB.SyncGet(ctx, p.ID) }),
		"sync.run": handle(func(context.Context, string, none) (any, error) { a.rec.kick(); return true, nil }),
		"metrics": handle(func(ctx context.Context, _ string, p struct {
			From   int64
			Points int
		}) (any, error) {
			return a.DB.Metrics(ctx, p.From, p.Points)
		}),
		"resolver.history": handle(func(ctx context.Context, _ string, p struct{ Hours int }) (any, error) {
			return a.resolverHistory(ctx, p.Hours)
		}),
		"vip.events": handle(func(ctx context.Context, _ string, p page) (any, error) { return a.DB.VIPEvents(ctx, max(20, p.Limit)) }),
		"vip.yield": handle(func(_ context.Context, _ string, p struct {
			ID string
			On bool
		}) (any, error) {
			return true, a.vip.Yield(p.ID, p.On)
		}),
		"sessions": handle(func(ctx context.Context, _ string, _ none) (any, error) { return a.sessions(ctx) }),
		"logs":     handle(a.rpcLogs),
		"service":  handle(a.rpcService),
		"updates": handle(func(ctx context.Context, _ string, in struct{ Refresh bool }) (any, error) {
			a.updates.mu.Lock()
			l, at := a.updates.List, a.updates.At
			a.updates.mu.Unlock()
			incomplete := false
			for _, component := range l {
				if component.Supported && !isOSAction(component.Key) &&
					(component.Installed == "" || component.Available == "") {
					incomplete = true
					break
				}
			}
			age := time.Since(time.UnixMilli(at))
			if len(l) == 0 || (in.Refresh || incomplete) && age > 20*time.Second {
				l = a.checkUpdates(ctx, false)
			}
			return l, nil
		}),
		"update.apply": handle(func(ctx context.Context, _ string, in struct{ Component, Version string }) (any, error) {
			err := a.applyUpdate(ctx, in.Component, in.Version)
			go a.checkUpdates(a.ctx, false)
			return true, err
		}),
		"os.job.start": handle(func(ctx context.Context, peer string, in osJobRequest) (any, error) {
			return a.startOSJob(ctx, peer, in)
		}),
		"os.job.status": handle(func(_ context.Context, _ string, in osJobRequest) (any, error) { return a.osJobStatus(in.ID) }),
		"backup.create": handle(func(ctx context.Context, _ string, in struct {
			Kind, Passphrase string
			History          bool
		}) (any, error) {
			if in.Kind != "manual" {
				in.Kind = "update"
			}
			return a.createBackup(ctx, in.Kind, in.Passphrase, in.History)
		}),
		"filters":         handle(func(ctx context.Context, _ string, _ none) (any, error) { return a.client().Filters(ctx) }),
		"filters.refresh": handle(a.rpcRefresh),
		"filters.check": handle(func(ctx context.Context, _ string, q struct{ Query, PolicyID string }) (any, error) {
			valid := false
			a.read(func(s *model.State) {
				p := s.NodePolicy(a.Cfg.NodeID)
				valid = p != nil && p.ID == model.PolicyID(q.PolicyID)
			})
			if !valid {
				return nil, errors.New("node does not serve the requested policy")
			}
			var out map[string]any
			err := a.client().Do(ctx, "GET", "/filtering/check_host?"+q.Query, nil, &out)
			return out, err
		}),
		"clients.auto": handle(func(ctx context.Context, _ string, _ none) (any, error) {
			var r struct {
				Auto []map[string]any `json:"auto_clients"`
				Tags []string         `json:"supported_tags"`
			}
			err := a.client().Do(ctx, "GET", "/clients", nil, &r)
			return r, err
		}),
		"resolver.flush": handle(func(ctx context.Context, _ string, p page) (any, error) {
			if !a.Cfg.Resolver.Managed {
				return nil, errors.New("this node has no managed resolver")
			}
			err := a.res.Flush(ctx, p.Name)
			return true, errors.Join(err, a.client().Do(ctx, "POST", "/cache_clear", nil, nil))
		}),
		"diag": handle(func(ctx context.Context, _ string, _ none) (any, error) { return a.diagnose(ctx), nil }),
		"lookup": handle(func(ctx context.Context, _ string, q LookupRequest) (any, error) {
			return a.lookup(ctx, q)
		}),
		"cert.rotate": handle(func(ctx context.Context, _ string, _ none) (any, error) { return true, a.rotateCert(ctx) }),
		"agh.credentials": handle(func(context.Context, string, none) (any, error) {
			if !a.Cfg.AGH.Installed {
				return nil, errors.New("this AdGuard Home was adopted; use the credentials you already have")
			}
			p, err := secret.Open(a.key, "agh", a.Cfg.AGH.PassSealed)
			return map[string]string{"user": a.Cfg.AGH.User, "secretValue": string(p)}, err
		}),
		"agh.login": handle(func(ctx context.Context, _ string, in struct{ User, Password string }) (any, error) {
			if _, err := agh.New(a.Cfg.AGH.URL, in.User, in.Password).Status(ctx); err != nil {
				return nil, err
			}
			a.Cfg.AGH.User = in.User
			if err := a.setAGHPassword(in.Password); err != nil {
				return nil, err
			}
			a.rec.kick()
			return true, a.Cfg.Save()
		}),
		"agh.backups": handle(func(context.Context, string, none) (any, error) { return a.aghBackups(), nil }),
		"agh.backup":  handle(func(ctx context.Context, _ string, _ none) (any, error) { return a.backupAGH(ctx) }),
		"agh.restore": handle(func(ctx context.Context, _ string, p page) (any, error) { return true, a.restoreAGH(ctx, p.Name) }),
		"transfer": handle(func(_ context.Context, _ string, p page) (any, error) {
			c := a.C()
			if c == nil {
				return nil, errNoCluster
			}
			return true, c.Transfer(p.ID)
		}),
		"removed": handle(func(_ context.Context, peer string, _ none) (any, error) {
			a.event("node.self-removed", "cluster", "warning", "This node was removed from the cluster", "DNS keeps its last configuration. Set the node up again to rejoin.", a.Cfg.NodeID)
			go func() { time.Sleep(4 * time.Second); a.leaveLocal() }()
			return true, nil
		}),
	}
}

var logUnits = map[string]func(*App) string{
	"manager":  func(*App) string { return brand.Slug },
	"adguard":  func(a *App) string { return a.Cfg.AGH.Service },
	"resolver": func(a *App) string { return a.res.ServiceName() },
	"failover": func(*App) string { return vip.Unit },
}

func (a *App) rpcLogs(ctx context.Context, _ string, in struct {
	Unit  string
	Lines int
}) (any, error) {
	f := logUnits[in.Unit]
	if f == nil || f(a) == "" {
		return nil, errors.New("this log is not available")
	}
	o, err := platform.Logs(ctx, f(a), min(2000, max(20, in.Lines)))
	return secret.RedactText(o), err
}

// rpcService accepts only known components and actions, never free-form commands.
func (a *App) rpcService(ctx context.Context, _ string, in struct{ Unit, Action string }) (any, error) {
	f := logUnits[in.Unit]
	if f == nil || f(a) == "" || in.Unit == "manager" && in.Action != "restart" {
		return nil, errors.New("this service cannot be controlled")
	}
	if !slices.Contains([]string{"start", "stop", "restart"}, in.Action) {
		return nil, errors.New("unknown action")
	}
	if in.Unit == "manager" {
		go func() { time.Sleep(time.Second); os.Exit(3) }() // the service manager starts it again
		return true, nil
	}
	return true, platform.Control(ctx, f(a), in.Action)
}

func (a *App) rpcRefresh(ctx context.Context, _ string, _ struct{}) (any, error) {
	var n struct {
		Updated int `json:"updated"`
	}
	c, t := a.client(), 0
	for _, w := range []bool{false, true} {
		if err := c.Do(ctx, "POST", "/filtering/refresh", map[string]bool{"whitelist": w}, &n); err != nil {
			return nil, err
		}
		t += n.Updated
	}
	return map[string]int{"updated": t}, nil
}

type LookupRequest struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Net    string `json:"net"`
	Target string `json:"target"` // adguard, resolver, or a virtual address identifier
	DNSSEC bool   `json:"dnssec"`
}

func (a *App) lookup(ctx context.Context, q LookupRequest) (dnsprobe.Result, error) {
	to := ""
	switch q.Target {
	case "", "adguard":
		to = a.Cfg.AGH.DNSAddr
	case "resolver":
		if !a.Cfg.Resolver.Managed {
			return dnsprobe.Result{}, errors.New("this node has no managed resolver")
		}
		to = a.Cfg.Resolver.Addr
	// Explicitly selected, fixed public endpoints for comparison. Never
	// accept an arbitrary diagnostic address or change configured upstreams.
	case "probe-cloudflare":
		to = "1.1.1.1"
	case "probe-google":
		to = "8.8.8.8"
	case "probe-quad9":
		to = "9.9.9.9"
	case "probe-quad9-unfiltered":
		to = "9.9.9.10"
	case "probe-adguard":
		to = "94.140.14.14"
	case "probe-adguard-unfiltered":
		to = "94.140.14.140"
	default: // only configured virtual addresses, so this cannot be used to scan the network
		a.read(func(s *model.State) {
			if v := s.VIPs[q.Target]; v != nil {
				if p, err := netip.ParsePrefix(v.Address); err == nil {
					to = net.JoinHostPort(p.Addr().String(), "53")
				}
			}
		})
	}
	if to == "" {
		return dnsprobe.Result{}, errors.New("unknown target")
	}
	if q.Net != "tcp" {
		q.Net = "udp"
	}
	if q.Type == "" {
		q.Type = "A"
	}
	return dnsprobe.Query(ctx, to, q.Name, q.Type, q.Net, q.DNSSEC), nil
}

func (a *App) diagnose(ctx context.Context) []Check {
	out := []Check{}
	me := a.Cfg.NodeID
	add := func(group, name, status, detail string, us int64) {
		out = append(out, Check{me, group, name, status, detail, us})
	}
	pf := func(ok bool) string { return map[bool]string{true: "pass", false: "fail"}[ok] }
	probe := func(group, name, server, q, t, n string, sec bool, good func(dnsprobe.Result) (bool, string)) dnsprobe.Result {
		c, cancel := context.WithTimeout(ctx, 7*time.Second)
		defer cancel()
		r := dnsprobe.Query(c, server, q, t, n, sec)
		ok, d := good(r)
		if r.Error != "" {
			ok, d = false, r.Error
		}
		add(group, name, pf(ok), d, r.Micros)
		return r
	}
	health := func(r dnsprobe.Result) (bool, string) {
		return r.OK && len(r.Answers) > 0, fmt.Sprintf("%s with %d answers in %.1f ms", r.RCode, len(r.Answers), float64(r.Micros)/1000)
	}
	name := dnsprobe.HealthName
	if fb := a.healthFallback(); fb != "" {
		name = func() string { return fb }
	}
	d := a.Cfg.AGH.DNSAddr
	probe("DNS", "AdGuard Home over UDP", d, name(), "A", "udp", false, health)
	probe("DNS", "AdGuard Home over TCP", d, name(), "A", "tcp", false, health)
	if a.Cfg.Resolver.Managed {
		r := a.Cfg.Resolver.Addr
		probe("Resolver", "Resolver over UDP", r, dnsprobe.HealthName(), "A", "udp", false, health)
		probe("Resolver", "Resolver over TCP", r, dnsprobe.HealthName(), "A", "tcp", false, health)
		probe("Resolver", "Direct recursion", r, "iana.org", "A", "udp", false, health)
		var pol resolver.Policy
		a.read(func(s *model.State) {
			v, _, _ := s.Desired(me, resolverSection)
			_ = json.Unmarshal(v, &pol)
		})
		if pol.DNSSEC {
			probe("Resolver", "DNSSEC accepts a signed domain", r, "iana.org", "A", "udp", true, func(x dnsprobe.Result) (bool, string) {
				return x.OK && x.AD, fmt.Sprintf("%s, authenticated: %t", x.RCode, x.AD)
			})
			probe("Resolver", "DNSSEC rejects a broken signature", r, "dnssec-failed.org", "A", "udp", true, func(x dnsprobe.Result) (bool, string) {
				return x.RCode == "SERVFAIL", "answered " + x.RCode
			})
		} else {
			add("Resolver", "DNSSEC", "warn", "Validation is turned off", 0)
		}
	} else {
		add("Resolver", "Recursive resolver", "skip", "This node uses other upstream servers", 0)
	}
	type vd struct{ id, addr string }
	var vs []vd
	a.read(func(s *model.State) {
		for _, v := range s.VIPs {
			if v.Enabled {
				if p, err := netip.ParsePrefix(v.Address); err == nil {
					vs = append(vs, vd{v.ID, net.JoinHostPort(p.Addr().String(), "53")})
				}
			}
		}
	})
	for _, v := range vs {
		probe("Virtual addresses", "DNS on "+hostOf(v.addr), v.addr, name(), "A", "udp", false, health)
	}
	lv := a.vipLive(ctx)
	for _, x := range lv.Duplicate {
		add("Virtual addresses", "Duplicate address", "fail", "Another device answers for "+a.vipName(x), 0)
	}
	if lv.Error != "" {
		add("Virtual addresses", "Failover service", "fail", lv.Error, 0)
	} else if !lv.Supported {
		add("Virtual addresses", "Failover service", "skip", lv.Reason, 0)
	} else if len(vs) > 0 {
		add("Virtual addresses", "Failover service", pf(lv.Running), "Keepalived is "+map[bool]string{true: "running", false: "not running"}[lv.Running], 0)
	}
	for _, id := range a.nodeIDs() {
		if id == me {
			continue
		}
		t0 := time.Now()
		c, cancel := context.WithTimeout(ctx, 6*time.Second)
		var l Live
		err := a.call(c, id, "status", nil, &l)
		cancel()
		us := time.Since(t0).Microseconds()
		if err != nil {
			add("Cluster", "Connection to "+a.nodeName(id), "fail", err.Error(), us)
			continue
		}
		add("Cluster", "Connection to "+a.nodeName(id), "pass", fmt.Sprintf("Encrypted and authenticated, %.1f ms", float64(us)/1000), us)
		if skew := l.Now - time.Now().UnixMilli() + us/2000; skew > 5000 || skew < -5000 {
			add("Cluster", "Clock of "+a.nodeName(id), "warn", fmt.Sprintf("Differs by %.1f seconds", float64(skew)/1000), 0)
		}
	}
	if c := a.C(); c != nil {
		add("Cluster", "Configuration leader", pf(c.Leader() != ""), map[bool]string{true: a.nodeName(c.Leader()), false: "No leader. Changes are paused"}[c.Leader() != ""], 0)
	}
	if i, err := a.identity(); err == nil {
		if c, err := pki.ParseCert(pemOf(i)); err == nil {
			left := time.Until(c.NotAfter)
			add("Cluster", "Node certificate", map[bool]string{true: "pass", false: "warn"}[left > 14*24*time.Hour], fmt.Sprintf("Valid for %d more days", int(left.Hours()/24)), 0)
		}
	}
	s := a.rec.state()
	add("Configuration", "Matches the cluster", map[string]string{"synced": "pass", "held": "warn"}[s.Status]+map[bool]string{true: "fail"}[s.Status != "synced" && s.Status != "held"], strings.TrimSpace("Status: "+s.Status+". "+s.Error), 0)
	for _, x := range []struct {
		n string
		p int
	}{{"DNS port", portOf(d, 53)}, {"Resolver port", portOf(a.Cfg.Resolver.Addr, 5335)}} {
		if x.n == "Resolver port" && !a.Cfg.Resolver.Managed {
			continue
		}
		_, by := platform.PortBusy("127.0.0.1", x.p)
		want := map[string]string{"DNS port": "AdGuardHome", "Resolver port": "unbound"}[x.n]
		st := "pass"
		if by == "" {
			st, by = "skip", "The owner could not be determined"
		} else if !strings.Contains(strings.ToLower(by), strings.ToLower(want[:7])) && !a.Cfg.AGH.Container {
			st = "fail"
		}
		add("Ports", fmt.Sprintf("%s %d", x.n, x.p), st, by, 0)
	}
	if k, ok := platform.ClockSynced(); k {
		add("System", "Clock", map[bool]string{true: "pass", false: "warn"}[ok], map[bool]string{true: "Synchronized", false: "Not synchronized. DNSSEC and certificates depend on correct time"}[ok], 0)
	}
	if l := a.live.Load(); l != nil && l.System.DiskTotal > 0 {
		p := 100 * float64(l.System.DiskUsed) / float64(l.System.DiskTotal)
		add("System", "Disk space", map[bool]string{true: "pass", false: "warn"}[p < 92], fmt.Sprintf("%.0f%% used", p), 0)
	}
	add("System", "Local database", pf(a.DB.Integrity(ctx) == "ok"), fmt.Sprintf("%.1f MB", float64(a.DB.Size())/1e6), 0)
	return out
}
