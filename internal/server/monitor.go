package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/resolver"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/security"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/telemetry"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

func totalMem() uint64 { return telemetry.TotalMemory() }

type AGHLive struct {
	OK         bool     `json:"ok"`
	Error      string   `json:"error,omitempty"`
	Version    string   `json:"version"`
	Protection bool     `json:"protection"`
	PausedMs   int64    `json:"pausedMs"`
	DNSOK      bool     `json:"dnsOk"`
	DNSError   string   `json:"dnsError,omitempty"`
	DNSMicros  int64    `json:"dnsUs"`
	Addresses  []string `json:"addresses"`
	Container  bool     `json:"container"`
	URL        string   `json:"url"`
}
type ResolverLive struct {
	Managed bool           `json:"managed"`
	OK      bool           `json:"ok"`
	Error   string         `json:"error,omitempty"`
	Addr    string         `json:"addr"`
	Stats   resolver.Stats `json:"stats"`
}
type VIPLive struct {
	Supported     bool              `json:"supported"`
	Reason        string            `json:"reason,omitempty"`
	Running       bool              `json:"running"`
	Error         string            `json:"error,omitempty"`
	Owned         []string          `json:"owned"`
	NetworkErrors map[string]string `json:"networkErrors,omitempty"`
	Duplicate     []string          `json:"duplicate"` // addresses answered by unexpected hardware
}

// Live is a point-in-time report by a node about itself.
type Live struct {
	Node       string                   `json:"node"`
	TS         int64                    `json:"ts"`
	Now        int64                    `json:"now"`
	Version    string                   `json:"version"`
	OS         string                   `json:"os"`
	Arch       string                   `json:"arch"`
	Distro     string                   `json:"distro"`
	Go         string                   `json:"go"`
	Started    int64                    `json:"started"`
	System     telemetry.System         `json:"system"`
	AGH        AGHLive                  `json:"agh"`
	Resolver   ResolverLive             `json:"resolver"`
	VIP        VIPLive                  `json:"vip"`
	Raft       consensus.Info           `json:"raft"`
	Leader     string                   `json:"leader"`
	Sync       SyncState                `json:"sync"`
	Services   []platform.ServiceStatus `json:"services"`
	Interfaces []platform.IfaceAddr     `json:"interfaces"`
	Totals     *telemetry.Totals        `json:"totals"` // nil when unavailable
	Queries    struct {
		Enabled bool   `json:"enabled"`
		At      int64  `json:"at"`
		Error   string `json:"error,omitempty"`
	} `json:"queries"`
	DBBytes     int64     `json:"dbBytes"`
	ClockKnown  bool      `json:"clockKnown"`
	ClockSynced bool      `json:"clockSynced"`
	CertExpires time.Time `json:"certExpires"`
}

var started = time.Now()

