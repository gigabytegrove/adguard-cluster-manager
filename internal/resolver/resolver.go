// Package resolver manages the local Unbound recursive resolver.
package resolver

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/nodecfg"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
	"github.com/miekg/dns"
)

//go:embed assets/root.hints
var rootHints []byte

//go:embed assets/root.ds
var rootDS []byte

const Unit = brand.Slug + "-resolver"

type ForwardZone struct {
	Zone    string   `json:"zone"`
	Servers []string `json:"servers"`
	DNSSEC  bool     `json:"dnssec"`
}
type Record struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTL   int    `json:"ttl"`
	Value string `json:"value"`
}

// Policy is the cluster-wide resolver configuration.
type Policy struct {
	DNSSEC         bool          `json:"dnssec"`
	QNameMin       bool          `json:"qnameMinimization"`
	Aggressive     bool          `json:"aggressiveNsec"`
	Prefetch       bool          `json:"prefetch"`
	ServeExpired   bool          `json:"serveExpired"`
	CacheMB        int           `json:"cacheMb"` // 0 sizes the cache from available memory
	MinTTL         int           `json:"minTtl"`
	MaxTTL         int           `json:"maxTtl"`
	Rebind         bool          `json:"rebindProtection"`
	PrivateDomains []string      `json:"privateDomains"`
	IPv6           bool          `json:"ipv6"`
	ForwardZones   []ForwardZone `json:"forwardZones"`
	LocalRecords   []Record      `json:"localRecords"`
	// ForwardAll replaces direct recursion. It is off unless an administrator chooses it.
	ForwardAll     bool     `json:"forwardAll"`
	ForwardTLS     bool     `json:"forwardTls"`
	ForwardServers []string `json:"forwardServers"`
}

func Default() Policy {
	return Policy{DNSSEC: true, QNameMin: true, Aggressive: true, Prefetch: true, MaxTTL: 86400, Rebind: true, PrivateDomains: []string{}, IPv6: true,
		ForwardZones: []ForwardZone{}, LocalRecords: []Record{}, ForwardServers: []string{}}
}

