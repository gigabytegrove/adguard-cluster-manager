package server

import (
	"context"
	"errors"
	"fmt"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/syncguard"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/nodecfg"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/resolver"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
	"github.com/shirou/gopsutil/v4/disk"
)

type nodecfgConfig = nodecfg.Config

func freeDisk(p string) uint64 {
	if d, err := disk.Usage(p); err == nil {
		return d.Free
	}
	return 0
}

func findUnbound() string {
	if runtime.GOOS != "windows" {
		return platform.Which("unbound")
	}
	for _, p := range []string{filepath.Join(os.Getenv("ProgramData"), brand.WindowsDir, "unbound-bin", "unbound.exe"), filepath.Join(os.Getenv("ProgramFiles"), "Unbound", "unbound.exe")} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// quietInstall adds a distribution package without letting its default service start,
// because that service would compete for port 53.
func quietInstall(ctx context.Context, pkg, unit string, note func(string)) (bool, error) {
	if platform.Which(pkg) != "" {
		return false, nil
	}
	note("Installing the " + pkg + " package from the distribution")
	if err := platform.Control(ctx, unit, "mask"); err != nil {
		return false, err
	}
	_, err := platform.InstallPackages(ctx, false, pkg)
	if e := platform.Control(ctx, unit, "unmask"); err == nil {
		err = e
	}
	if err != nil {
		return false, err
	}
	_ = platform.Control(ctx, unit, "disable")
	if platform.Which(pkg) == "" {
		return true, errors.New(pkg + " was installed but its program was not found")
	}
	return true, nil
}

func (a *App) provisionResolver(ctx context.Context, q SetupRequest, undo *[]func(), note func(string)) error {
	r := &a.Cfg.Resolver
	if q.AGH == "adopt" && r.Managed && platform.Service(ctx, a.res.ServiceName()).Active {
		note("Keeping the existing managed resolver during adoption")
		return nil
	}
	if r.Binary = findUnbound(); r.Binary == "" {
		var err error
		if runtime.GOOS == "windows" {
			r.Binary, err = installUnboundWindows(ctx, a.Paths, note)
		} else {
			_, err = quietInstall(ctx, "unbound", "unbound.service", note)
			if err == nil && platform.PackageManager() == "apt-get" && platform.Which("unbound-checkconf") == "" {
				err = errors.New("the unbound package is incomplete")
			}
			r.Binary = findUnbound()
		}
		if err != nil {
			return err
		}
		r.Installed = true
	}
	ap, err := netip.ParseAddrPort(r.Addr)
	if err != nil {
		return err
	}
	unit := a.res.ServiceName()
	if !platform.Service(ctx, unit).Active {
		if busy, by := platform.PortBusy(ap.Addr().String(), int(ap.Port())); busy {
			return fmt.Errorf("port %d is already used by %s", ap.Port(), by)
		}
	}
	r.Managed, r.RootHints, r.TrustAnchor = true, q.RootHints, q.TrustAnchor
	allowSELinux(ctx, int(ap.Port()))
	*undo = append(*undo, func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if runtime.GOOS == "windows" {
			_ = platform.Control(c, unit, "stop")
		}
		_ = platform.RemoveUnit(c, resolver.Unit)
	})
	note("Starting the resolver on " + r.Addr)
	return a.res.Apply(ctx, resolver.Default(), nil)
}

// allowSELinux labels the resolver port on enforcing systems.
func allowSELinux(ctx context.Context, port int) {
	if b, err := os.ReadFile("/sys/fs/selinux/enforce"); err != nil || strings.TrimSpace(string(b)) != "1" {
		return
	}
	if platform.Which("semanage") == "" {
		_, _ = platform.InstallPackages(ctx, false, "policycoreutils-python-utils")
	}
	for _, p := range []string{"tcp", "udp"} {
		if _, err := platform.Run(ctx, "semanage", "port", "-a", "-t", "dns_port_t", "-p", p, fmt.Sprint(port)); err != nil {
			_, _ = platform.Run(ctx, "semanage", "port", "-m", "-t", "dns_port_t", "-p", p, fmt.Sprint(port))
		}
	}
}

const stubFile = "/etc/systemd/resolved.conf.d/adguard-cluster-manager.conf"

