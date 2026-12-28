package server

import (
	"encoding/json"
	"testing"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)

func TestSetupIntentRequiresExplicitMode(t *testing.T) {
	cases := []struct {
		name string
		q    SetupRequest
		ok   bool
	}{
		{"empty", SetupRequest{}, false},
		{"implicit create", SetupRequest{Mode: "create", AGH: "fresh"}, false},
		{"confirmed create", SetupRequest{Mode: "create", AGH: "fresh", ConfirmCreate: true}, true},
		{"mixed modes", SetupRequest{Mode: "create", AGH: "fresh", ConfirmCreate: true, Token: "token"}, false},
		{"mixed address", SetupRequest{Mode: "create", AGH: "fresh", ConfirmCreate: true, JoinAddress: "10.0.0.1"}, false},
		{"missing review", SetupRequest{Mode: "join", AGH: "fresh", Token: "token"}, false},
		{"confirmed join", SetupRequest{Mode: "join", AGH: "adopt", Token: "token", JoinReview: "review"}, true},
		{"contradictory confirmation", SetupRequest{Mode: "join", AGH: "adopt", Token: "token", JoinReview: "review", ConfirmCreate: true}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := validateSetupIntent(c.q) == nil; got != c.ok {
				t.Fatalf("valid=%v, want %v", got, c.ok)
			}
		})
	}
}
func TestEnrollmentReviewBindsDestinationAndConfiguration(t *testing.T) {
	token := tokenBody{ID: "tok", CA: "authority"}
	p := enrollPreview{ClusterID: "c", ClusterName: "Parent", PolicyID: "p", PolicyName: "Kidsafe", Revision: 1, Sections: map[string]json.RawMessage{"rules": json.RawMessage(`["x"]`)}}
	base := enrollmentReview(token, p, nil)
	for _, change := range []func(*enrollPreview){
		func(x *enrollPreview) { x.ClusterID = "other" },
		func(x *enrollPreview) { x.PolicyID = "default" },
		func(x *enrollPreview) { x.PolicyName = "different" },
		func(x *enrollPreview) { x.NewPolicy = true },
		func(x *enrollPreview) { x.Revision++ },
		func(x *enrollPreview) { x.Sections = map[string]json.RawMessage{"rules": json.RawMessage(`["y"]`)} },
	} {
		x := p
		change(&x)
		if enrollmentReview(token, x, nil) == base {
			t.Fatal("changed destination did not invalidate review")
		}
	}
	if enrollmentReview(token, p, []Difference{{Section: "rules", Local: json.RawMessage(`["y"]`), Cluster: json.RawMessage(`["x"]`)}}) == base {
		t.Fatal("local configuration change did not invalidate review")
	}
	token.ID = "other"
	if enrollmentReview(token, p, nil) == base {
		t.Fatal("different token did not invalidate review")
	}
}
func TestMigrationSourceRequiresSingletonWithoutServiceAddresses(t *testing.T) {
	s := model.NewState()
	s.Cluster.ID = "source"
	s.Nodes["a"] = &model.Node{ID: "a", Role: model.RoleVoter}
	if err := migrationSourceCheck(s, "a"); err != nil {
		t.Fatal(err)
	}
	s.Nodes["b"] = &model.Node{ID: "b", Role: model.RoleNonVoter}
	if migrationSourceCheck(s, "a") == nil {
		t.Fatal("multi-node retirement allowed")
	}
	delete(s.Nodes, "b")
	s.VIPs["vip"] = &model.VIP{}
	if migrationSourceCheck(s, "a") == nil {
		t.Fatal("retirement with VIP allowed")
	}
	delete(s.VIPs, "vip")
	s.Networks = map[string]model.ServiceNetwork{"net": {}}
	if migrationSourceCheck(s, "a") == nil {
		t.Fatal("retirement with managed network allowed")
	}
}