var domainRe = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]*[a-z0-9_])?\.)+$`)

func zone(s string) (string, error) {
	s = strings.ToLower(dns.Fqdn(strings.TrimSpace(s)))
	if _, ok := dns.IsDomainName(s); !ok || !domainRe.MatchString(s) {
		return "", fmt.Errorf("%q is not a valid domain", s)
	}
	return s, nil
}

// server validates "address", "address@port" and "address@port#tls-name".
func server(s string, tls bool) (string, error) {
	s = strings.TrimSpace(s)
	rest, name, hasName := strings.Cut(s, "#")
	ip, port, hasPort := strings.Cut(rest, "@")
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "", fmt.Errorf("%q is not an IP address", ip)
	}
	out := a.String()
	if hasPort {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("%q is not a valid port", port)
		}
		out += "@" + strconv.Itoa(n)
	} else if tls {
		out += "@853"
	}
	if tls {
		if !hasName {
			return "", fmt.Errorf("%s needs a certificate name, for example %s@853#dns.example.net", ip, ip)
		}
		z, err := zone(name)
		if err != nil {
			return "", err
		}
		out += "#" + strings.TrimSuffix(z, ".")
	}
	return out, nil
}

// Normalize validates a policy. Everything written to unbound.conf passes through here.
func Normalize(raw json.RawMessage) (any, error) {
	var p Policy
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return nil, fmt.Errorf("invalid value: %w", err)
	}
	if p.CacheMB < 0 || p.CacheMB > 16384 || p.MinTTL < 0 || p.MinTTL > 3600 || p.MaxTTL < 0 || p.MaxTTL > 604800 {
		return nil, errors.New("a cache value is out of range")
	}
	if p.MaxTTL == 0 {
		p.MaxTTL = 86400
	}
	doms := []string{}
	for _, x := range p.PrivateDomains {
		z, err := zone(x)
		if err != nil {
			return nil, err
		}
		doms = append(doms, z)
	}
	sort.Strings(doms)
	p.PrivateDomains = doms
	fz := []ForwardZone{}
	for _, f := range p.ForwardZones {
		z, err := zone(f.Zone)
		if err != nil {
			return nil, err
		}
		if len(f.Servers) == 0 {
			return nil, fmt.Errorf("%s needs at least one server", z)
		}
		n := ForwardZone{Zone: z, DNSSEC: f.DNSSEC}
		for _, s := range f.Servers {
			v, err := server(s, false)
			if err != nil {
				return nil, err
			}
			n.Servers = append(n.Servers, v)
		}
		fz = append(fz, n)
	}
	sort.Slice(fz, func(i, j int) bool { return fz[i].Zone < fz[j].Zone })
	p.ForwardZones = fz
	rec := []Record{}
	for _, r := range p.LocalRecords {
		z, err := zone(strings.TrimPrefix(r.Name, "*."))
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(r.Name, "*.") {
			return nil, errors.New("wildcards are supported by DNS rewrites, not by local records")
		}
		if r.TTL <= 0 {
			r.TTL = 300
		}
		r.Name, r.Type, r.Value = z, strings.ToUpper(strings.TrimSpace(r.Type)), strings.TrimSpace(r.Value)
		rr, err := dns.NewRR(fmt.Sprintf("%s %d IN %s %s", z, r.TTL, r.Type, r.Value))
		if err != nil || rr == nil || strings.ContainsAny(r.Value, "'\r\n\x00") {
			return nil, fmt.Errorf("%s %s %q is not a valid record", z, r.Type, r.Value)
		}
		rec = append(rec, r)
	}
	sort.Slice(rec, func(i, j int) bool {
		return rec[i].Name+rec[i].Type+rec[i].Value < rec[j].Name+rec[j].Type+rec[j].Value
	})
	p.LocalRecords = rec
	fs := []string{}
	for _, s := range p.ForwardServers {
        if !p.ForwardTLS && strings.Contains(s,"#") {return nil,fmt.Errorf("%q includes a TLS certificate name; remove it or enable TLS forwarding",s)}
		v, err := server(s, p.ForwardTLS)
		if err != nil {
			return nil, err
		}
		fs = append(fs, v)
	}
	p.ForwardServers = fs
	if p.ForwardAll && len(fs) == 0 {
		return nil, errors.New("forwarding needs at least one server")
	}
	return p, nil
}

type Manager struct {
	Cfg   *nodecfg.Config
	Paths platform.Paths
	Mem   uint64 // total memory in bytes
}

func (m *Manager) dirs() (conf, state string) {
	if runtime.GOOS == "windows" || os.Getenv("AGCM_HOME") != "" {
		d := filepath.Join(m.Paths.Data, "unbound")
		return d, d
	}
	return "/etc/unbound/" + brand.Short, "/var/lib/unbound/" + brand.Short
}

func (m *Manager) ConfPath() string { c, _ := m.dirs(); return filepath.Join(c, "unbound.conf") }

func (m *Manager) control() string {
	if runtime.GOOS == "windows" {
		return "127.0.0.1"
	}
	if os.Getenv("AGCM_HOME") != "" {
		return filepath.Join(m.Paths.Run, "unbound.ctl")
	}
	return "/run/unbound.ctl"
}

// Render produces unbound.conf for this node.
func (m *Manager) Render(p Policy) string {
	conf, state := m.dirs()
	ap := netip.MustParseAddrPort(m.Cfg.Resolver.Addr)
	mb := p.CacheMB
	if mb == 0 { // small boards keep a small cache
		mb = int(min(256, max(8, m.Mem/(64<<20))))
	}
	threads := min(4, max(1, runtime.NumCPU()))
	yn := func(b bool) string { return map[bool]string{true: "yes", false: "no"}[b] }
	hints, anchor := filepath.Join(conf, "root.hints"), filepath.Join(state, "root.key")
	if m.Cfg.Resolver.RootHints != "" {
		hints = m.Cfg.Resolver.RootHints
	}
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("# Written by %s. Changes made here are replaced; use the Resolvers page.", brand.Name)
	w("server:")
	w("  interface: %s", ap.Addr())
	w("  port: %d", ap.Port())
	w("  do-daemonize: no\n  chroot: \"\"\n  pidfile: \"\"\n  directory: %q", filepath.ToSlash(state))
	if runtime.GOOS != "windows" {
		w("  use-syslog: yes")
		if os.Getenv("AGCM_HOME") != "" {
			w("  username: \"\"")
		} else {
			w("  username: \"unbound\"")
		}
	}
	w("  verbosity: 1\n  val-log-level: 1\n  extended-statistics: yes\n  statistics-interval: 0")
	w("  num-threads: %d\n  so-reuseport: %s", threads, yn(runtime.GOOS == "linux"))
	w("  msg-cache-size: %dm\n  rrset-cache-size: %dm\n  key-cache-size: %dm\n  neg-cache-size: %dm", mb, mb*2, max(1, mb/2), max(1, mb/4))
	w("  outgoing-range: %d\n  num-queries-per-thread: %d", map[bool]int{true: 40, false: 200}[runtime.GOOS == "windows"], map[bool]int{true: 24, false: 200}[runtime.GOOS == "windows"])
	w("  access-control: 0.0.0.0/0 refuse\n  access-control: ::/0 refuse\n  access-control: 127.0.0.0/8 allow\n  access-control: ::1/128 allow")
	w("  do-ip4: yes\n  do-ip6: %s\n  do-udp: yes\n  do-tcp: yes\n  prefer-ip6: no", yn(p.IPv6))
	w("  edns-buffer-size: 1232\n  hide-identity: yes\n  hide-version: yes\n  deny-any: yes")
	w("  harden-glue: yes\n  harden-dnssec-stripped: %s\n  harden-below-nxdomain: yes\n  harden-referral-path: no\n  harden-algo-downgrade: no\n  use-caps-for-id: no\n  harden-large-queries: yes\n  unwanted-reply-threshold: 10000000", yn(p.DNSSEC))
	w("  qname-minimisation: %s\n  aggressive-nsec: %s\n  prefetch: %s\n  prefetch-key: %s", yn(p.QNameMin), yn(p.Aggressive && p.DNSSEC), yn(p.Prefetch), yn(p.Prefetch))
	w("  serve-expired: %s", yn(p.ServeExpired))
	if p.ServeExpired {
		w("  serve-expired-ttl: 86400\n  serve-expired-client-timeout: 1800")
	}
	w("  cache-min-ttl: %d\n  cache-max-ttl: %d", p.MinTTL, p.MaxTTL)
	w("  root-hints: %q", filepath.ToSlash(hints))
	if p.DNSSEC {
		w("  module-config: \"validator iterator\"\n  val-clean-additional: yes\n  val-permissive-mode: no")
		if m.Cfg.Resolver.TrustAnchor != "" {
			w("  trust-anchor-file: %q", filepath.ToSlash(m.Cfg.Resolver.TrustAnchor))
		} else {
			w("  auto-trust-anchor-file: %q", filepath.ToSlash(anchor))
		}
	} else {
		w("  module-config: \"iterator\"")
	}
	if p.Rebind {
		for _, n := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10", "fd00::/8", "fe80::/10"} {
			w("  private-address: %s", n)
		}
	}
	for _, d := range p.PrivateDomains {
		w("  private-domain: %q", d)
	}
	for _, f := range p.ForwardZones {
		w("  private-domain: %q\n  local-zone: %q transparent", f.Zone, f.Zone)
		if !f.DNSSEC {
			w("  domain-insecure: %q", f.Zone)
		}
	}
	w("  local-zone: \"%s.\" redirect\n  local-data: \"%s. 1 IN A %s\"", brand.HealthZone, brand.HealthZone, brand.HealthAnswer)
	for _, r := range p.LocalRecords {
		w("  local-data: '%s %d IN %s %s'", r.Name, r.TTL, r.Type, r.Value)
	}
	if p.ForwardAll && p.ForwardTLS && runtime.GOOS != "windows" {
		w("  tls-system-cert: yes")
	} else if p.ForwardAll && p.ForwardTLS {
		w("  tls-win-cert: yes")
	}
	w("remote-control:\n  control-enable: yes\n  control-interface: %q\n  control-use-cert: no", filepath.ToSlash(m.control()))
	if runtime.GOOS == "windows" {
		w("  control-port: 8954")
	}
	for _, f := range p.ForwardZones {
		w("forward-zone:\n  name: %q", f.Zone)
		for _, s := range f.Servers {
			w("  forward-addr: %s", s)
		}
	}
	if p.ForwardAll {
		w("forward-zone:\n  name: \".\"\n  forward-tls-upstream: %s", yn(p.ForwardTLS))
		for _, s := range p.ForwardServers {
			w("  forward-addr: %s", s)
		}
	}
	return b.String()
}

func (m *Manager) tool(n string) string {
	if d := filepath.Dir(m.Cfg.Resolver.Binary); m.Cfg.Resolver.Binary != "" {
		p := filepath.Join(d, n)
		if runtime.GOOS == "windows" {
			p += ".exe"
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return platform.Which(n)
}

// UnitBody is the systemd service that keeps Unbound independent of this application.
func (m *Manager) UnitBody() string {
	return `[Unit]
