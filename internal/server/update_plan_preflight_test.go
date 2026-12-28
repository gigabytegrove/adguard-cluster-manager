package server

import (
	"strings"
	"testing"
)

func managerInventory(id, installed, available string, update bool) Reply[[]Component] {
	return Reply[[]Component]{
		Node: id,
		Name: id,
		OK:   true,
		Data: []Component{{
			Key:       "manager",
			Installed: installed,
			Available: available,
			Update:    update,
			Supported: true,
		}},
	}
}

func TestPlanPreflightCompleteCluster(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.6", "1.1.7", true),
		managerInventory("dns2", "1.1.6", "1.1.7", true),
		managerInventory("dns3", "1.1.6", "1.1.7", true),
	}
	if err := validateUpdateInventory(
		rs, []string{"dns1", "dns2", "dns3"}, []string{"manager"}, false,
	); err != nil {
		t.Fatal(err)
	}
}

func TestPlanPreflightAlreadyUpdatedNode(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.7", "1.1.7", false),
		managerInventory("dns2", "1.1.6", "1.1.7", true),
	}
	if err := validateUpdateInventory(
		rs, []string{"dns1", "dns2"}, []string{"manager"}, false,
	); err != nil {
		t.Fatal(err)
	}
}

func TestPlanPreflightRejectsIncompleteCluster(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.6", "1.1.7", true),
	}
	err := validateUpdateInventory(
		rs, []string{"dns1", "dns2"}, []string{"manager"}, false,
	)
	if err == nil {
		t.Fatal("partial cluster inventory was accepted")
	}
}

func TestPlanPreflightRejectsUnknownRelease(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.6", "", false),
	}
	err := validateUpdateInventory(
		rs, []string{"dns1"}, []string{"manager"}, false,
	)
	if err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("expected incomplete inventory error, got %v", err)
	}
}

func TestPlanPreflightRejectsMixedTargets(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.6", "1.1.7", true),
		managerInventory("dns2", "1.1.6", "1.1.8", true),
	}
	err := validateUpdateInventory(
		rs, []string{"dns1", "dns2"}, []string{"manager"}, false,
	)
	if err == nil {
		t.Fatal("mixed release targets were accepted")
	}
}

func TestPlanPreflightRejectsStaleEligibility(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.6", "1.1.7", false),
	}
	err := validateUpdateInventory(
		rs, []string{"dns1"}, []string{"manager"}, false,
	)
	if err == nil {
		t.Fatal("stale update eligibility was accepted")
	}
}

func TestPlanPreflightRejectsUnapprovedMajorUpgrade(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.6", "2.0.0", true),
	}
	rs[0].Data[0].Major = true
	if err := validateUpdateInventory(
		rs, []string{"dns1"}, []string{"manager"}, false,
	); err == nil {
		t.Fatal("unapproved major upgrade was accepted")
	}
	if err := validateUpdateInventory(
		rs, []string{"dns1"}, []string{"manager"}, true,
	); err != nil {
		t.Fatal(err)
	}
}

func TestPlanPreflightRejectsUnreachableNode(t *testing.T) {
	rs := []Reply[[]Component]{
		managerInventory("dns1", "1.1.6", "1.1.7", true),
		{Node: "dns2", Name: "dns2", Error: "unreachable"},
	}
	if err := validateUpdateInventory(
		rs, []string{"dns1", "dns2"}, []string{"manager"}, false,
	); err == nil {
		t.Fatal("unreachable node was accepted")
	}
}

func TestPlanPreflightRejectsDuplicateNode(t *testing.T) {
	r := managerInventory("dns1", "1.1.6", "1.1.7", true)
	if err := validateUpdateInventory(
		[]Reply[[]Component]{r, r},
		[]string{"dns1"}, []string{"manager"}, false,
	); err == nil {
		t.Fatal("duplicate node inventory was accepted")
	}
}
