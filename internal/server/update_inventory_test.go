package server

import "testing"

func TestSharedReleaseReconcilesStaleNodeInventory(t *testing.T) {
	target := releaseTarget{
		Version: "1.1.7",
		URL:     "https://example.invalid/release",
	}

	nodes := []Component{
		{Key: "manager", Installed: "1.1.6", Available: "1.1.7", Update: true, Supported: true},
		{Key: "manager", Installed: "1.1.6", Available: "1.1.6", Update: false, Supported: true},
		{Key: "manager", Installed: "1.1.6", Available: "", Update: false, Supported: true},
	}

	for i, c := range nodes {
		got := reconcileInventoryComponent(c, target)
		if !got.Update || got.Available != "1.1.7" {
			t.Fatalf("node %d omitted from shared release: %+v", i, got)
		}
		if got.Installed != c.Installed {
			t.Fatalf("node %d installed version changed", i)
		}
	}
}

func TestSharedReleaseRecognizesUpdatedNode(t *testing.T) {
	c := Component{
		Key:       "manager",
		Installed: "1.1.7",
		Available: "1.1.8",
		Update:    true,
		Supported: true,
	}

	got := reconcileInventoryComponent(c, releaseTarget{Version: "1.1.7"})
	if got.Update || got.Major {
		t.Fatalf("updated node incorrectly marked pending: %+v", got)
	}
}

func TestSharedReleaseSourceFailureIsUnknown(t *testing.T) {
	c := Component{
		Key:       "manager",
		Installed: "1.1.6",
		Available: "1.1.7",
		Update:    true,
		Supported: true,
	}

	got := reconcileInventoryComponent(c, releaseTarget{Error: "unavailable"})
	if got.Available != "" || got.Update || got.Notes == "" {
		t.Fatalf("failed source presented stale release: %+v", got)
	}
}

func TestSharedReleasePreservesUnsupportedComponent(t *testing.T) {
	c := Component{
		Key:       "adguard",
		Installed: "0.107.1",
		Supported: false,
		Notes:     "Managed externally",
	}

	got := reconcileInventoryComponent(c, releaseTarget{Version: "0.107.2"})
	if got.Supported || got.Notes != c.Notes {
		t.Fatalf("external package ownership changed: %+v", got)
	}
}

func TestSharedReleaseMissingInstalledVersion(t *testing.T) {
	c := Component{Key: "manager", Supported: true}
	got := reconcileInventoryComponent(c, releaseTarget{Version: "1.1.7"})

	if got.Update || got.Installed != "" || got.Notes == "" {
		t.Fatalf("unknown installed version treated as known: %+v", got)
	}
}

func TestSharedReleaseMajorUpgrade(t *testing.T) {
	c := Component{
		Key:       "manager",
		Installed: "1.1.6",
		Supported: true,
	}

	got := reconcileInventoryComponent(c, releaseTarget{Version: "2.0.0"})
	if !got.Update || !got.Major {
		t.Fatalf("major upgrade confirmation was lost: %+v", got)
	}
}
