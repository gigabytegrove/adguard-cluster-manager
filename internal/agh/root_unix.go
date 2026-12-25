//go:build !windows

package agh

import (
	"fmt"
	"os"
	"syscall"
)

// sameRoot reports whether a process sees the same filesystem root as we do.
func sameRoot(pid int) bool {
	a, e1 := os.Stat("/")
	b, e2 := os.Stat(fmt.Sprintf("/proc/%d/root/", pid))
	if e1 != nil || e2 != nil {
		return true
	}
	x, ok1 := a.Sys().(*syscall.Stat_t)
	y, ok2 := b.Sys().(*syscall.Stat_t)
	return !ok1 || !ok2 || x.Dev == y.Dev && x.Ino == y.Ino
}
