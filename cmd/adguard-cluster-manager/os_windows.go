package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/kardianos/service"
	"golang.org/x/sys/windows"
)

type program struct {
	cancel context.CancelFunc
	done   chan error
}

func (p *program) Start(s service.Service) error {
	ctx, c := context.WithCancel(context.Background())
	p.cancel, p.done = c, make(chan error, 1)
	w := rotating(filepath.Join(platform.DefaultPaths().Log, "service.log"))
	log := slog.New(slog.NewTextHandler(w, nil))
	go func() {
		err := serve(ctx, log)
		if err != nil {
			log.Error("service stopped", "error", err)
			if ctx.Err() == nil {
				os.Exit(1) // the recovery settings restart the service
			}
		}
		p.done <- err
	}()
	return nil
}
func (p *program) Stop(service.Service) error { p.cancel(); return <-p.done }

// rotating keeps at most two log files of 10 MB.
func rotating(path string) io.Writer {
	_ = os.MkdirAll(filepath.Dir(path), 0o750)
	return &rotator{path: path}
}

type rotator struct {
	path string
	f    *os.File
	n    int64
}

func (r *rotator) Write(b []byte) (int, error) {
	if r.f == nil {
		f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return 0, err
		}
		s, _ := f.Stat()
		r.f, r.n = f, s.Size()
	}
	if r.n > 10<<20 {
		r.f.Close()
		_ = os.Remove(r.path + ".1")
		_ = os.Rename(r.path, r.path+".1")
		r.f, r.n = nil, 0
		return r.Write(b)
	}
	n, err := r.f.Write(b)
	r.n += int64(n)
	return n, err
}

func svc() (service.Service, error) {
	return service.New(&program{}, &service.Config{Name: brand.Slug, DisplayName: brand.Name, Description: "Keeps AdGuard Home nodes synchronized and highly available.", Arguments: []string{"run"},
		Option: service.KeyValue{"OnFailure": "restart", "OnFailureDelayDuration": "5s", "OnFailureResetPeriod": 3600, "DelayedAutoStart": false}})
}

func run() error {
	if service.Interactive() {
		return runForeground()
	}
	s, err := svc()
	if err != nil {
		return err
	}
	return s.Run()
}

func firewall(ctx context.Context, add bool) error {
	exe, _ := os.Executable()
	rules := [][]string{{"web interface", "TCP", "8443", exe}, {"cluster", "TCP", "8444", exe}, {"discovery", "UDP", "5353", exe}, {"DNS over UDP", "UDP", "53", ""}, {"DNS over TCP", "TCP", "53", ""}}
	var errs []error
	for _, r := range rules {
		n := brand.Name + ": " + r[0]
		_, _ = platform.Run(ctx, "netsh", "advfirewall", "firewall", "delete", "rule", "name="+n)
		if add {
			a := []string{"advfirewall", "firewall", "add", "rule", "name=" + n, "dir=in", "action=allow", "protocol=" + r[1], "localport=" + r[2], "profile=private,domain"}
			if r[3] != "" {
				a = append(a, "program="+r[3])
			}
			_, err := platform.Run(ctx, "netsh", a...)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func serviceCommand(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: service install|uninstall")
	}
	if err := needRoot(); err != nil {
		return err
	}
	s, err := svc()
	if err != nil {
		return err
	}
	ctx := context.Background()
	switch args[0] {
	case "install":
		if !platform.Service(ctx, brand.Slug).Present {
			if err = s.Install(); err != nil {
				return err
			}
		}
		if err = firewall(ctx, true); err != nil {
			return err
		}
		return platform.Control(ctx, brand.Slug, "restart")
	case "uninstall":
		_ = platform.Control(ctx, brand.Slug, "stop")
		_ = firewall(ctx, false)
		if platform.Service(ctx, brand.Slug).Present {
			return s.Uninstall()
		}
		return nil
	}
	return errors.New("usage: service install|uninstall")
}

func removeProgram(context.Context) error { return serviceCommand([]string{"uninstall"}) }

func echoOff() func() {
	h := windows.Handle(os.Stdin.Fd())
	var m uint32
	if windows.GetConsoleMode(h, &m) != nil {
		return func() {}
	}
	_ = windows.SetConsoleMode(h, m&^windows.ENABLE_ECHO_INPUT)
	return func() { _ = windows.SetConsoleMode(h, m) }
}
