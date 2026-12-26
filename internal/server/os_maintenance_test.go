package server

import "testing"

func TestRebootVerified(t *testing.T) {
	for _, tc := range []struct { r osJobResult; want bool }{
		{osJobResult{State: "rebooting", BootBefore: "a", BootNow: "b"}, true},
		{osJobResult{State: "rebooting", BootBefore: "a", BootNow: "a"}, false},
		{osJobResult{State: "rebooting", BootBefore: "", BootNow: "b"}, false},
		{osJobResult{State: "done", BootBefore: "a", BootNow: "b"}, false},
	} {
		if got := rebootVerified(tc.r); got != tc.want { t.Errorf("%+v: got %v, want %v", tc.r, got, tc.want) }
	}
}

func TestOSJobID(t *testing.T) {
	for _, id := range []string{"../escape", "/tmp/escape", "bad;reboot", ""} {
		if osJobID.MatchString(id) { t.Errorf("accepted unsafe ID %q", id) }
	}
	if !osJobID.MatchString("osjob_0123456789abcdef") { t.Fatal("valid ID rejected") }
}
