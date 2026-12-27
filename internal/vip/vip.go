// Package vip configures DNS virtual addresses through Keepalived (VRRP).
// Ownership is decided by Keepalived alone, so failover keeps working when this
// application or its consensus quorum is unavailable.
package vip

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

const Unit = brand.Slug + "-vrrp"

// Backend is implemented per platform.
type Backend interface {
	Supported() (bool, string)
	Apply(ctx context.Context, in Input) error
	SetMaintenance(on bool) error
	Yield(vipID string, on bool) error
	Owned(v model.VIP) bool
	Events() []store.VIPEvent
	Status(ctx context.Context) platform.ServiceStatus
}

type Input struct {
	Networks  map[string]model.ServiceNetwork
	Node      string
	VIPs      []model.VIP
	PeerIP    map[string]string // node → address on the VRRP segment
	CheckAddr string            // local AdGuard Home address
	Fallback  string            // name used when the managed resolver is absent
	Reach     []string          // servers used for the soft recursion check
}

// Validate normalizes a virtual address definition.
func Validate(v *model.VIP, nodes map[string]*model.Node) error {
	p, err := netip.ParsePrefix(v.Address)
	if err != nil {
		return errors.New("enter the address with its prefix length, for example 192.168.0.2/24")
	}
	if a := p.Addr(); a.IsLoopback() || a.IsMulticast() || a.IsUnspecified() || p.Masked().Addr() == a && p.Bits() < 31 && a.Is4() {
		return errors.New("that is not a usable host address")
	}
	v.Address = p.String()
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" || len(v.Name) > 60 {
		return errors.New("a name of up to 60 characters is required")
	}
	if v.VRID < 1 || v.VRID > 255 {
		return errors.New("the router ID must be between 1 and 255")
	}
	if v.AdvertMs == 0 {
		v.AdvertMs = 1000
	}
	if v.CheckSeconds == 0 {
		v.CheckSeconds = 2
	}
	if v.Rise == 0 {
		v.Rise = 3
	}
	if v.Fall == 0 {
		v.Fall = 2
	}
	if v.AdvertMs < 100 || v.AdvertMs > 10000 || v.CheckSeconds < 1 || v.CheckSeconds > 60 || v.Rise < 1 || v.Rise > 20 || v.Fall < 1 || v.Fall > 20 || v.PreemptDelay < 0 || v.PreemptDelay > 1000 {
		return errors.New("a timing value is out of range")
	}
	seen := map[string]bool{}
	for i := range v.Members {
		m := &v.Members[i]
		n := nodes[m.Node]
		if n == nil || seen[m.Node] {
			return errors.New("a member node is unknown or listed twice")
		}
		if model.PolicyID(n.PolicyID) != model.PolicyID(v.PolicyID) {
			return fmt.Errorf("%s uses a different DNS policy", n.Name)
		}
		if !n.VIPCapable {
			return fmt.Errorf("%s cannot hold virtual addresses: %s", n.Name, n.VIPReason)
		}
		if !ifaceRe.MatchString(m.Interface) {
			return fmt.Errorf("choose a network interface for %s", n.Name)
		}
		seen[m.Node] = true
	}
	if len(v.Members) == 0 {
		return errors.New("at least one node is required")
	}
	Rank(v)
	return nil
}

