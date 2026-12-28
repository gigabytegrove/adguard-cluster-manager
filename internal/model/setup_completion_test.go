package model

import (
	"encoding/json"
	"testing"
)

func TestSupportsSetupCompletion(t *testing.T) {
	cases := map[string]bool{
		"":            false,
		"invalid":     false,
		"1.1.6":       false,
		"1.1.7-rc.1":  false,
		"1.1.7":       true,
		"v1.1.7":      true,
		"1.1.7+build": true,
		"1.1.8":       true,
		"1.2.0":       true,
		"2.0.0":       true,
	}
	for version, want := range cases {
		if got := SupportsSetupCompletion(version); got != want {
			t.Errorf("%q: got %t, want %t", version, got, want)
		}
	}
}

func TestSetupCompletionReady(t *testing.T) {
	s := NewState()
	if s.SetupCompletionReady() {
		t.Fatal("empty cluster must not be ready")
	}
	s.Nodes["one"] = &Node{Version: "1.1.7"}
	s.Nodes["two"] = &Node{Version: "1.1.6"}
	if s.SetupCompletionReady() {
		t.Fatal("mixed-version cluster must not be ready")
	}
	s.Nodes["two"].Version = "1.1.7"
	if !s.SetupCompletionReady() {
		t.Fatal("fully upgraded cluster must be ready")
	}
}

func TestSetupCompletionPersistence(t *testing.T) {
	s := NewState()
	s.SetupCompleted = map[string]bool{DefaultPolicyID: true}
	s.Settings = DefaultSettings()

	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	restored := NewState()
	if err := json.Unmarshal(b, restored); err != nil {
		t.Fatal(err)
	}
	if !restored.SetupCompleted[DefaultPolicyID] {
		t.Fatal("completion lost during snapshot round trip")
	}
	if restored.SetupCompleted["other"] {
		t.Fatal("completion leaked across policies")
	}
	restored.Settings = DefaultSettings()
	if !restored.SetupCompleted[DefaultPolicyID] {
		t.Fatal("settings replacement erased completion")
	}
}