func (a *App) collect(ctx context.Context, full bool) *Live {
	prev := a.live.Load()
	l := &Live{Node: a.Cfg.NodeID, TS: time.Now().UnixMilli(), Version: brand.Version, OS: runtime.GOOS, Arch: platform.Arch(), Distro: platform.OSRelease().Name, Go: runtime.Version(), Started: started.UnixMilli()}
	l.System = telemetry.ReadSystem(ctx, a.Paths.Data)
	l.Interfaces = platform.DescribeInterfaces(ctx, platform.Addresses())
	l.ClockKnown, l.ClockSynced = platform.ClockSynced()
	if a.Cfg.AGH.URL != "" {
		g := AGHLive{Container: a.Cfg.AGH.Container, URL: a.Cfg.AGH.URL}
		c := a.client()
		if s, err := c.Status(ctx); err != nil {
			g.Error = err.Error()
		} else {
			g.OK, g.Version, g.Protection, g.PausedMs, g.Addresses = true, s.Version, s.ProtectionEnabled, s.ProtectionDuration, s.DNSAddresses
		}
		t0 := time.Now()
		if err := dnsprobe.Health(ctx, a.Cfg.AGH.DNSAddr, a.healthFallback()); err != nil {
			g.DNSError = err.Error()
		} else {
			g.DNSOK = true
		}
		g.DNSMicros = time.Since(t0).Microseconds()
		l.AGH = g
		if g.OK && (full || prev == nil || prev.Totals == nil) {
			if t, err := telemetry.ReadTotals(ctx, c); err == nil {
				l.Totals = &t
			}
		} else if prev != nil && g.OK {
			l.Totals = prev.Totals
		}
	}
	l.Resolver = ResolverLive{Managed: a.Cfg.Resolver.Managed, Addr: a.Cfg.Resolver.Addr}
	if a.Cfg.Resolver.Managed {
		if err := a.res.Healthy(ctx); err != nil {
			l.Resolver.Error = err.Error()
		} else {
			l.Resolver.OK = true
		}
		if full || prev == nil {
			l.Resolver.Stats, _ = a.res.Stats(ctx)
		} else {
			l.Resolver.Stats = prev.Resolver.Stats
		}
	}
	l.VIP = a.vipLive(ctx)
	if full || prev == nil {
		l.Services = a.serviceList(ctx)
	} else {
		l.Services = prev.Services
	}
	if c := a.C(); c != nil {
		l.Raft, l.Leader = c.Info(), c.Leader()
		l.Sync = a.rec.state()
	}
	if prev != nil {
		l.Queries = prev.Queries
	}
	l.DBBytes = a.DB.Size()
	if i, err := a.identity(); err == nil {
		if c, err := pki.ParseCert(pemOf(i)); err == nil {
			l.CertExpires = c.NotAfter
		}
	}
	return l
}

func (a *App) serviceList(ctx context.Context) []platform.ServiceStatus {
	out := []platform.ServiceStatus{platform.Service(ctx, brand.Slug)}
	if a.Cfg.AGH.Service != "" {
		out = append(out, platform.Service(ctx, a.Cfg.AGH.Service))
	}
	if a.Cfg.Resolver.Managed {
		out = append(out, platform.Service(ctx, a.res.ServiceName()))
	}
	if ok, _ := a.vip.Supported(); ok {
		out = append(out, a.vip.Status(ctx))
	}
	return out
}