var ifaceRe = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,15}$`)

// Rank assigns priorities from member order: the first member is preferred.
func Rank(v *model.VIP) {
	for i := range v.Members {
		v.Members[i].Priority = max(110, 200-10*i)
	}
}

// Prefer moves a node to the front.
func Prefer(v *model.VIP, node string) error {
	i := slices.IndexFunc(v.Members, func(m model.VIPMember) bool { return m.Node == node })
	if i < 0 {
		return errors.New("that node is not a member of this virtual address")
	}
	m := v.Members[i]
	v.Members = append([]model.VIPMember{m}, slices.Delete(slices.Clone(v.Members), i, i+1)...)
	Rank(v)
	return nil
}

// Keepalived is the Linux backend.
type Keepalived struct {
	Paths  platform.Paths
	Helper string // path of agcm-dnscheck
	Binary string
}

func (k *Keepalived) conf() string { return filepath.Join(k.Paths.Config, "keepalived.conf") }
func (k *Keepalived) file(n string) string {
	return filepath.Join(k.Paths.VIP(), n)
}
func inst(id string) string { return strings.NewReplacer("-", "_").Replace(id) }

func (k *Keepalived) Supported() (bool, string) {
	switch {
	case runtime.GOOS != "linux":
		return false, "Virtual addresses need Linux. This node serves DNS on its own fixed address."
	case !platform.Privileged():
		return false, "The service does not run with administrative rights."
	case !platform.HasServices():
		return false, "systemd is not available."
	case k.Binary == "":
		return false, "Keepalived is not installed."
	case k.Helper == "":
		return false, "The health-check helper is missing; reinstall the package."
	}
	return true, ""
}

// Render builds keepalived.conf. It returns an empty string when there is nothing to run.
func (k *Keepalived) Render(in Input) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	mine := 0
	now := time.Now().UnixMilli()
	check, rise, fall := 60, 1, 1
	slices.SortFunc(in.VIPs, func(a, b model.VIP) int { return strings.Compare(a.ID, b.ID) })
	for _, v := range in.VIPs {
		if v.Enabled && !(v.NetworkID != "" && v.Unicast && len(v.Members) < 2) && slices.ContainsFunc(v.Members, func(m model.VIPMember) bool { return m.Node == in.Node && m.ActivateAfter <= now }) {
			mine++
			check = min(check, v.CheckSeconds)
			rise, fall = max(rise, v.Rise), max(fall, v.Fall)
		}
	}
	if mine == 0 {
		return ""
	}
	w("# Written by %s. Changes made here are replaced; use the Virtual IPs page.", brand.Name)
	w("global_defs {\n  router_id %s\n  vrrp_version 3\n  enable_script_security\n  script_user root\n  vrrp_garp_master_delay 1\n  vrrp_garp_master_repeat 5\n  vrrp_garp_master_refresh 60\n}", in.Node)
	fb := ""
	if in.Fallback != "" {
		fb = " --name " + in.Fallback
	}
	w("vrrp_script dns {\n  script \"%s check --addr %s%s\"\n  interval %d\n  timeout 3\n  rise %d\n  fall %d\n}", k.Helper, in.CheckAddr, fb, check, rise, fall)
	if len(in.Reach) > 0 {
		// Losing Internet access lowers the priority but never releases an address
		// that no healthier node can take.
		w("vrrp_script reach {\n  script \"%s reach --servers %s\"\n  interval 20\n  timeout 10\n  rise 2\n  fall 3\n  weight -100\n}", k.Helper, strings.Join(in.Reach, ","))
	}
	w("track_file maintenance {\n  file \"%s\"\n  weight -254\n  init_file 0\n}", k.file("maintenance"))
	for _, v := range in.VIPs {
		i := slices.IndexFunc(v.Members, func(m model.VIPMember) bool { return m.Node == in.Node })
		if v.NetworkID != "" && v.Unicast && len(v.Members) < 2 {
			continue
		}
		if !v.Enabled || i < 0 || v.Members[i].ActivateAfter > now {
			continue
		}
		m := v.Members[i]
		n := inst(v.ID)
		p, err := netip.ParsePrefix(v.Address)
		if err != nil {
			continue
		}
		if v.NetworkID != "" {
			port := "53"
			w("vrrp_script dns_%s {\n  script \"%s check --both --addr %s%s\"\n  interval %d\n  timeout 3\n  rise %d\n  fall %d\n  init_fail\n}", n, k.Helper, net.JoinHostPort(in.addresses(v)[in.Node], port), fb, v.CheckSeconds, v.Rise, v.Fall)
		}
		w("track_file yield_%s {\n  file \"%s\"\n  weight -254\n  init_file 0\n}", n, k.file("yield_"+n))
		w("vrrp_instance %s {\n  state BACKUP\n  interface %s\n  virtual_router_id %d\n  priority %d\n  advert_int %g", n, m.Interface, v.VRID, m.Priority, float64(v.AdvertMs)/1000)
		if !v.Preempt {
			w("  nopreempt")
		} else if v.PreemptDelay > 0 {
			w("  preempt_delay %d", v.PreemptDelay)
		}
		addresses := in.addresses(v)
		src := addresses[in.Node]
		var peers []string
		same := true
		for _, x := range v.Members {
			if x.Node == in.Node {
				continue
			}
			a, err := netip.ParseAddr(addresses[x.Node])
			if err != nil || a.Is4() != p.Addr().Is4() {
				same = false
				continue
			}
			peers = append(peers, a.String())
		}
		if a, err := netip.ParseAddr(src); err != nil || a.Is4() != p.Addr().Is4() {
			same = false
		}
		if v.Unicast && same && len(peers) > 0 {
			sort.Strings(peers)
			w("  unicast_src_ip %s\n  unicast_peer {\n    %s\n  }", src, strings.Join(peers, "\n    "))
		}
		w("  virtual_ipaddress {\n    %s dev %s\n  }", v.Address, m.Interface)
		if v.NetworkID != "" {
			w("  track_script {\n    dns_%s", n)
		} else {
			w("  track_script {\n    dns")
		}
		if len(in.Reach) > 0 {
			w("    reach")
		}
		w("  }\n  track_file {\n    maintenance\n    yield_%s\n  }", n)
		w("  notify \"%s notify %s\"\n}", k.Helper, k.Paths.VIP())
	}
	return b.String()
}

func (k *Keepalived) unit() string {
	return `[Unit]
