package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
)

func isOSAction(key string) bool { return key == "os" || key == "reboot" }

func osComponents(ctx context.Context) []Component {
	distro := platform.OSRelease().Name
	pm := platform.PackageManager()
	base := runtime.GOOS == "linux" && platform.Privileged() && platform.HasServices() && platform.Which("systemd-run") != ""
	osUpdate := Component{Key: "os", Name: "Operating system packages", Installed: distro, Available: "Refresh and upgrade", Source: pm, Supported: base && (pm == "apt-get" || pm == "dnf")}
	reboot := Component{Key: "reboot", Name: "Operating system restart", Installed: distro, Available: "Restart", Source: "systemd", Supported: base && platform.Which("systemd-detect-virt") != ""}
	if reboot.Supported {
		// Only permit a full machine reboot when systemd confirms this is not a container.
		out, err := platform.Run(ctx, "systemd-detect-virt", "--container")
		reboot.Supported = err != nil && strings.TrimSpace(out) == "none"
	}
	if osUpdate.Supported {
		osUpdate.Notes = "Refresh signed distribution repositories and install package updates; no distribution release upgrade."
	} else {
		osUpdate.Notes = "Requires a privileged Linux systemd node with APT or DNF."
	}
	if reboot.Supported {
		reboot.Notes = "Restart only after the other nodes answer every virtual address."
	} else {
		reboot.Notes = "Unsupported on containers or systems without a verified native systemd environment."
	}
	return []Component{osUpdate, reboot}
}

type osJobRequest struct {
	ID string
	Component string
}

type osJobResult struct {
	State string
	BootBefore string
	BootNow string
}

var osJobID = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,80}$`)

func (a *App) osJobDir(id string) (string, error) {
	if !osJobID.MatchString(id) { return "", errors.New("invalid maintenance job ID") }
	return filepath.Join(a.Paths.Data, "os-jobs", id), nil
}

func readOSJobFile(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func (a *App) osJobStatus(id string) (osJobResult, error) {
	dir, err := a.osJobDir(id)
	if err != nil { return osJobResult{}, err }
	state := readOSJobFile(filepath.Join(dir, "state"))
	if state == "" { state = "missing" }
	return osJobResult{State: state, BootBefore: readOSJobFile(filepath.Join(dir, "boot")), BootNow: readOSJobFile("/proc/sys/kernel/random/boot_id")}, nil
}

func rebootVerified(r osJobResult) bool {
	return r.State == "rebooting" && r.BootBefore != "" && r.BootNow != "" && r.BootBefore != r.BootNow
}

// Jobs are started only for the applying step of the committed rolling plan.
// The local marker and transient systemd unit survive an AGCM restart.
func (a *App) startOSJob(ctx context.Context, peer string, req osJobRequest) (osJobResult, error) {
	var zero osJobResult
	if !isOSAction(req.Component) { return zero, errors.New("unknown OS action") }
	c := a.C()
	if c == nil || c.Leader() != peer { return zero, errors.New("only the current leader can start OS maintenance") }
	allowed := false
	a.read(func(st *model.State) {
		if st.Plan == nil || st.Plan.Status != "running" { return }
		n := st.Nodes[a.Cfg.NodeID]
		if n == nil || !n.Maintenance || n.MaintenanceWhy != "update" { return }
		for _, step := range st.Plan.Steps {
			if step.Node == a.Cfg.NodeID && step.Component == req.Component && step.Status == "running" && step.Phase == "applying" && step.Meta["job"] == req.ID {
				allowed = true
			}
		}
	})
	if !allowed { return zero, errors.New("OS maintenance is not authorized by the replicated plan yet") }
	dir, err := a.osJobDir(req.ID)
	if err != nil { return zero, err }
	for _, comp := range osComponents(ctx) {
		if comp.Key == req.Component && !comp.Supported { return zero, errors.New(comp.Notes) }
	}
	if err = os.MkdirAll(filepath.Dir(dir), 0700); err != nil { return zero, err }
	if err = os.Mkdir(dir, 0700); os.IsExist(err) {
		return a.osJobStatus(req.ID)
	} else if err != nil { return zero, err }
	boot := readOSJobFile("/proc/sys/kernel/random/boot_id")
	if boot == "" { return zero, errors.New("cannot read current boot ID") }
	if err = secret.WriteFile(filepath.Join(dir, "boot"), []byte(boot), 0600); err != nil { return zero, err }
	if err = secret.WriteFile(filepath.Join(dir, "state"), []byte("queued"), 0600); err != nil { return zero, err }
	err = platform.Detached(ctx, "agcm-os-"+req.ID, "/bin/sh", "-c", osJobScript, "agcm-os", dir, req.Component, platform.PackageManager())
	if err != nil {
		// A timed-out systemd-run may actually have started the job. Never launch it twice.
		return zero, err
	}
	return a.osJobStatus(req.ID)
}

const osJobScript = `set -eu
umask 077
dir=$1
action=$2
manager=$3
state() { printf '%s\n' "$1" > "$dir/state.tmp"; mv -f "$dir/state.tmp" "$dir/state"; sync; }
trap 'state failed' EXIT
state running
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l LC_ALL=C
case "$action:$manager" in
  os:apt-get)
    apt-get -o DPkg::Lock::Timeout=300 -o APT::Update::Error-Mode=any update
    apt-get -o DPkg::Lock::Timeout=300 -o Dpkg::Options::=--force-confold --no-remove -y upgrade --with-new-pkgs
    ;;
  os:dnf)
    dnf -y --refresh --setopt=obsoletes=False upgrade
    ;;
  reboot:*)
    state rebooting
    systemctl reboot
    trap - EXIT
    exit 0
    ;;
  *) exit 1 ;;