// healthLoop refreshes this node's status and raises local health events.
func (a *App) healthLoop() {
	type st struct {
		bad   int
		alarm bool
	}
	var dns, res st
	// Two consecutive failures raise an alarm and two successes clear it.
	step := func(s *st, ok bool, down, up func()) {
		if ok {
			if s.bad > 0 {
				s.bad = min(s.bad, 2) - 1
			}
			if s.bad == 0 && s.alarm {
				s.alarm = false
				up()
			}
			return
		}
		if s.bad++; s.bad == 2 && !s.alarm {
			s.alarm = true
			down()
		}
	}
	for n := 0; ; n++ {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		l := a.collect(ctx, n%6 == 0)
		cancel()
		a.live.Store(l)
		if a.C() != nil && !a.Cfg.Removed && l.AGH.URL != "" {
			step(&dns, l.AGH.DNSOK, func() {
				a.event("dns.unhealthy", "dns", "critical", "DNS stopped answering on "+a.Cfg.NodeName, l.AGH.DNSError, a.Cfg.NodeID)
			}, func() {
				a.event("dns.recovered", "dns", "info", "DNS is answering again on "+a.Cfg.NodeName, "", a.Cfg.NodeID)
			})
			if l.Resolver.Managed {
				step(&res, l.Resolver.OK, func() {
					a.event("resolver.unhealthy", "dns", "error", "The recursive resolver stopped answering on "+a.Cfg.NodeName, l.Resolver.Error, a.Cfg.NodeID)
				}, func() {
					a.event("resolver.recovered", "dns", "info", "The recursive resolver recovered on "+a.Cfg.NodeName, "", a.Cfg.NodeID)
				})
			}
			a.hub.send("status", nil)
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (a *App) uiActive() bool { return time.Since(time.UnixMilli(a.uiSeen.Load())) < 40*time.Second }

// peerLoop polls peers often on the leader or while someone is watching, and
// rarely otherwise.
func (a *App) peerLoop(ctx context.Context) {
	for {
		a.pollPeers(ctx)
		d := 30 * time.Second
		if c := a.C(); c != nil && (c.IsLeader() || a.uiActive() || c.Leader() == "") {
			d = 5 * time.Second
		}
		for t := time.Now(); time.Since(t) < d; {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			if c := a.C(); c != nil && time.Since(t) > 5*time.Second && (c.IsLeader() || a.uiActive()) {
				break
			}
		}
	}
}

// watchCluster reports leadership and quorum changes.
func (a *App) watchCluster(ctx context.Context, c *consensus.Cluster) {
	last, lost, since := "", false, time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		l := c.Leader()
		if l != "" {
			if lost {
				lost = false
				if c.IsLeader() {
					a.event("quorum.restored", "cluster", "info", "The cluster has a majority again", "Configuration changes are possible.", "")
				}
			}
			if l != last && last != "" && l == c.NodeID {
				a.event("leader.changed", "cluster", "warning", a.nodeName(l)+" is now the configuration leader", "The previous leader was "+a.nodeName(last)+".", l)
			}
			if l != last {
				last = l
				a.hub.send("cluster", nil)
			}
			since = time.Now()
			continue
		}
		if !lost && time.Since(since) > 15*time.Second {
			lost = true
			a.hub.send("cluster", nil)
			// Without a leader, the lowest reachable node reports, so one alert is sent rather than several.
			first := c.NodeID
			for _, id := range a.nodeIDs() {
				if id < first && a.peerHealthy(id) {
					first = id
				}
			}
			if first == c.NodeID {
				a.event("quorum.lost", "cluster", "critical", "The cluster lost its majority", "DNS keeps working with the last configuration. Changes are paused until enough voting nodes return.", "")
			}
		}
	}
}

// leaderLoop performs duties that only the leader may do.
func (a *App) leaderLoop(ctx context.Context, c *consensus.Cluster) {
	down, met := map[string]bool{}, map[string]bool{}
	leading := time.Time{}
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		if !c.IsLeader() {
			leading = time.Time{}
			clear(down)
			continue
		}
		if leading.IsZero() {
			if c.Barrier() != nil {
				continue
			}
			leading = time.Now()
		}
		if err := c.Converge(); err != nil {
			a.Log.Warn("membership update will be retried", "error", err)
		}
		if time.Since(leading) > 15*time.Second {
			for _, id := range a.nodeIDs() {
				if id == c.NodeID {
					continue
				}
				ok := a.peerHealthy(id)
				if ok {
					met[id] = true
				} else if !met[id] && a.joinedWithin(id, time.Minute) {
					continue // still starting for the first time
				}
				if !ok && !down[id] {
					down[id] = true
					a.event("node.offline", "cluster", "critical", a.nodeName(id)+" is offline", "Other nodes keep answering DNS.", id)
				} else if ok && down[id] {
					down[id] = false
					a.event("node.online", "cluster", "info", a.nodeName(id)+" is back online", "", id)
				}
			}
		}
		st := a.settings()
		if st.AutoVoters && n%2 == 0 {
			var id, role string
			a.read(func(s *model.State) { id, role = consensus.BalanceRoles(s, c.NodeID, a.peerHealthy) })
			if id != "" {
				_, _ = a.propose(ctx, "node.patch", system, consensus.NodePatch{ID: id, Role: &role})
			}
		}
		if n%5 == 0 {
			a.leaderVIPCheck()
			a.includeVIPMembers(ctx)
			a.balanceVIPPlacement(ctx)
		}
		a.resumePlan()
		if n%30 == 0 {
			a.scheduleUpdates(ctx)
		}
	}
}

func (a *App) queryLoop(ctx context.Context) {
	col := &telemetry.Collector{DB: a.DB}
	note := func(at int64, err string, on bool) {
		if l := a.live.Load(); l != nil {
			x := *l
			x.Queries.Enabled, x.Queries.Error = on, err
			if at > 0 {
				x.Queries.At = at
			}
			a.live.CompareAndSwap(l, &x)
		}
	}
	for {
		s := a.settings()
		d := time.Duration(max(2, s.QueryPollSeconds)) * time.Second
		if a.uiActive() {
			d = min(d, 2*time.Second)
		} else {
			d = max(d, 10*time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-a.hub.wake:
		case <-time.After(d):
		}
		if !s.QueryCollection || a.Cfg.AGH.URL == "" {
			note(0, "", false)
			continue
		}
		col.C = a.client()
		c, cancel := context.WithTimeout(ctx, 60*time.Second)
		fresh, err := col.Poll(c)
		cancel()
		if err != nil {
			note(0, err.Error(), true)
			continue
		}
		note(time.Now().UnixMilli(), "", true)
		if len(fresh) == 0 {
			continue
		}
		lim := security.Limits{Tunnel: s.TunnelDetection, UniqueLabels: max(10, s.TunnelUniqueLabels), LabelLength: max(8, s.TunnelLabelLength), Bypass: s.BypassDetection}
		for i := len(fresh) - 1; i >= 0; i-- {
			fresh[i].Node = a.Cfg.NodeID
			for _, e := range a.det.Inspect(fresh[i], lim) {
				a.emit(e)
			}
		}
		a.hub.sendQueries(fresh)
	}
}

// Metric is one stored sample. Counter fields are deltas since the previous sample.
type Metric struct {
	TS       int64   `json:"ts"`
	CPU      float64 `json:"cpu"`
	Mem      float64 `json:"mem"`
	Disk     float64 `json:"disk"`
	Rx       uint64  `json:"rx"`
	Tx       uint64  `json:"tx"`
	Queries  *int64  `json:"queries"` // nil when DNS telemetry was unavailable
	Blocked  *int64  `json:"blocked"`
	Latency  float64 `json:"latencyMs"`
	DNSOK    bool    `json:"dnsOk"`
	Resolver bool    `json:"resolverOk"`
}

func (a *App) metricLoop(ctx context.Context) {
	var prev telemetry.System
	last := time.Now().UnixMilli()
	bogus := -1.0
	for {
		s := a.settings()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(max(15, s.MetricSeconds)) * time.Second):
		}
		l := a.live.Load()
		if l == nil {
			continue
		}
		y := l.System
		m := Metric{TS: time.Now().UnixMilli(), CPU: y.CPU, DNSOK: l.AGH.DNSOK, Resolver: l.Resolver.OK, Latency: float64(l.AGH.DNSMicros) / 1000}
		if y.MemTotal > 0 {
			m.Mem = 100 * float64(y.MemUsed) / float64(y.MemTotal)
		}
		if y.DiskTotal > 0 {
			m.Disk = 100 * float64(y.DiskUsed) / float64(y.DiskTotal)
		}
		if prev.TS > 0 && y.RxBytes >= prev.RxBytes && y.TxBytes >= prev.TxBytes {
			m.Rx, m.Tx = y.RxBytes-prev.RxBytes, y.TxBytes-prev.TxBytes
		}
		if s.QueryCollection && l.Queries.Error == "" && l.Queries.At > last-60000 {
			if t, b, err := a.DB.CountQueries(ctx, last, m.TS); err == nil {
				m.Queries, m.Blocked = &t, &b
			}
		}
		prev, last = y, m.TS
		_ = a.DB.AddMetric(m.TS, m)
		if l.Resolver.OK {
			b := l.Resolver.Stats.Bogus
			if bogus >= 0 && b > bogus {
				a.event("security.dnssec", "security", "warning", "DNSSEC validation failed on "+a.Cfg.NodeName, fmt.Sprintf("Forged or damaged answers discarded: %.0f. ", b-bogus)+"A misconfigured domain is the usual cause; tampering is also possible.", a.Cfg.NodeID)
			}
			bogus = b
		}
	}
}

