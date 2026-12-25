package platform

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"golang.org/x/sys/unix"
)

func osPaths() Paths {
	return Paths{"/etc/" + brand.Slug, "/var/lib/" + brand.Slug, "/run/" + brand.Slug, "/var/log/" + brand.Slug}
}
func hide(*exec.Cmd) {}

func Privileged() bool { return os.Geteuid() == 0 }

func HasServices() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

func sysctl(ctx context.Context, a ...string) (string, error) {
	if !HasServices() {
		return "", ErrNoServiceManager
	}
	return Run(ctx, "systemctl", a...)
}

func Service(ctx context.Context, name string) ServiceStatus {
	s := ServiceStatus{Name: name, State: "unknown"}
	o, err := sysctl(ctx, "show", name, "--property=LoadState,ActiveState,SubState,ActiveEnterTimestamp")
	if err != nil {
		return s
	}
	m := map[string]string{}
	for _, l := range strings.Split(o, "\n") {
		k, v, _ := strings.Cut(l, "=")
		m[k] = v
	}
	s.Present = m["LoadState"] == "loaded"
	s.Active = m["ActiveState"] == "active"
	s.State, s.Since = m["ActiveState"]+" ("+m["SubState"]+")", m["ActiveEnterTimestamp"]
	if !s.Present {
		s.State = "not installed"
	}
	return s
}

var unitName = regexp.MustCompile(`^[A-Za-z0-9@_.:-]+$`)

// Control accepts start, stop, restart, reload, enable, disable, mask or unmask.
func Control(ctx context.Context, name, action string) error {
	switch action {
	case "start", "stop", "restart", "reload", "enable", "disable", "mask", "unmask":
	default:
		return fmt.Errorf("unsupported service action %q", action)
	}
	if !unitName.MatchString(name) {
		return fmt.Errorf("invalid service name %q", name)
	}
	_, err := sysctl(ctx, action, name)
	return err
}

// InstallUnit writes and enables a systemd unit.
func InstallUnit(ctx context.Context, name, body string) error {
	p := "/etc/systemd/system/" + name + ".service"
	old, _ := os.ReadFile(p)
	if string(old) != body {
		if err := secret.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
		if _, err := sysctl(ctx, "daemon-reload"); err != nil {
			return err
		}
	}
	return Control(ctx, name, "enable")
}

func RemoveUnit(ctx context.Context, name string) error {
	p := "/etc/systemd/system/" + name + ".service"
	if _, err := os.Stat(p); err != nil {
		return nil
	}
	_ = Control(ctx, name, "stop")
	_ = Control(ctx, name, "disable")
	if err := os.Remove(p); err != nil {
		return err
	}
	_, err := sysctl(ctx, "daemon-reload")
	return err
}

func Logs(ctx context.Context, unit string, lines int) (string, error) {
	if !unitName.MatchString(unit) {
		return "", fmt.Errorf("invalid service name")
	}
	return Run(ctx, "journalctl", "-u", unit, "-n", strconv.Itoa(lines), "--no-pager", "-o", "short-iso")
}

// Detached starts a program that outlives this service, for example to replace it.
func Detached(ctx context.Context, name string, argv ...string) error {
	_, err := Run(ctx, "systemd-run", append([]string{"--collect", "--unit=" + name, "--property=Type=exec"}, argv...)...)
	return err
}

func portOwner(port int) string {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o, err := Run(c, "ss", "-lntupH", "sport", "=", ":"+strconv.Itoa(port))
	if err != nil {
		return ""
	}
	seen := []string{}
	for _, m := range regexp.MustCompile(`\(\("([^"]+)"`).FindAllStringSubmatch(o, -1) {
		if !strings.Contains(strings.Join(seen, ","), m[1]) {
			seen = append(seen, m[1])
		}
	}
	return strings.Join(seen, ", ")
}

type Distro struct{ ID, Like, Name, Version string }

func OSRelease() Distro {
	d := Distro{Name: "Linux"}
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return d
	}
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		k, v, _ := strings.Cut(s.Text(), "=")
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			d.ID = v
		case "ID_LIKE":
			d.Like = v
		case "PRETTY_NAME":
			d.Name = v
		case "VERSION_ID":
			d.Version = v
		}
	}
	return d
}

func PackageManager() string {
	for _, p := range []string{"apt-get", "dnf"} {
		if Which(p) != "" {
			return p
		}
	}
	return ""
}