// freeStub turns off only the local listener of systemd-resolved, as documented
// by AdGuard Home, and returns a function that restores it.
func freeStub(ctx context.Context) (func(), error) {
	if err := secret.WriteFile(stubFile, []byte("# Written by "+brand.Name+" so that AdGuard Home can use port 53.\n[Resolve]\nDNS=127.0.0.1\nDNSStubListener=no\n"), 0o644); err != nil {
		return nil, err
	}
	_ = os.Chmod(filepath.Dir(stubFile), 0o755)
	link, _ := os.Readlink("/etc/resolv.conf")
	if strings.HasSuffix(link, "stub-resolv.conf") {
		_ = os.Remove("/etc/resolv.conf")
		_ = os.Symlink("/run/systemd/resolve/resolv.conf", "/etc/resolv.conf")
	}
	restore := func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		os.Remove(stubFile)
		if strings.HasSuffix(link, "stub-resolv.conf") {
			_ = os.Remove("/etc/resolv.conf")
			_ = os.Symlink(link, "/etc/resolv.conf")
		}
		_ = platform.Control(c, "systemd-resolved.service", "restart")
	}
	if err := platform.Control(ctx, "systemd-resolved.service", "restart"); err != nil {
		restore()
		return nil, err
	}
	return restore, nil
}