func (a *App) maintenanceLoop() {
	lastBackup := ""
	a.DB.Get("backup.day", &lastBackup)
	for n := 0; ; n++ {
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(time.Minute):
		}
		s := a.settings()
		if n%30 == 1 {
			if err := a.DB.Maintain(store.Retention{QueryDays: s.QueryRetentionDays, QueryRows: s.QueryMaxRows, MetricDays: s.MetricRetentionDays, EventDays: s.EventRetentionDays, SyncDays: s.SyncRetentionDays}); err != nil {
				a.Log.Warn("local database maintenance failed", "error", err)
			}
		}
		if a.C() == nil {
			continue
		}
		now := time.Now()
		if day := now.Format("2006-01-02"); s.BackupEnabled && now.Hour() == s.BackupHour && day != lastBackup {
			lastBackup = day
			_ = a.DB.Set("backup.day", day)
			if _, err := a.createBackup(a.ctx, "automatic", "", false); err != nil {
				a.event("backup.failed", "backup", "error", "The automatic backup failed on "+a.Cfg.NodeName, err.Error(), "")
			}
			a.pruneBackups(s.BackupKeep)
		}
		if n%60 == 2 {
			a.renewCert(a.ctx)
			a.checkFeeds(a.ctx)
			a.selfReport(a.ctx)
		}
		if n%5 == 0 && !s.ManagerFollowDisabled {
			a.followManagerVersion(a.ctx)
		}
		if n%360 == 3 && s.UpdateCheck {
			a.checkUpdates(a.ctx, true)
		}
	}
}

