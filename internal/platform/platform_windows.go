package platform

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func osPaths() Paths {
	b := filepath.Join(os.Getenv("ProgramData"), brand.WindowsDir)
	return Paths{filepath.Join(b, "config"), filepath.Join(b, "data"), filepath.Join(b, "run"), filepath.Join(b, "logs")}
}
func hide(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

func Privileged() bool  { return windows.GetCurrentProcessToken().IsElevated() }
func HasServices() bool { return true }

func open(name string) (*mgr.Mgr, *mgr.Service, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, nil, err
	}
	s, err := m.OpenService(name)
	if err != nil {
		m.Disconnect()
		return nil, nil, err
	}
	return m, s, nil
}

func Service(_ context.Context, name string) ServiceStatus {
	r := ServiceStatus{Name: name, State: "not installed"}
	m, s, err := open(name)
	if err != nil {
		return r
	}
	defer m.Disconnect()
	defer s.Close()
	r.Present = true
	q, err := s.Query()
	if err != nil {
		r.State = "unknown"
		return r
	}
	r.State = map[svc.State]string{svc.Stopped: "stopped", svc.StartPending: "starting", svc.StopPending: "stopping", svc.Running: "running", svc.Paused: "paused"}[q.State]
	r.Active = q.State == svc.Running
	return r
}

func Control(ctx context.Context, name, action string) error {
	m, s, err := open(name)
	if err != nil {
		return fmt.Errorf("service %s: %w", name, err)
	}
	defer m.Disconnect()
	defer s.Close()
	wait := func(want svc.State) error {
		for i := 0; i < 150; i++ {
			if q, err := s.Query(); err != nil {
				return err
			} else if q.State == want {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		return errors.New("the service did not respond in time")
	}
	stop := func() error {
		if q, _ := s.Query(); q.State == svc.Stopped {
			return nil
		}
		if _, err := s.Control(svc.Stop); err != nil {
			return err
		}
		return wait(svc.Stopped)
	}
	start := func() error {
		if q, _ := s.Query(); q.State == svc.Running {
			return nil
		}
		if err := s.Start(); err != nil {
			return err
		}
		return wait(svc.Running)
	}
	switch action {
	case "start":
		return start()
	case "stop":
		return stop()
	case "restart", "reload":
		if err := stop(); err != nil {
			return err
		}
		return start()
	case "enable", "disable":
		c, err := s.Config()
		if err != nil {
			return err
		}
		c.StartType = mgr.StartAutomatic
		if action == "disable" {
			c.StartType = mgr.StartManual
		}
		return s.UpdateConfig(c)
	}
	return fmt.Errorf("unsupported service action %q", action)
}

func InstallUnit(context.Context, string, string) error { return ErrNoServiceManager }
func RemoveUnit(context.Context, string) error          { return nil }

func Logs(_ context.Context, unit string, lines int) (string, error) {
	b, err := os.ReadFile(filepath.Join(DefaultPaths().Log, "service.log"))
	if err != nil || unit != brand.Slug {
		return "", errors.New("Windows keeps this component's log in the Event Viewer")
	}
	l := strings.Split(string(b), "\n")
	return strings.Join(l[max(0, len(l)-lines):], "\n"), nil
}

func Detached(_ context.Context, _ string, argv ...string) error {
	c := exec.Command(argv[0], argv[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS | windows.CREATE_BREAKAWAY_FROM_JOB}
	if err := c.Start(); err != nil {
		c = exec.Command(argv[0], argv[1:]...)
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
		if err = c.Start(); err != nil {
			return err
		}
	}
	return c.Process.Release()
}

func portOwner(port int) string {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	o, err := Run(c, "netstat", "-ano")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(o, "\n") {
		f := strings.Fields(l)
		if len(f) >= 4 && strings.HasSuffix(f[1], ":"+strconv.Itoa(port)) {
			pid := f[len(f)-1]
			if t, err := Run(c, "tasklist", "/FI", "PID eq "+pid, "/FO", "CSV", "/NH"); err == nil {
				return strings.Trim(strings.Split(t, ",")[0], `"`) + " (process " + pid + ")"
			}
			return "process " + pid
		}
	}
	return ""
}

type Distro struct{ ID, Like, Name, Version string }

func OSRelease() Distro {
	v := windows.RtlGetVersion()
	n := "Windows"
	if v.ProductType != 1 {
		n = "Windows Server"
	} else if v.BuildNumber >= 22000 {
		n = "Windows 11"
	} else if v.MajorVersion == 10 {
		n = "Windows 10"
	}
	return Distro{ID: "windows", Name: fmt.Sprintf("%s (build %d)", n, v.BuildNumber), Version: fmt.Sprint(v.BuildNumber)}
}

func PackageManager() string { return "" }
func InstallPackages(context.Context, bool, ...string) (string, error) {
	return "", errors.New("Windows components are installed from their official downloads")
}
func PackageVersions(context.Context, string) (string, string) { return "", "" }

func ProbeARP(string, netip.Addr, time.Duration) ([]string, error) {
	return nil, errors.New("address probing is not available on Windows")
}
func ClockSynced() (known, synced bool) { return false, false }

// Protect removes inherited access, because ProgramData is readable by every user.
func Protect(p Paths) {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _ = Run(c, "icacls", filepath.Dir(p.Config), "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F", "/Q")
}