Description=DNS virtual addresses for ` + brand.Name + `
Documentation=man:keepalived.conf(5)
After=network-online.target AdGuardHome.service
Wants=network-online.target

[Service]
Type=simple
RuntimeDirectory=` + Unit + `
ExecStart=` + k.Binary + ` --dont-fork --vrrp --log-console --use-file=` + k.conf() + ` --pid=/run/` + Unit + `/keepalived.pid --vrrp_pid=/run/` + Unit + `/vrrp.pid
ExecReload=/bin/kill -HUP $MAINPID
KillMode=process
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
`
}

func (k *Keepalived) Apply(ctx context.Context, in Input) error {
	if ok, why := k.Supported(); !ok {
		if len(in.VIPs) == 0 {
			return nil
		}
		return errors.New(why)
	}
	if err := os.MkdirAll(k.Paths.VIP(), 0o755); err != nil {
		return err
	}
	if err := in.validateService(); err != nil {
		return err
	}
	body := k.Render(in)
	old, _ := os.ReadFile(k.conf())
	if body == "" {
		if len(old) > 0 {
			if err := platform.RemoveUnit(ctx, Unit); err != nil {
				return err
			}
			return os.Remove(k.conf())
		}
		return nil
	}
	for _, f := range []string{"maintenance"} {
		if _, err := os.Stat(k.file(f)); err != nil {
			if err := os.WriteFile(k.file(f), []byte("0\n"), 0o644); err != nil {
				return err
			}
		}
	}
	for _, v := range in.VIPs {
		if _, err := os.Stat(k.file("yield_" + inst(v.ID))); err != nil {
			_ = os.WriteFile(k.file("yield_"+inst(v.ID)), []byte("0\n"), 0o644)
		}
	}
	active := platform.Service(ctx, Unit).Active
	if string(old) == body && active {
		return nil
	}
	cand := k.conf() + ".new"
	if err := secret.WriteFile(cand, []byte(body), 0o644); err != nil {
		return err
	}
	defer os.Remove(cand)
	if _, err := platform.Run(ctx, k.Binary, "--config-test", "--use-file="+cand); err != nil {
		return fmt.Errorf("Keepalived rejected the generated configuration: %w", err)
	}
	if err := secret.WriteFile(k.conf(), []byte(body), 0o644); err != nil {
		return err
	}
	action := "start"
	if active {
		action = "reload"
	}
	err := platform.InstallUnit(ctx, Unit, k.unit())
	if err == nil {
		err = platform.Control(ctx, Unit, action)
	}
	if err == nil {
		return nil
	}
	if len(old) == 0 {
		return errors.Join(err, os.Remove(k.conf()))
	}
	if restore := secret.WriteFile(k.conf(), old, 0o644); restore != nil {
		return errors.Join(err, restore)
	}
	if active {
		return errors.Join(err, platform.Control(ctx, Unit, "reload"))
	}
	return err
}

func flag(p string, on bool) error {
	v := "0\n"
	if on {
		v = "1\n"
	}
	if b, _ := os.ReadFile(p); string(b) == v {
		return nil
	}
	// Keepalived watches the inode, so the file is rewritten in place.
	return os.WriteFile(p, []byte(v), 0o644)
}

func (k *Keepalived) SetMaintenance(on bool) error {
	if err := os.MkdirAll(k.Paths.VIP(), 0o755); err != nil {
		return err
	}
	return flag(k.file("maintenance"), on)
}
func (k *Keepalived) Yield(id string, on bool) error { return flag(k.file("yield_"+inst(id)), on) }

// Owned checks the interface itself rather than trusting reported state.
func (k *Keepalived) Owned(v model.VIP) bool { return owned(v) }
func owned(v model.VIP) bool {
	p, err := netip.ParsePrefix(v.Address)
	if err != nil {
		return false
	}
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			if x, ok := netip.AddrFromSlice(n.IP); ok && x.Unmap() == p.Addr() {
				return true
			}
		}
	}
	return false
}

func (k *Keepalived) Status(ctx context.Context) platform.ServiceStatus {
	return platform.Service(ctx, Unit)
}

// Events collects the transitions that Keepalived recorded, including those that
// happened while this application was not running.
func (k *Keepalived) Events() []store.VIPEvent {
	src, tmp := k.file("events.jsonl"), k.file("events.reading")
	if os.Rename(src, tmp) != nil {
		if _, err := os.Stat(tmp); err != nil {
			return nil
		}
	}
	b, _ := os.ReadFile(tmp)
	os.Remove(tmp)
	var out []store.VIPEvent
	for s := bufio.NewScanner(bytes.NewReader(b)); s.Scan(); {
		var e struct {
			TS              int64
			Instance, State string
		}
		if json.Unmarshal(s.Bytes(), &e) == nil && e.Instance != "" {
			out = append(out, store.VIPEvent{TS: e.TS, VIP: e.Instance, State: strings.ToLower(e.State)})
		}
	}
	return out
}

// Fixed is used where no verified virtual-address mechanism exists.
type Fixed struct{ Reason string }

func (f Fixed) Supported() (bool, string)                         { return false, f.Reason }
func (f Fixed) Apply(context.Context, Input) error                { return nil }
func (f Fixed) SetMaintenance(bool) error                         { return nil }
func (f Fixed) Yield(string, bool) error                          { return errors.New(f.Reason) }
func (f Fixed) Owned(v model.VIP) bool                            { return owned(v) }
func (f Fixed) Events() []store.VIPEvent                          { return nil }
func (f Fixed) Status(context.Context) (s platform.ServiceStatus) { s.State = "not used"; return }

// New selects the backend for this machine.
func New(p platform.Paths) Backend {
	if runtime.GOOS != "linux" {
		return Fixed{"Windows has no VRRP service that could be verified as safe for DNS failover, so this node serves DNS on its own fixed address."}
	}
	k := &Keepalived{Paths: p, Binary: platform.Which("keepalived")}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	for _, d := range []string{"/usr/libexec/" + brand.Slug, filepath.Dir(exe)} {
		if s, err := os.Stat(filepath.Join(d, "agcm-dnscheck")); err == nil && !s.IsDir() {
			k.Helper = filepath.Join(d, "agcm-dnscheck")
			break
		}
	}
	return k
}

// IsolateInvalidServiceVIPs prevents a malformed service group from preventing
// reconciliation of valid management and other service groups.
func (in *Input) IsolateInvalidServiceVIPs() error {
	var errs []error
	for i, v := range in.VIPs {
		if v.NetworkID == "" || !v.Enabled {
			continue
		}
		only := *in
		only.VIPs = []model.VIP{v}
		if err := only.validateService(); err != nil {
			in.VIPs[i].Enabled = false
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (in Input) addresses(v model.VIP) map[string]string {
	if v.NetworkID == "" {
		return in.PeerIP
	}
	out := map[string]string{}
	for id, b := range in.Networks[v.NetworkID].Links {
		out[id] = b.Address
	}
	return out
}
func (in Input) validateService() error {
	for _, v := range in.VIPs {
		if !v.Enabled || !slices.ContainsFunc(v.Members, func(m model.VIPMember) bool { return m.Node == in.Node }) {
			continue
		}
		if v.NetworkID != "" {
			if v.Unicast && len(v.Members) < 2 {
				continue
			}
			if err := in.Networks[v.NetworkID].CheckVIP(v); err != nil {
				return err
			}
		}
		if !v.Unicast || len(v.Members) < 2 {
			continue
		}
		p, err := netip.ParsePrefix(v.Address)
		if err != nil {
			return err
		}
		ips := in.addresses(v)
		seen := map[netip.Addr]bool{}
		for _, m := range v.Members {
			a, err := netip.ParseAddr(ips[m.Node])
			if err != nil || !p.Contains(a) || a == p.Addr() || seen[a] {
				return fmt.Errorf("%s: missing, duplicate or off-network unicast address for %s", v.Name, m.Node)
			}
			seen[a] = true
		}
	}
	return nil
}