// selfReport keeps the replicated description of this node current.
func (a *App) selfReport(ctx context.Context) {
	ok, why := a.vip.Supported()
	ok = ok && !a.Cfg.VIPDisabled
	v := brand.Version
	changed := false
	a.read(func(s *model.State) {
		if n := s.Nodes[a.Cfg.NodeID]; n != nil {
			changed = n.Version != v || n.VIPCapable != ok || n.VIPReason != why
		}
	})
	if changed {
		_, _ = a.propose(ctx, "node.patch", system, consensus.NodePatch{ID: a.Cfg.NodeID, Version: &v, VIPCapable: &ok, VIPReason: &why})
	}
}

// checkFeeds reports lists that AdGuard Home could not keep up to date.
func (a *App) checkFeeds(ctx context.Context) {
	f, err := a.client().Filters(ctx)
	if err != nil || f.Interval == 0 {
		return
	}
	for _, l := range f.Filters {
		if !l.Enabled {
			continue
		}
		t, err := time.Parse(time.RFC3339, l.LastUpdated)
		late := err == nil && time.Since(t) > time.Duration(3*f.Interval)*time.Hour+time.Hour
		if l.RulesCount == 0 || late {
			why := "It contains no usable rules."
			if late {
				why = "The last successful update was " + t.Format("2 Jan 15:04") + "."
			}
			a.event("feed.failed", "security", "warning", "The list "+l.Name+" is not updating on "+a.Cfg.NodeName, why+" "+l.URL, l.URL)
		}
	}
}