// InstallPackages installs distribution packages; their repositories are signed.
func InstallPackages(ctx context.Context, upgrade bool, pkgs ...string) (string, error) {
	switch PackageManager() {
	case "apt-get":
		env := []string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l"}
		lock := "-o=DPkg::Lock::Timeout=300"
		if o, err := RunEnv(ctx, env, "apt-get", lock, "update"); err != nil && !upgrade {
			for _, p := range pkgs { // a cached index may still be enough
				if x, e := Run(ctx, "apt-cache", "policy", p); e != nil || strings.Contains(x, "Candidate: (none)") || x == "" {
					return o, err
				}
			}
		}
		a := []string{lock, "install", "-y", "--no-install-recommends", "-o=Dpkg::Options::=--force-confold"}
		if upgrade {
			a = append(a, "--only-upgrade")
		}
		return RunEnv(ctx, env, "apt-get", append(a, pkgs...)...)
	case "dnf":
		act := "install"
		if upgrade {
			act = "upgrade"
		}
		return Run(ctx, "dnf", append([]string{"-y", act}, pkgs...)...)
	}
	return "", fmt.Errorf("no supported package manager was found; install %s and run setup again", strings.Join(pkgs, ", "))
}

// PackageVersions returns the installed and available version of a package.
func PackageVersions(ctx context.Context, pkg string) (have, avail string) {
	switch PackageManager() {
	case "apt-get":
		o, _ := Run(ctx, "apt-cache", "policy", pkg)
		for _, l := range strings.Split(o, "\n") {
			l = strings.TrimSpace(l)
			if v, ok := strings.CutPrefix(l, "Installed: "); ok && v != "(none)" {
				have = v
			}
			if v, ok := strings.CutPrefix(l, "Candidate: "); ok && v != "(none)" {
				avail = v
			}
		}
	case "dnf":
		have, _ = Run(ctx, "rpm", "-q", "--qf", "%{VERSION}-%{RELEASE}", pkg)
		avail = have
		if o, err := Run(ctx, "dnf", "-q", "repoquery", "--latest-limit=1", "--qf", "%{version}-%{release}\n", pkg); err == nil && o != "" {
			avail = strings.TrimSpace(strings.Split(o, "\n")[0])
		}
	}
	return
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }

// ProbeARP asks who owns an IPv4 address and returns every distinct hardware
// address that answers. It uses an RFC 5227 probe, which does not alter caches.
func ProbeARP(iface string, ip netip.Addr, wait time.Duration) ([]string, error) {
	i, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, err
	}
	if len(i.HardwareAddr) != 6 || !ip.Is4() {
		return nil, fmt.Errorf("address probing is not available on %s", iface)
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, int(htons(unix.ETH_P_ARP)))
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	sa := &unix.SockaddrLinklayer{Protocol: htons(unix.ETH_P_ARP), Ifindex: i.Index}
	if err = unix.Bind(fd, sa); err != nil {
		return nil, err
	}
	a := ip.As4()
	p := append([]byte{255, 255, 255, 255, 255, 255}, i.HardwareAddr...)
	p = append(p, 8, 6, 0, 1, 8, 0, 6, 4, 0, 1)
	p = append(p, i.HardwareAddr...)
	p = append(p, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	p = append(p, a[:]...)
	p = append(p, make([]byte, 18)...)
	found := map[string]bool{}
	end := time.Now().Add(wait)
	b := make([]byte, 128)
	next := time.Now()
	for time.Now().Before(end) {
		if time.Now().After(next) {
			if err = unix.Sendto(fd, p, 0, sa); err != nil {
				return nil, err
			}
			next = time.Now().Add(wait / 3)
		}
		tv := unix.NsecToTimeval(int64(50 * time.Millisecond))
		_ = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &tv)
		n, _, err := unix.Recvfrom(fd, b, 0)
		if err != nil || n < 42 || b[21] != 2 { // replies only
			continue
		}
		if [4]byte(b[28:32]) == a {
			found[net.HardwareAddr(b[22:28]).String()] = true
		}
	}
	out := []string{}
	for m := range found {
		out = append(out, m)
	}
	return out, nil
}

// ClockSynced reports whether the kernel clock is disciplined by a time service.
func ClockSynced() (known, synced bool) {
	var t unix.Timex
	s, err := unix.Adjtimex(&t)
	if err != nil {
		return false, false
	}
	return true, s != unix.TIME_ERROR
}

// Protect limits data directories to administrators.
func Protect(p Paths) {
	for _, d := range []string{p.Config, p.Data, p.Log} {
		_ = os.Chmod(d, 0o750)
	}
	_ = os.Chmod(p.Run, 0o700)
}
