package syncguard

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestContainerConflictDetection(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux preflight")
	}

	// Exercise the actual detector's container inspection function.
	// Do not inspect or modify the developer's real containers.
	source, _, ok := strings.Cut(linuxPreflight, "\nscan_containers docker\n")
	if !ok {
		t.Fatal("container scanner entry point missing")
	}

	tests := []struct {
		name     string
		listing  string
		metadata string
		failure  bool
		blocked  bool
	}{
		{
			name:    "ordinary AdGuard Home",
			listing: "abc adguard adguard/adguardhome:latest",
		},
		{
			name:    "running synchronization container",
			listing: "abc sync bakito/adguardhome-sync:latest",
			blocked: true,
		},
		{
			name:    "stopped synchronization container",
			listing: "abc old-sync bakito/adguardhome-sync:latest",
			blocked: true,
		},
		{
			name:    "custom synchronization container name",
			listing: "abc adguard-sync custom/image:latest",
			blocked: true,
		},
		{
			name:     "renamed synchronization container",
			listing:  "abc helper custom/image:latest",
			metadata: `["/usr/bin/adguardhome-sync"]`,
			blocked:  true,
		},
		{
			name:     "Compose synchronization service",
			listing:  "abc helper custom/image:latest",
			metadata: `{"com.docker.compose.service":"adguard-sync"}`,
			blocked:  true,
		},
		{
			name:    "unrelated synchronization software",
			listing: "abc sync syncthing/syncthing:latest",
		},
		{
			name: "removed synchronization deployment",
		},
		{
			name:    "runtime inspection unavailable",
			failure: true,
			blocked: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()

			fake := `#!/bin/sh
case "$1" in
	ps)
		[ "$2" = "-a" ] || exit 90
		[ "$TEST_FAILURE" != "1" ] || exit 1
		printf '%s\n' "$TEST_LISTING"
		;;
	inspect)
		printf '%s\n' "$TEST_METADATA"
		;;
	*)
		exit 99
		;;
esac
`

			if err := os.WriteFile(
				filepath.Join(dir, "docker"),
				[]byte(fake),
				0755,
			); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command("/bin/sh", "-c",
				source+"\nscan_containers docker\nexit \"$conflicts\"\n")

			failure := "0"
			if tt.failure {
				failure = "1"
			}

			cmd.Env = append(os.Environ(),
				"PATH="+dir+":/usr/bin:/bin",
				"TEST_LISTING="+tt.listing,
				"TEST_METADATA="+tt.metadata,
				"TEST_FAILURE="+failure,
				"LC_ALL=C",
			)

			out, err := cmd.CombinedOutput()

			if tt.blocked {
				exit, ok := err.(*exec.ExitError)
				if !ok || exit.ExitCode() != 1 {
					t.Fatalf("expected blocker; error=%v output=%s", err, out)
				}
				if len(strings.TrimSpace(string(out))) == 0 {
					t.Fatal("blocker did not explain the conflict")
				}
			} else if err != nil {
				t.Fatalf("unexpected blocker: %v: %s", err, out)
			}
		})
	}
}

func TestInstallerDetectorConsistency(t *testing.T) {
	for _, file := range []string{
		"../../install.sh",
		"../../packaging/scripts/preinstall.sh",
	} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(string(data), linuxPreflight) {
			t.Errorf("%s does not contain the current detector", file)
		}
	}
}