Description=Local recursive DNS resolver for ` + brand.Name + `
Documentation=man:unbound(8)
After=network.target
Before=nss-lookup.target AdGuardHome.service

[Service]
Type=simple
ExecStart=` + m.Cfg.Resolver.Binary + ` -d -p -c ` + m.ConfPath() + `
ExecReload=/bin/kill -HUP $MAINPID
Restart=always
RestartSec=2
LimitNOFILE=16384
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
`
}

func (m *Manager) ServiceName() string {
	if runtime.GOOS == "windows" {
		return "unbound"
	}
	return Unit
}

func (m *Manager) current() []byte { b, _ := os.ReadFile(m.ConfPath()); return b }

// InSync reports whether the running configuration matches the policy.
func (m *Manager) InSync(p Policy) bool { return string(m.current()) == m.Render(p) }

// Apply validates, installs and verifies a policy, restoring the previous one on failure.
func (m *Manager) Apply(ctx context.Context, p Policy, rec func(store.SyncOp)) error {
	if !m.Cfg.Resolver.Managed {
		return nil
	}
	step := func(method, path, req string, fn func() (string, error)) error {
		t0 := time.Now()
		out, err := fn()
		op := store.SyncOp{Section: "resolver", Method: method, Path: path, Request: req, Response: out, Micros: time.Since(t0).Microseconds(), At: t0.UnixMilli(), Status: 200}
		if err != nil {
			op.Error, op.Status = err.Error(), 500
		}
		if rec != nil {
			rec(op)
		}
		return err
	}
	conf, state := m.dirs()
	for _, d := range []string{conf, state} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if runtime.GOOS != "windows" && os.Getenv("AGCM_HOME") == "" {
		if _, err := platform.Run(ctx, "chown", "unbound", state); err != nil {
			return err
		}
	}
	if err := secret.WriteFile(filepath.Join(conf, "root.hints"), rootHints, 0o644); err != nil {
		return err
	}
	key := filepath.Join(state, "root.key")
	if s, err := os.Stat(key); err != nil || s.Size() == 0 { // Unbound maintains this file afterwards (RFC 5011)
		if err := secret.WriteFile(key, rootDS, 0o644); err != nil {
			return err
		}
		if runtime.GOOS != "windows" && os.Getenv("AGCM_HOME") == "" {
			_, _ = platform.Run(ctx, "chown", "unbound", key)
		}
	}
	old, body, path := m.current(), m.Render(p), m.ConfPath()
	cand := path + ".new"
	if err := os.WriteFile(cand, []byte(body), 0o644); err != nil {
		return err
	}
	defer os.Remove(cand)
	if err := step("CHECK", "unbound-checkconf", body, func() (string, error) { return platform.Run(ctx, m.tool("unbound-checkconf"), cand) }); err != nil {
		return err
	}
	if err := step("WRITE", filepath.Base(path), "", func() (string, error) { return "", secret.WriteFile(path, []byte(body), 0o644) }); err != nil {
		return err
	}
	err := step("RESTART", m.ServiceName(), "", func() (string, error) { return "", m.start(ctx) })
	if err == nil {
		err = step("VERIFY", m.Cfg.Resolver.Addr, "", func() (string, error) { return "answered", m.WaitHealthy(ctx, 15*time.Second) })
	}
	if err != nil && len(old) > 0 && string(old) != body {
		_ = step("ROLLBACK", filepath.Base(path), "", func() (string, error) {
			if e := secret.WriteFile(path, old, 0o644); e != nil {
				return "", e
			}
			return "", errors.Join(m.start(ctx), m.WaitHealthy(ctx, 15*time.Second))
		})
	}
	return err
}

func (m *Manager) start(ctx context.Context) error {
	if runtime.GOOS != "windows" {
		if err := platform.InstallUnit(ctx, Unit, m.UnitBody()); err != nil {
			return err
		}
	}
	return platform.Control(ctx, m.ServiceName(), "restart")
}

func (m *Manager) WaitHealthy(ctx context.Context, d time.Duration) error {
	var err error
	for end := time.Now().Add(d); time.Now().Before(end); {
		if err = m.Healthy(ctx); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("the resolver did not answer: %w", err)
}

type Stats struct {
	Version    string  `json:"version"`
	Queries    float64 `json:"queries"`
	CacheHits  float64 `json:"cacheHits"`
	Bogus      float64 `json:"bogus"`
	Secure     float64 `json:"secure"`
	ServFail   float64 `json:"servfail"`
	RecursionS float64 `json:"recursionSeconds"`
	Uptime     float64 `json:"uptime"`
}

func (m *Manager) ctl(ctx context.Context, a ...string) (string, error) {
	t := m.tool("unbound-control")
	if t == "" {
		return "", errors.New("unbound-control is not installed")
	}
	return platform.Run(ctx, t, append([]string{"-c", m.ConfPath()}, a...)...)
}

func (m *Manager) Stats(ctx context.Context) (s Stats, err error) {
	o, err := m.ctl(ctx, "stats_noreset")
	if err != nil {
		return
	}
	f := map[string]*float64{"total.num.queries": &s.Queries, "total.num.cachehits": &s.CacheHits, "num.answer.bogus": &s.Bogus, "num.answer.secure": &s.Secure,
		"num.answer.rcode.SERVFAIL": &s.ServFail, "total.recursion.time.avg": &s.RecursionS, "time.up": &s.Uptime}
	for _, l := range strings.Split(o, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		if p := f[k]; p != nil {
			*p, _ = strconv.ParseFloat(v, 64)
		}
	}
	s.Version = m.Version(ctx)
	return
}

func (m *Manager) Version(ctx context.Context) string {
	b := m.Cfg.Resolver.Binary
	if b == "" {
		return ""
	}
	o, _ := platform.Run(ctx, b, "-V")
	if f := strings.Fields(o); len(f) > 1 {
		return f[1]
	}
	return ""
}

// Flush clears one name, or the whole cache when name is empty.
func (m *Manager) Flush(ctx context.Context, name string) error {
	z := "."
	if name != "" {
		var err error
		if z, err = zone(name); err != nil {
			return err
		}
	}
	_, err := m.ctl(ctx, "flush_zone", z)
	return err
}