// event records something noteworthy and passes it to the notifier.
func (a *App) event(kind, class, sev, title, detail, subject string) {
	a.emit(store.Event{TS: time.Now().UnixMilli(), Kind: kind, Class: class, Severity: sev, Title: title, Detail: detail, Subject: subject})
}
func (a *App) emit(e store.Event) {
	if e.Node = a.Cfg.NodeID; e.ID == "" {
		e.ID = secret.ID("ev")
	}
	if err := a.DB.AddEvent(e); err != nil {
		a.Log.Warn("event could not be stored", "error", err)
	}
	a.Log.Info("event", "kind", e.Kind, "severity", e.Severity, "title", e.Title)
	a.hub.send("event", e)
	a.notifier.push(e)
}

// Virtual addresses.
var vipKick = make(chan struct{}, 1)

func (a *App) kickVIP() {
	select {
	case vipKick <- struct{}{}:
	default:
	}
}

var vipState struct {
	sync.Mutex
	err           string
	dup           []string
	last          map[string]string
	networkErrors map[string]string
}

func (a *App) vipLive(ctx context.Context) VIPLive {
	ok, why := a.vip.Supported()
	if a.Cfg.VIPDisabled {
		ok, why = false, "Virtual addresses were turned off for this node."
	}
	v := VIPLive{Supported: ok, Reason: why, Owned: []string{}, Duplicate: []string{}}
	var all []model.VIP
	a.read(func(s *model.State) {
		for _, x := range s.VIPs {
			all = append(all, *x)
		}
	})
	lclInterfaces := platform.Addresses()
	for _, x := range all {
		if localVIPOwned(x, a.Cfg.NodeID, lclInterfaces) {
			v.Owned = append(v.Owned, x.ID)
		}
	}
	if supported, _ := a.vip.Supported(); supported {
		v.Running = a.vip.Status(ctx).Active
	}
	vipState.Lock()
	v.Error = vipState.err
	v.NetworkErrors = maps.Clone(vipState.networkErrors)
	v.Duplicate = append(v.Duplicate, vipState.dup...)
	vipState.Unlock()
	return v
}

func (a *App) vipInput() (in vip.Input, maintenance bool) {
	in = vip.Input{Node: a.Cfg.NodeID, PeerIP: map[string]string{}, CheckAddr: a.Cfg.AGH.DNSAddr, Fallback: a.healthFallback()}
	var pol resolver.Policy
	a.read(func(s *model.State) {
		for _, v := range s.VIPs {
			x := cloneVIP(*v)
			x.Members = slices.DeleteFunc(x.Members, func(m model.VIPMember) bool {
				n := s.Nodes[m.Node]
				if n == nil || model.PolicyID(n.PolicyID) != model.PolicyID(x.PolicyID) {
					return true
				}
				if n.PolicyID == "" {
					return false
				}
				ack := s.Status[n.ID]
				return ack == nil || model.PolicyID(ack.PolicyID) != model.PolicyID(n.PolicyID) || ack.Status != "applied" || ack.Revision == 0
			})
			if len(x.Members) > 0 {
				in.VIPs = append(in.VIPs, x)
			}
		}
		in.Networks = snapshotNetworks(s)
		for id, n := range s.Nodes {
			in.PeerIP[id] = hostOf(n.ClusterAddr)
		}
		if n := s.Nodes[a.Cfg.NodeID]; n != nil {
			maintenance = n.Maintenance
		}
		v, _, _ := s.Desired(a.Cfg.NodeID, resolverSection)
		_ = json.Unmarshal(v, &pol)
	})
	switch {
	case !a.Cfg.Resolver.Managed || a.Cfg.Resolver.RootHints != "":
	case pol.ForwardAll:
		if !pol.ForwardTLS {
			for _, s := range pol.ForwardServers {
				h, p, ok := strings.Cut(s, "@")
				if !ok {
					p = "53"
				}
				in.Reach = append(in.Reach, net.JoinHostPort(h, p))
			}
		}
	default: // a.root-servers.net and friends; any answer proves that recursion can work
		in.Reach = []string{"198.41.0.4:53", "199.9.14.201:53", "192.33.4.12:53", "199.7.91.13:53", "192.5.5.241:53", "192.36.148.17:53", "193.0.14.129:53", "199.7.83.42:53"}
	}
	return
}

