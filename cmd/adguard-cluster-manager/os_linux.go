package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/packaging"
)

func run() error { return runForeground() }

func echoOff() func() {
	s := func(a string) { c := exec.Command("stty", a); c.Stdin = os.Stdin; _ = c.Run() }
	s("-echo")
	return func() { s("echo") }
}

// serviceCommand registers the service for archive installations. Packages ship the unit file.
func serviceCommand(args []string) error {
	if len(args) != 1 || args[0] != "install" {
		return errors.New("usage: service install")
	}
	if err := needRoot(); err != nil {
		return err
	}
	ctx := context.Background()
	if err := platform.InstallUnit(ctx, brand.Slug, packaging.Unit); err != nil {
		return err
	}
	return platform.Control(ctx, brand.Slug, "restart")
}

func removeProgram(ctx context.Context) error {
	exe, _ := os.Executable()
	if platform.Which("dpkg-query") != "" {
		if _, err := platform.Run(ctx, "dpkg-query", "-S", exe); err == nil {
			fmt.Println("To remove the program itself: apt-get remove " + brand.Slug)
			return nil
		}
	}
	if platform.Which("rpm") != "" {
		if _, err := platform.Run(ctx, "rpm", "-qf", exe); err == nil {
			fmt.Println("To remove the program itself: dnf remove " + brand.Slug)
			return nil
		}
	}
	err := platform.RemoveUnit(ctx, brand.Slug)
	_ = os.RemoveAll("/usr/libexec/" + brand.Slug)
	_ = os.Remove("/usr/bin/" + brand.Short)
	return errors.Join(err, os.Remove(exe))
}