func (a *App) provisionAGH(ctx context.Context, q SetupRequest, in Inspection, undo *[]func(), note func(string)) error {
	if in.AGH.Present && !in.AGH.Container {
		return errors.New("AdGuard Home is already installed; choose to adopt it")
	}
	if q.AGHWebHost == "" {
		q.AGHWebHost = "0.0.0.0"
	}
	if q.AGHWebPort == 0 {
		q.AGHWebPort = brand.DefaultAGHPort
	}
	if q.DNSHost == "" {
		q.DNSHost = "0.0.0.0"
	}
	if q.DNSPort == 0 {
		q.DNSPort = 53
	}
	for _, h := range []string{q.AGHWebHost, q.DNSHost} {
		if net.ParseIP(h) == nil {
			return fmt.Errorf("%q is not a valid listening address", h)
		}
	}
	// Fetch before touching port 53: the system may depend on that listener for its own lookups.
	tmp, err := os.MkdirTemp(a.Paths.Data, "download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	src, err := agh.DownloadRelease(ctx, tmp, note)
	if err != nil {
		return err
	}
	if in.StubFix && q.DNSPort == 53 {
		if !q.FixStub {
			return errors.New("systemd-resolved occupies port 53; allow setup to turn off its local listener")
		}
		note("Freeing port 53 from systemd-resolved")
		restore, err := freeStub(ctx)
		if err != nil {
			return err
		}
		*undo = append(*undo, restore)
		time.Sleep(time.Second)
	}
	if busy, by := platform.PortBusy(q.DNSHost, q.DNSPort); busy {
		return fmt.Errorf("port %d is used by %s; stop it and try again", q.DNSPort, by)
	}
	if busy, by := platform.PortBusy(q.AGHWebHost, q.AGHWebPort); busy {
		return fmt.Errorf("port %d is used by %s; choose another port for AdGuard Home", q.AGHWebPort, by)
	}
	dir := agh.InstallDir()
	*undo = append(*undo, func() {
		c, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		b := filepath.Join(dir, "AdGuardHome")
		if runtime.GOOS == "windows" {
			b += ".exe"
		}
		if _, err := os.Stat(b); err == nil {
			_ = agh.Uninstall(c, b, dir, false)
		}
		_ = os.RemoveAll(dir)
	})
	// A random password per node: nodes never share administrator passwords.
	pass := secret.Token(18)
	f, err := agh.InstallFresh(ctx, src, agh.FreshOptions{WebHost: q.AGHWebHost, WebPort: q.AGHWebPort, DNSHost: q.DNSHost, DNSPort: q.DNSPort, User: "admin", Password: pass}, note)
	if err != nil {
		return err
	}
	return a.useAGH(f, "admin", pass, true)
}

func (a *App) useAGH(f agh.Found, user, pass string, ours bool) error {
	g := &a.Cfg.AGH
	g.URL, g.User, g.Binary, g.WorkDir, g.ConfigPath, g.Service, g.Installed, g.Container = f.URL, user, f.Binary, f.WorkDir, f.ConfigPath, f.Service, ours, f.Container
	if err := a.setAGHPassword(pass); err != nil {
		return err
	}
	port := f.DNSPort
	if port == 0 {
		port = 53
	}
	g.DNSAddr = net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
	for i, b := range f.DNSBind {
		ip := net.ParseIP(b)
		if ip == nil {
			continue
		}
		if ip.IsUnspecified() || ip.IsLoopback() {
			g.DNSAddr = net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
			break
		}
		if i == 0 {
			g.DNSAddr = net.JoinHostPort(b, fmt.Sprint(port))
		}
	}
	return a.Cfg.Save()
}

func (a *App) adoptAGH(ctx context.Context, q SetupRequest, in Inspection, note func(string)) error {
	if err := syncguard.Check(ctx); err != nil {
		return err
	}

	f := in.AGH
	if q.AGHDir != "" {
		var err error
		if f, err = agh.At(ctx, q.AGHDir); err != nil {
			return err
		}
	}
	if q.AGHURL != "" {
		f.URL = strings.TrimRight(q.AGHURL, "/")
	}
	if !isLocalURL(f.URL) {
		return errors.New("enter the web address of the AdGuard Home on this machine")
	}
	c := agh.New(f.URL, q.AGHUser, q.AGHPassword)
	if err := agh.WaitReady(ctx, c, 8*time.Second); err != nil {
		return err
	}
	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if f.DNSPort == 0 {
		f.DNSPort = st.DNSPort
	}
	note("Found AdGuard Home " + st.Version + "; saving a verified backup before any change")
	if err = a.useAGH(f, q.AGHUser, q.AGHPassword, false); err != nil {
		return err
	}
	name, err := a.backupAGH(ctx)
	if err != nil {
		return fmt.Errorf("the backup could not be made, so nothing was changed: %w", err)
	}
	note("Backup saved as " + name)
	return nil
}

var urlRe = regexp.MustCompile(`^https?://[^/@\s?#]+(:\d+)?$`)

func isLocalURL(u string) bool { return urlRe.MatchString(u) }

func (a *App) provisionVIP(ctx context.Context, note func(string)) error {
	if _, err := quietInstall(ctx, "keepalived", "keepalived.service", note); err != nil {
		return err
	}
	a.vip = vip.New(a.Paths)
	k, isK := a.vip.(*vip.Keepalived)
	if isK && k.Helper != "" {
		if b, err := os.ReadFile("/sys/fs/selinux/enforce"); err == nil && strings.TrimSpace(string(b)) == "1" {
			_, _ = platform.Run(ctx, "chcon", "-t", "keepalived_unconfined_script_exec_t", k.Helper)
		}
	}
	if ok, why := a.vip.Supported(); !ok {
		return errors.New(why)
	}
	return nil
}

// installUnboundWindows uses the official NLnet Labs archive and its published checksum.
func installUnboundWindows(ctx context.Context, p platform.Paths, note func(string)) (string, error) {
	const page = "https://nlnetlabs.nl/downloads/unbound/"
	v, err := latestUnbound(ctx)
	if err != nil {
		return "", err
	}
	suffix := ""
	if runtime.GOARCH == "arm64" && platform.OSRelease().Version < "22000" {
		suffix = "-w32" // Windows 10 on ARM only emulates 32-bit x86
	}
	name := "unbound-" + v + suffix + ".zip"
	note("Downloading Unbound " + v + " from NLnet Labs")
	sum, err := platform.Fetch(ctx, page+name+".sha256", 4096)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(p.Data, "download-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	arc := filepath.Join(tmp, name)
	if err = platform.Download(ctx, page+name, arc, 100<<20); err != nil {
		return "", err
	}
	if err = verifySHA256(arc, strings.Fields(string(sum))[0]); err != nil {
		return "", err
	}
	if err = agh.Unzip(arc, filepath.Join(tmp, "x")); err != nil {
		return "", err
	}
	found := ""
	_ = filepath.Walk(filepath.Join(tmp, "x"), func(path string, i os.FileInfo, err error) error {
		if err == nil && strings.EqualFold(i.Name(), "unbound.exe") {
			found = filepath.Dir(path)
		}
		return nil
	})
	if found == "" {
		return "", errors.New("the Unbound archive has an unexpected layout")
	}
	dst := filepath.Join(filepath.Dir(p.Data), "unbound-bin")
	_ = os.RemoveAll(dst + ".old")
	_ = os.Rename(dst, dst+".old")
	if err = os.Rename(found, dst); err != nil {
		return "", err
	}
	bin := filepath.Join(dst, "unbound.exe")
	conf := filepath.Join(p.Data, "unbound", "unbound.conf")
	if platform.Service(ctx, "unbound").Present {
		return bin, nil
	}
	note("Registering the Unbound service")
	if _, err = platform.Run(ctx, "reg", "add", `HKLM\Software\Unbound`, "/v", "ConfigFile", "/t", "REG_SZ", "/d", conf, "/f"); err != nil {
		return "", err
	}
	if _, err = platform.Run(ctx, bin, "-w", "install"); err != nil {
		return "", err
	}
	return bin, platform.Control(ctx, "unbound", "enable")
}

var unboundZip = regexp.MustCompile(`unbound-(\d+\.\d+\.\d+)\.zip"`)

func latestUnbound(ctx context.Context) (string, error) {
	b, err := platform.Fetch(ctx, "https://nlnetlabs.nl/downloads/unbound/", 4<<20)
	if err != nil {
		return "", err
	}
	best := ""
	for _, m := range unboundZip.FindAllStringSubmatch(string(b), -1) {
		if best == "" || agh.AtLeast(m[1], best) {
			best = m[1]
		}
	}
	if best == "" {
		return "", errors.New("no Windows release of Unbound was found")
	}
	return best, nil
}