func (a *App) vipLoop(ctx context.Context) {
	probe := map[string]time.Time{} // outage start per address
	fails := 0
	kicked := true
	next := time.Now()
	for {
		wait := 2 * time.Second
		if len(probe) > 0 {
			wait = 200 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-vipKick:
			kicked = true
			time.Sleep(200 * time.Millisecond)
		case <-time.After(wait):
		}
		in, maint := a.vipInput()
		if a.Cfg.VIPDisabled {
			in.VIPs = nil
		}
		if err := a.vip.SetMaintenance(maint); err != nil {
			a.Log.Warn("maintenance state could not be saved", "error", err)
		}
		if kicked || time.Now().After(next) {
			kicked = false
			next = time.Now().Add(30 * time.Second)
			c, cancel := context.WithTimeout(ctx, 60*time.Second)
			mine := slices.ContainsFunc(in.VIPs, func(v model.VIP) bool {
				return slices.ContainsFunc(v.Members, func(m model.VIPMember) bool { return m.Node == a.Cfg.NodeID })
			})
			if !mine {
				in.VIPs = nil
			}
			networkErrors, linkErr := reconcileLinks(c, &in)
			invalidErr := in.IsolateInvalidServiceVIPs()
			err := errors.Join(linkErr, invalidErr, a.vip.Apply(c, in))
			cancel()
			vipState.Lock()
			vipState.err = errText(err)
			vipState.networkErrors = networkErrors
			vipState.Unlock()
			if err != nil {
				if fails++; fails == 2 {
					a.event("vip.config", "vip", "error", "Virtual addresses could not be configured on "+a.Cfg.NodeName, err.Error(), a.Cfg.NodeID)
				}
			} else {
				fails = 0
			}
			a.probeDuplicates(in.VIPs)
		}
		for _, e := range a.vip.Events() {
			id := e.VIP
			vipState.Lock()
			if vipState.last == nil {
				vipState.last = map[string]string{}
			}
			e.Prev = vipState.last[id]
			vipState.last[id] = e.State
			vipState.Unlock()
			_ = a.DB.AddVIPEvent(e)
			if e.State == "master" {
				a.event("vip.failover", "vip", "warning", a.Cfg.NodeName+" now holds "+a.vipName(id), "", id)
			}
			a.hub.send("vip", nil)
		}
		// Standby members time real DNS outages on each address from the outside.
		for _, v := range in.VIPs {
			if !v.Enabled || !slices.ContainsFunc(v.Members, func(m model.VIPMember) bool { return m.Node == a.Cfg.NodeID }) {
				continue
			}
			if v.NetworkID != "" && serviceAddressReady(in.Networks[v.NetworkID], in.Node, platform.Addresses()) != nil {
				delete(probe, v.ID)
				continue
			}
			t0 := time.Now()
			ip, _ := netip.ParsePrefix(v.Address)
			c, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
			err := dnsprobe.Health(c, net.JoinHostPort(ip.Addr().String(), "53"), in.Fallback)
			cancel()
			since, out := probe[v.ID]
			switch {
			case err != nil && !out:
				probe[v.ID] = t0
			case err == nil && out:
				delete(probe, v.ID)
				ms := time.Since(since).Milliseconds()
				_ = a.DB.AddVIPEvent(store.VIPEvent{TS: time.Now().UnixMilli(), VIP: v.ID, State: "answering", Duration: ms})
				a.hub.send("vip", nil)
			case err != nil && out && time.Since(since) > time.Minute:
				probe[v.ID] = since // keep timing, but probe slowly during a long outage
				time.Sleep(2 * time.Second)
			}
		}
	}
}