esac
state done
trap - EXIT
`

func (a *App) waitOSJob(ctx context.Context, s *model.UpdateStep) error {
	req := osJobRequest{ID: s.Meta["job"], Component: s.Component}
	if !osJobID.MatchString(req.ID) { return errors.New("the OS step has no valid persistent job ID") }
	limit := 45*time.Minute
	if s.Component == "reboot" { limit = 12*time.Minute }
	end := time.Now().Add(limit)
	if s.StartedAt != nil { end = s.StartedAt.Add(limit) }
	var last error
	for time.Now().Before(end) {
		if ctx.Err() != nil { return ctx.Err() }
		if a.C() == nil || !a.C().IsLeader() { return errHandedOver }
		var r osJobResult
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := a.call(cctx, s.Node, "os.job.status", req, &r)
		if err == nil && r.State == "missing" {
			err = a.call(cctx, s.Node, "os.job.start", req, &r)
		}
		cancel()
		if err == nil {
			if r.State == "failed" { return fmt.Errorf("OS maintenance failed; inspect journalctl -u agcm-os-%s on the affected node", req.ID) }
			if s.Component == "os" && r.State == "done" || s.Component == "reboot" && rebootVerified(r) { return nil }
			last = fmt.Errorf("job state: %s", r.State)
		} else { last = err }
		select {
		case <-ctx.Done(): return ctx.Err()
		case <-time.After(3*time.Second):
		}
	}
	return fmt.Errorf("OS maintenance did not complete; node stays in maintenance, inspect job %s: %v", req.ID, last)
}

// Confirm a surviving healthy owner and a real DNS answer for each enabled VIP.
func (a *App) waitUpdateDrain(ctx context.Context, target string) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		var vips []model.VIP
		var nodes []model.Node
		a.read(func(st *model.State) {
			for _, v := range st.VIPs { if v.Enabled { vips = append(vips, *v) } }
			for _, n := range st.Nodes { nodes = append(nodes, *n) }
		})
		owners := map[string]int{}
		healthy := 0
		ok := true
		for _, n := range nodes {
			var l Live
			qctx, stop := context.WithTimeout(ctx, 8*time.Second)
			err := a.call(qctx, n.ID, "status", map[string]bool{"fresh": true}, &l)
			stop()
			if err != nil { ok = false; break }
			if n.ID == target {
				if len(l.VIP.Owned) != 0 { ok = false }
				continue
			}
			if !n.Maintenance && l.AGH.DNSOK {
				healthy++
				for _, id := range l.VIP.Owned { owners[id]++ }
			}
			for _, v := range vips { if slices.Contains(l.VIP.Duplicate, v.ID) { ok = false } }
		}
		if ok && healthy > 0 {
			for _, v := range vips {
				ip, err := netip.ParsePrefix(v.Address)
				if err != nil || owners[v.ID] != 1 { ok = false; break }
				if dnsprobe.Health(ctx, net.JoinHostPort(ip.Addr().String(), "53"), "example.com") != nil { ok = false; break }
			}
			if ok { return nil }
		}
		select { case <-ctx.Done(): case <-time.After(2*time.Second): }
	}
	return errors.New("could not verify that every virtual DNS address moved to a healthy surviving node; no update was started")
}

// A manually installed current published release is propagated to older peers,
// even if the upgraded node is a follower. Never pull a newer release implicitly.
func (a *App) followManagerVersion(ctx context.Context) {
	if a.C() == nil || a.C().Leader() == "" { return }
	if p := a.currentPlan(); p != nil {
		if p.Status == "running" { return }
		if p.Status == "failed" || p.Status == "cancelled" {
			for _, s := range p.Steps { if s.Component == "manager" && s.To == brand.Version { return } }
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	older := false
	for _, id := range a.nodeIDs() {
		if id == a.Cfg.NodeID { continue }
		var l Live
		if a.call(ctx, id, "status", map[string]bool{"fresh": false}, &l) != nil { return }
		if l.Version == brand.Version { continue }
		older = true
	}
	if !older { return }
	r, err := latestManager(ctx)
	if err != nil || strings.TrimPrefix(r.Tag, "v") != brand.Version { return }
	p, err := a.planUpdates(ctx, "version propagation", []string{"manager"}, false)
	if err != nil { return }
	for _, step := range p.Steps { if step.To != brand.Version { return } }
	_, _ = a.propose(ctx, "plan.put", system, p)
}
