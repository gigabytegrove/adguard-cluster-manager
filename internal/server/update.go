package server

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

type Component struct {
	Key       string `json:"key"` // manager, adguard, unbound, keepalived
	Name      string `json:"name"`
	Installed string `json:"installed"`
	Available string `json:"available"`
	Update    bool   `json:"update"`
	Major     bool   `json:"major"` // needs an explicit decision
	Supported bool   `json:"supported"`
	Notes     string `json:"notes,omitempty"`
	URL       string `json:"url,omitempty"`
	Source    string `json:"source"`
}

type updateInfo struct {
	mu   sync.Mutex
	At   int64       `json:"at"`
	List []Component `json:"components"`
	Err  string      `json:"error,omitempty"`
}

func major(v string) string { return strings.SplitN(strings.TrimPrefix(v, "v"), ".", 2)[0] }

type ghRelease struct {
	Tag    string `json:"tag_name"`
	URL    string `json:"html_url"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func releaseFeed() string {
	if u := os.Getenv("AGCM_RELEASE_FEED"); u != "" { // private mirror with the GitHub release format
		return u
	}
	return "https://api.github.com/repos/" + brand.UpdateRepo + "/releases/latest"
}

func latestManager(ctx context.Context) (r ghRelease, err error) {
	b, err := platform.Fetch(ctx, releaseFeed(), 4<<20)
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	return
}

// checkUpdates compares installed components with their official sources.
func (a *App) checkUpdates(ctx context.Context, notify bool) []Component {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var out []Component
	m := Component{Key: "manager", Name: brand.Name, Installed: brand.Version, Supported: true, Source: "github.com/" + brand.UpdateRepo}
	if r, err := latestManager(ctx); err != nil {
		m.Notes = "No published release could be read: " + err.Error()
	} else {
		m.Available, m.URL = strings.TrimPrefix(r.Tag, "v"), r.URL
		m.Update = !agh.AtLeast(brand.Version, m.Available)
		m.Major = m.Update && major(m.Available) != major(brand.Version)
	}
	out = append(out, m)
	if a.Cfg.AGH.URL != "" {
		g := Component{Key: "adguard", Name: "AdGuard Home", Source: "static.adguard.com", Supported: a.Cfg.AGH.Binary != "" && a.Cfg.AGH.Service != "" && !strings.HasPrefix(a.Cfg.AGH.Service, "snap.")}
		g.Installed = a.client().Version(ctx)
		if !g.Supported {
			g.Notes = "This copy is managed by its container or package. Update it there."
		}
		if r, err := agh.Latest(ctx); err != nil {
			g.Notes = "The release channel could not be read: " + err.Error()
		} else {
			g.Available, g.URL = strings.TrimPrefix(r.Version, "v"), r.URL
			g.Update = g.Installed != "" && !agh.AtLeast(g.Installed, g.Available)
			g.Major = g.Update && major(g.Available) != major(g.Installed)
		}
		out = append(out, g)
	}
	if a.Cfg.Resolver.Managed {
		u := Component{Key: "unbound", Name: "Unbound", Supported: true, Installed: a.res.Version(ctx)}
		if runtime.GOOS == "windows" {
			u.Source = "nlnetlabs.nl"
			if v, err := latestUnbound(ctx); err != nil {
				u.Notes = err.Error()
			} else {
				u.Available, u.Update = v, !agh.AtLeast(u.Installed, v)
			}
		} else {
			u.Source = platform.OSRelease().Name + " packages"
			have, avail := platform.PackageVersions(ctx, "unbound")
			if have != "" {
				u.Installed, u.Available, u.Update = have, avail, avail != "" && avail != have
			} else {
				u.Supported, u.Notes = false, "Not installed from a distribution package"
			}
		}
		out = append(out, u)
	}
	if ok, _ := a.vip.Supported(); ok {
		have, avail := platform.PackageVersions(ctx, "keepalived")
		out = append(out, Component{Key: "keepalived", Name: "Keepalived", Supported: have != "", Installed: have, Available: avail, Update: avail != "" && avail != have, Source: platform.OSRelease().Name + " packages"})
	}
	out = append(out, osComponents(ctx)...)
	a.updates.mu.Lock()
	a.updates.At, a.updates.List = time.Now().UnixMilli(), out
	a.updates.mu.Unlock()
	if notify && a.C() != nil && a.C().IsLeader() {
		for _, c := range out {
			var last string
			a.DB.Get("update.told."+c.Key, &last)
			if c.Update && c.Key != "os" && c.Key != "reboot" && c.Available != last {
				_ = a.DB.Set("update.told."+c.Key, c.Available)
				a.event("update.available", "update", "info", c.Name+" "+c.Available+" is available", "Installed: "+c.Installed+".", c.Key)
			}
		}
	}
	return out
}

func verifySHA256(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), strings.TrimSpace(want)) {
		return errors.New("the download does not match its published checksum; nothing was changed")
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return secret.WriteFile(dst, b, mode)
}

// applyUpdate updates one component on this node, verifies DNS and rolls back on failure.
func (a *App) applyUpdate(ctx context.Context, key, version string) error {
	if os.Getenv("AGCM_CONTAINER") == "1" {
		return errors.New("image-managed node: replace the container with its original state volume")
	}
	verify := func() error {
		var err error
		for i := 0; i < 40; i++ {
			if err = dnsprobe.Health(ctx, a.Cfg.AGH.DNSAddr, a.healthFallback()); err == nil {
				return nil
			}
			time.Sleep(time.Second)
		}
		return fmt.Errorf("DNS did not recover after the update: %w", err)
	}
	switch key {
	case "adguard":
		return a.updateAGH(ctx, version, verify)
	case "unbound":
		if runtime.GOOS == "windows" {
			if err := platform.Control(ctx, "unbound", "stop"); err != nil {
				return err
			}
			bin, err := installUnboundWindows(ctx, a.Paths, func(string) {})
			if err == nil {
				a.Cfg.Resolver.Binary = bin
			}
			if e := platform.Control(ctx, "unbound", "start"); err == nil {
				err = e
			}
			if err == nil {
				err = verify()
			}
			if err != nil {
				dst := filepath.Dir(a.Cfg.Resolver.Binary)
				if _, e := os.Stat(dst + ".old"); e == nil {
					_ = platform.Control(ctx, "unbound", "stop")
					_ = os.RemoveAll(dst)
					_ = os.Rename(dst+".old", dst)
					_ = platform.Control(ctx, "unbound", "start")
				}
			}
			return err
		}
		return a.updatePackage(ctx, "unbound", "unbound.service", a.res.ServiceName(), verify)
	case "keepalived":
		return a.updatePackage(ctx, "keepalived", "keepalived.service", vip.Unit, verify)
	case "manager":
		return a.updateSelf(ctx, version)
	}
	return errors.New("unknown component")
}

func (a *App) updatePackage(ctx context.Context, pkg, distroUnit, unit string, verify func() error) error {
	have, _ := platform.PackageVersions(ctx, pkg)
	was := platform.Service(ctx, distroUnit).Active
	if _, err := platform.InstallPackages(ctx, true, pkg); err != nil {
		return err
	}
	if !was {
		_ = platform.Control(ctx, distroUnit, "stop")
		_ = platform.Control(ctx, distroUnit, "disable")
	}
	restart := func() error {
		if !platform.Service(ctx, unit).Present {
			return nil
		}
		return platform.Control(ctx, unit, "restart")
	}
	err := restart()
	if err == nil {
		err = verify()
	}
	if err != nil && have != "" {
		var rerr error
		if platform.PackageManager() == "apt-get" {
			_, rerr = platform.RunEnv(ctx, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", "install", "-y", "--allow-downgrades", pkg+"="+have)
		} else {
			_, rerr = platform.Run(ctx, "dnf", "-y", "downgrade", pkg+"-"+have)
		}
		return errors.Join(err, rerr, restart())
	}
	return err
}

func (a *App) updateAGH(ctx context.Context, version string, verify func() error) error {
	g := a.Cfg.AGH
	if g.Binary == "" || g.Service == "" {
		return errors.New("this AdGuard Home cannot be updated from here")
	}
	tmp, err := os.MkdirTemp(a.Paths.Data, "download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	r, err := agh.Latest(ctx)
	if err != nil {
		return err
	}
	if version != "" && strings.TrimPrefix(r.Version, "v") != version {
		return fmt.Errorf("the official channel now offers %s instead of %s; check for updates again", r.Version, version)
	}
	src, err := agh.DownloadRelease(ctx, tmp, func(string) {})
	if err != nil {
		return err
	}
	if _, err = a.backupAGH(ctx); err != nil {
		return err
	}
	cfg, err := os.ReadFile(g.ConfigPath)
	if err != nil {
		return err
	}
	prev := g.Binary + ".previous"
	if err = copyFile(g.Binary, prev, 0o755); err != nil {
		return err
	}
	if err = platform.Control(ctx, g.Service, "stop"); err != nil {
		return err
	}
	err = copyFile(filepath.Join(src, filepath.Base(g.Binary)), g.Binary, 0o755)
	if e := platform.Control(ctx, g.Service, "start"); err == nil {
		err = e
	}
	if err == nil {
		err = agh.WaitReady(ctx, a.client(), 60*time.Second)
	}
	if err == nil {
		err = verify()
	}
	if err != nil { // the new release may have migrated its file, so both are put back
		_ = platform.Control(ctx, g.Service, "stop")
		e := errors.Join(copyFile(prev, g.Binary, 0o755), secret.WriteFile(g.ConfigPath, cfg, 0o600), platform.Control(ctx, g.Service, "start"))
		return fmt.Errorf("the update was undone: %w", errors.Join(err, e))
	}
	a.rec.kick()
	return nil
}

// installKind reports how this program was installed.
func installKind(ctx context.Context, exe string) string {
	switch {
	case runtime.GOOS == "windows":
		return "windows"
	case platform.Which("dpkg-query") != "":
		if _, err := platform.Run(ctx, "dpkg-query", "-S", exe); err == nil {
			return "deb"
		}
	}
	if platform.Which("rpm") != "" {
		if _, err := platform.Run(ctx, "rpm", "-qf", exe); err == nil {
			return "rpm"
		}
	}
	return "tar"
}

func assetName(kind, v string) string {
	ext := map[string]string{"deb": ".deb", "rpm": ".rpm", "windows": ".zip", "tar": ".tar.gz"}[kind]
	return fmt.Sprintf("%s_%s_%s_%s%s", brand.Slug, v, runtime.GOOS, platform.Arch(), ext)
}

func (a *App) updateSelf(ctx context.Context, version string) error {
	var enabled bool
	a.read(func(s *model.State) { enabled = s.PolicyMode })
	if enabled && version != "" && !model.SupportsPolicies(version) {
		return fmt.Errorf("cannot downgrade a policy-enabled cluster to %s", version)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	r, err := latestManager(ctx)
	if err != nil {
		return err
	}
	v := strings.TrimPrefix(r.Tag, "v")
	if enabled && !model.SupportsPolicies(v) {
		return fmt.Errorf("cannot downgrade a policy-enabled cluster to %s", v)
	}
	if version != "" && v != version {
		return fmt.Errorf("the release channel now offers %s instead of %s", v, version)
	}
	kind := installKind(ctx, exe)
	want := assetName(kind, v)
	urls := map[string]string{}
	for _, x := range r.Assets {
		urls[x.Name] = x.URL
	}
	if urls[want] == "" || urls["SHA256SUMS"] == "" {
		return fmt.Errorf("release %s has no verified package for this system (%s)", v, want)
	}
	sums, err := platform.Fetch(ctx, urls["SHA256SUMS"], 1<<20)
	if err != nil {
		return err
	}
	if brand.UpdateKey != "" {
		sig, err := platform.Fetch(ctx, urls["SHA256SUMS.sig"], 4096)
		if err != nil {
			return errors.New("the release is not signed; it was not installed")
		}
		if err = VerifySignature(brand.UpdateKey, sums, sig); err != nil {
			return err
		}
	}
	sum := ""
	for _, l := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(l); len(f) == 2 && strings.TrimPrefix(f[1], "*") == want {
			sum = f[0]
		}
	}
	if sum == "" {
		return errors.New("the release checksums do not cover this package")
	}
	dir := filepath.Join(a.Paths.Data, "update")
	_ = os.RemoveAll(dir)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	pkg := filepath.Join(dir, want)
	if err = platform.Download(ctx, urls[want], pkg, 300<<20); err != nil {
		return err
	}
	if err = verifySHA256(pkg, sum); err != nil {
		return err
	}
	// A copy of the running program performs the swap, watches the result and rolls back.
	helper := filepath.Join(dir, "updater")
	if runtime.GOOS == "windows" {
		helper += ".exe"
	}
	if err = copyFile(exe, helper, 0o755); err != nil {
		return err
	}
	return platform.Detached(ctx, brand.Short+"-update-"+secret.Token(4), helper, "self-update", "--package", pkg, "--kind", kind, "--exe", exe, "--expect", v, "--url", "https://127.0.0.1:"+fmt.Sprint(portOf(a.Cfg.MgmtListen, brand.DefaultMgmtPort)))
}

// VerifySignature checks a base64 Ed25519 signature over the checksum file.
func VerifySignature(key string, data, sig []byte) error {
	k, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(k) != ed25519.PublicKeySize {
		return errors.New("the built-in update key is invalid")
	}
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || !ed25519.Verify(k, data, s) {
		return errors.New("the release signature is not valid; nothing was changed")
	}
	return nil
}

// Rolling updates.

// planUpdates builds a plan that touches one node at a time, the leader last.
func (a *App) planUpdates(ctx context.Context, by string, keys []string, allowMajor bool) (*model.UpdatePlan, error) {
	if slices.Contains(keys, "os") || slices.Contains(keys, "reboot") {
		blocked := false
		a.read(func(st *model.State) {
			for _, n := range st.Nodes {
				if n.Maintenance {
					blocked = true
				}
			}
		})
		if blocked {
			return nil, errors.New("a node is already in maintenance; finish or repair it before starting OS maintenance")
		}
	}
	p := &model.UpdatePlan{ID: secret.ID("plan"), CreatedAt: time.Now().UTC(), CreatedBy: by, Status: "running", Steps: []model.UpdateStep{}}
	rs := a.clusterUpdateInventory(ctx, true)
	if err := validateUpdateInventory(rs, a.nodeIDs(), keys, allowMajor); err != nil {
		return nil, err
	}
	leader := ""
	if c := a.C(); c != nil {
		leader = c.Leader()
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Node != leader && rs[j].Node == leader })
	for _, r := range rs {
		if !r.OK {
			return nil, fmt.Errorf("%s is not reachable, so an update would reduce DNS capacity further: %s", r.Name, r.Error)
		}
		// Components are updated in dependency order; reboot goes last.
		for _, k := range []string{"unbound", "adguard", "keepalived", "manager", "os", "reboot"} {
			i := slices.IndexFunc(r.Data, func(c Component) bool { return c.Key == k })
			if slices.Contains(keys, k) && isOSAction(k) && (i < 0 || !r.Data[i].Supported) {
				return nil, fmt.Errorf("%s does not support %s; no maintenance was started", r.Name, k)
			}
			if i < 0 || !slices.Contains(keys, k) {
				continue
			}
			if c := r.Data[i]; (c.Update || isOSAction(k)) && c.Supported && (!c.Major || allowMajor) {
				p.Steps = append(p.Steps, model.UpdateStep{Node: r.Node, Component: k, From: c.Installed, To: c.Available, Status: "waiting", Log: []string{}})
			}
		}
	}
	if (slices.Contains(keys, "os") || slices.Contains(keys, "reboot")) && len(rs) < 2 {
		return nil, errors.New("OS maintenance needs at least two DNS nodes so service can continue")
	}
	if len(p.Steps) == 0 {
		return nil, errors.New("everything selected is already up to date")
	}
	return p, nil
}

func (a *App) scheduleUpdates(ctx context.Context) {
	s := a.settings()
	now := time.Now()
	if (!s.UpdateSchedule && !s.OSUpdateSchedule && !s.OSRebootSchedule) || int(now.Weekday()) != s.UpdateWeekday || now.Hour() != s.UpdateHour {
		return
	}
	day := now.Format("2006-01-02")
	busy := false
	a.read(func(st *model.State) {
		busy = st.Plan != nil && (st.Plan.Status == "running" || st.Plan.CreatedAt.Local().Format("2006-01-02") == day)
	})
	if busy {
		return
	}
	var keys []string
	if s.UpdateSchedule {
		keys = append(keys, "unbound", "adguard", "keepalived", "manager")
	}
	if s.OSUpdateSchedule {
		keys = append(keys, "os")
	}
	if s.OSRebootSchedule {
		keys = append(keys, "reboot")
	}
	if p, err := a.planUpdates(ctx, "schedule", keys, false); err == nil {
		_, _ = a.propose(ctx, "plan.put", system, p)
	}
}

func (a *App) currentPlan() (p *model.UpdatePlan) {
	a.read(func(s *model.State) {
		if s.Plan != nil {
			b, _ := json.Marshal(s.Plan)
			p = &model.UpdatePlan{}
			_ = json.Unmarshal(b, p)
		}
	})
	return
}

// resumePlan runs on the leader. The plan is replicated, so a new leader continues it.
func (a *App) resumePlan() {
	p := a.currentPlan()
	if p == nil || p.Status != "running" || !a.planBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.planBusy.Store(false)
		ctx := a.ctx
		save := func() error { _, err := a.propose(ctx, "plan.put", system, p); return err }
		for i := range p.Steps {
			s := &p.Steps[i]
			if s.Status == "done" || s.Status == "skipped" {
				continue
			}
			if c := a.C(); c == nil || !c.IsLeader() {
				return
			}
			if current := a.currentPlan(); current == nil || current.ID != p.ID || current.Status != "running" {
				return
			}
			err := a.runStep(ctx, s, save)
			if errors.Is(err, errHandedOver) || ctx.Err() != nil || a.C() == nil || !a.C().IsLeader() {
				return
			}
			now := time.Now().UTC()
			s.EndedAt = &now
			if err != nil {
				s.Status, s.Phase = "failed", "stopped"
				s.Log = append(s.Log, err.Error())
				p.Status, p.Error = "failed", a.nodeName(s.Node)+": "+err.Error()
				a.event("update.failed", "update", "error", "The rolling update stopped", p.Error+" The remaining nodes were not changed.", p.ID)
				_ = save()
				return
			}
			s.Status, s.Phase = "done", "finished"
			if save() != nil {
				return
			}
		}
		if err := a.verifyCompletedManagerSteps(p); err != nil {
			if errors.Is(err, errHandedOver) || ctx.Err() != nil ||
				a.C() == nil || !a.C().IsLeader() {
				return
			}
			p.Status, p.Error = "failed", err.Error()
			if save() == nil {
				a.event("update.failed", "update", "error",
					"Final update verification failed", p.Error, p.ID)
			}
			return
		}
		p.Status = "done"
		if save() == nil {
			a.event("update.done", "update", "info", "The rolling update finished", fmt.Sprintf("%d changes were installed and verified.", len(p.Steps)), p.ID)
		}
	}()
}

var errHandedOver = errors.New("another node continues this update")

func (a *App) runStep(ctx context.Context, s *model.UpdateStep, save func() error) error {
	say := func(phase, l string) error {
		s.Phase = phase
		s.Log = append(s.Log, time.Now().Format("15:04:05")+" "+l)
		return save()
	}
	c := a.C()
	resumed := s.Phase == "applying"
	if !resumed {
		now := time.Now().UTC()
		s.Status, s.StartedAt = "running", &now
		if err := say("checking", "Checking that the remaining nodes can carry DNS"); err != nil {
			return err
		}
		others, voters, healthyVoters, total := 0, 0, 0, 0
		target := model.Node{}
		var nodes []model.Node
		a.read(func(st *model.State) {
			for _, n := range st.Nodes {
				nodes = append(nodes, *n)
			}
		})
		for _, n := range nodes {
			total++
			ps, ok := a.peerState(n.ID)
			if n.ID == s.Node {
				target = n
			} else if ok && ps.Live.AGH.DNSOK && !n.Maintenance {
				others++
			}
			if n.Role == model.RoleVoter {
				voters++
				if ok && n.ID != s.Node {
					healthyVoters++
				}
			}
		}
		if target.ID == "" {
			return errors.New("the node is no longer a member")
		}
		if (total > 1 || isOSAction(s.Component)) && others == 0 {
			return errors.New("no other node is answering DNS")
		}
		if target.Role == model.RoleVoter && (s.Component == "manager" || isOSAction(s.Component)) && voters > 2 && healthyVoters < voters/2+1 {
			return errors.New("the cluster would lose its voting majority")
		}
		if target.Maintenance && target.MaintenanceWhy != "update" {
			return errors.New("the node is already in manual maintenance")
		}
		if err := say("backup", "Backing up the node"); err != nil {
			return err
		}
		if err := a.call(ctx, s.Node, "backup.create", map[string]string{"kind": "update"}, nil); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		if total > 1 && !target.Maintenance {
			on, why := true, "update"
			if _, err := a.propose(ctx, "node.patch", system, consensus.NodePatch{ID: s.Node, Maintenance: &on, MaintenanceWhy: &why}); err != nil {
				return err
			}
			if err := say("draining", "Moving virtual addresses to other nodes"); err != nil {
				return err
			}
		}
		if total > 1 {
			if err := a.waitUpdateDrain(ctx, s.Node); err != nil {
				a.endMaintenance(ctx, s.Node)
				return err
			}
		}
		if s.Node == c.NodeID && (s.Component == "manager" || isOSAction(s.Component)) && voters > 1 {
			for _, n := range nodes {
				if n.ID != c.NodeID && n.Role == model.RoleVoter && a.peerHealthy(n.ID) {
					if err := say("handover", "Handing leadership to "+n.Name); err != nil {
						return err
					}
					s.Phase = "" // the new leader starts this step from the beginning
					if err := save(); err != nil {
						return err
					}
					if c.Transfer(n.ID) == nil {
						return errHandedOver
					}
				}
			}
		}
		if isOSAction(s.Component) {
			if s.Meta == nil {
				s.Meta = map[string]string{}
			}
			if s.Meta["job"] == "" {
				s.Meta["job"] = secret.ID("osjob")
			}
		}
		if err := say("applying", "Installing "+s.Component+" "+s.To); err != nil {
			return err
		}
		if !isOSAction(s.Component) {
			uctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
			err := a.call(uctx, s.Node, "update.apply", map[string]string{"component": s.Component, "version": s.To}, nil)
			cancel()
			if err != nil {
				a.endMaintenance(ctx, s.Node)
				return err
			}
		}
	}
	if isOSAction(s.Component) {
		if err := a.waitOSJob(ctx, s); err != nil {
			return err
		}
	}
	verify := func() error {
		var last error
		stable := time.Time{}
		for end := time.Now().Add(6 * time.Minute); time.Now().Before(end); time.Sleep(2 * time.Second) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if a.C() == nil || !a.C().IsLeader() {
				return errHandedOver
			}
			var l Live
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err := a.call(cctx, s.Node, "status", map[string]bool{"fresh": true}, &l)
			cancel()
			switch {
			case err != nil:
				last = err
			case s.Component == "manager" && l.Version != s.To:
				last = fmt.Errorf("the node still runs version %s", l.Version)
			case !l.AGH.DNSOK:
				last = errors.New("DNS does not answer: " + l.AGH.DNSError)
			case l.Resolver.Managed && !l.Resolver.OK:
				last = errors.New("the resolver does not answer")
			case l.Sync.Status != "synced" && l.Sync.Status != "held" && l.Sync.Status != "partial":
				last = errors.New("the node has not synchronized yet")
			default:
				if !isOSAction(s.Component) {
					return nil
				}
				if stable.IsZero() {
					stable = time.Now()
				}
				if time.Since(stable) >= 30*time.Second {
					return nil
				}
				continue
			}
			stable = time.Time{}
		}
		if last == nil {
			last = errors.New("DNS did not remain healthy long enough")
		}
		return last
	}
	if err := verify(); err != nil {
		if errors.Is(err, errHandedOver) {
			return err
		}
		return fmt.Errorf("verification failed, so the node stays in maintenance mode: %w", err)
	}
	a.endMaintenance(ctx, s.Node)
	s.Log = append(s.Log, time.Now().Format("15:04:05")+" Verified DNS and synchronization")
	return nil
}

func (a *App) endMaintenance(ctx context.Context, id string) {
	ours := false
	a.read(func(s *model.State) {
		n := s.Nodes[id]
		ours = n != nil && n.Maintenance && n.MaintenanceWhy == "update"
	})
	if ours {
		off, why := false, ""
		_, _ = a.propose(ctx, "node.patch", system, consensus.NodePatch{ID: id, Maintenance: &off, MaintenanceWhy: &why})
	}
}

// verifyCompletedManagerSteps checks the running versions once more before
// declaring the replicated rolling plan successful.
func (a *App) verifyCompletedManagerSteps(p *model.UpdatePlan) error {
	for _, step := range p.Steps {
		if step.Component != "manager" || step.Status != "done" {
			continue
		}
		deadline := time.Now().Add(30 * time.Second)
		verified := false
		for time.Now().Before(deadline) {
			if err := a.ctx.Err(); err != nil {
				return err
			}
			if a.C() == nil || !a.C().IsLeader() {
				return errHandedOver
			}
			if peer, ok := a.peerState(step.Node); ok &&
				peer.Live.Version == step.To {
				verified = true
				break
			}
			select {
			case <-a.ctx.Done():
				return a.ctx.Err()
			case <-time.After(time.Second):
			}
		}
		if !verified {
			return fmt.Errorf(
				"%s: could not confirm running manager version %s after the rolling update",
				a.nodeName(step.Node), step.To,
			)
		}
	}
	return nil
}