func (a *App) vipName(id string) (n string) {
	n = id
	a.read(func(s *model.State) {
		for k, v := range s.VIPs {
			if k == id || strings.ReplaceAll(k, "-", "_") == id {
				n = v.Address
			}
		}
	})
	return
}

func (a *App) probeDuplicates(vs []model.VIP) {
	var dup []string
	for _, v := range vs {
		p, err := netip.ParsePrefix(v.Address)
		i := slices.IndexFunc(v.Members, func(m model.VIPMember) bool { return m.Node == a.Cfg.NodeID })
		if err != nil || i < 0 || !v.Enabled || !p.Addr().Is4() {
			continue
		}
		macs, err := platform.ProbeARP(v.Members[i].Interface, p.Addr(), 600*time.Millisecond)
		if err != nil {
			continue
		}
		if localVIPOwned(v, a.Cfg.NodeID, platform.Addresses()) && len(macs) > 0 || len(macs) > 1 {
			// Look twice: an address in transit may answer from two places for a moment.
			time.Sleep(3 * time.Second)
			macs, _ = platform.ProbeARP(v.Members[i].Interface, p.Addr(), 600*time.Millisecond)
			if localVIPOwned(v, a.Cfg.NodeID, platform.Addresses()) && len(macs) > 0 || len(macs) > 1 {
				sort.Strings(macs)
				dup = append(dup, v.ID)
				vipState.Lock()
				known := slices.Contains(vipState.dup, v.ID)
				vipState.Unlock()
				if known {
					continue
				}
				a.event("vip.duplicate", "vip", "critical", "Another device also answers for "+v.Address, "Seen from "+a.Cfg.NodeName+": "+strings.Join(macs, ", ")+". Clients may reach the wrong machine.", v.ID)
			}
		}
	}
	vipState.Lock()
	vipState.dup = dup
	vipState.Unlock()
}

var splitSeen = map[string]int{} // used by the leader loop only

// leaderVIPCheck compares ownership reported by all nodes.
func (a *App) leaderVIPCheck() {
	own := map[string][]string{}
	for _, id := range a.nodeIDs() {
		if p, ok := a.peerState(id); ok && p.Live != nil && time.Since(time.UnixMilli(p.At)) < staleAfter {
			for _, v := range p.Live.VIP.Owned {
				own[v] = append(own[v], a.nodeName(id))
			}
		}
	}
	for id := range splitSeen {
		if len(own[id]) < 2 {
			delete(splitSeen, id)
		}
	}
	for v, n := range own {
		if len(n) < 2 {
			delete(splitSeen, v)
			continue
		}
		// Reported once, and only when it persists: reports are a few seconds apart.
		if splitSeen[v]++; splitSeen[v] == 3 {
			a.event("vip.duplicate", "vip", "critical", a.vipName(v)+" is held by more than one node", strings.Join(n, " and ")+" both hold it. Check that the network passes VRRP between them.", v)
		}
	}
}

// Certificate rotation.
func (a *App) renewCert(ctx context.Context) {
	i, err := a.identity()
	if err != nil {
		return
	}
	c, err := pki.ParseCert(pemOf(i))
	if err != nil {
		return
	}
	left := time.Until(c.NotAfter)
	if left > pki.RenewBefore {
		return
	}
	if err = a.rotateCert(ctx); err != nil {
		a.event("cert.expiring", "cluster", map[bool]string{true: "critical", false: "warning"}[left < 14*24*time.Hour], "The cluster certificate of "+a.Cfg.NodeName+" could not be renewed", fmt.Sprintf("It expires in %d days. %v", int(left.Hours()/24), err), a.Cfg.NodeID)
	}
}

// joinedWithin tells whether a node was added to the cluster this recently.
func (a *App) joinedWithin(id string, d time.Duration) (yes bool) {
	a.read(func(s *model.State) {
		if n := s.Nodes[id]; n != nil {
			yes = time.Since(n.JoinedAt) < d
		}
	})
	return
}
