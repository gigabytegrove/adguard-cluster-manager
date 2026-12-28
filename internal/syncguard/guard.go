package syncguard

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed preflight.sh
var linuxPreflight string

//go:embed preflight.ps1
var windowsPreflight string

// Check detects known conflicting synchronization deployments without
// modifying services, containers, scheduled jobs or AdGuard configuration.
func Check(ctx context.Context) error {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		powershell := filepath.Join(os.Getenv("SystemRoot"),
			"System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		cmd = exec.CommandContext(ctx, powershell,
			"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "-")
		cmd.Stdin = strings.NewReader(windowsPreflight)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-s")
		cmd.Stdin = strings.NewReader(linuxPreflight)
	}
	cmd.Env = append(os.Environ(),
		"LC_ALL=C",
	)

	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return fmt.Errorf("synchronization preflight timed out: %w", ctx.Err())
	}
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = "Unable to complete synchronization conflict inspection."
		}
		return fmt.Errorf("%s", message)
	}
	return nil
}
