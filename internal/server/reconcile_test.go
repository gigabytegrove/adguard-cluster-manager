package server

import (
	"testing"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)

func TestDriftPolicy(t *testing.T) {
	m := mark{Seen: "A", Want: "A"}
	rejected := &model.Pending{Status: "rejected", LocalHash: "L"}
	for _, c := range []struct {
		name           string
		m              mark
		known          bool
		cur, want, pol string
		p              *model.Pending
		expect         Decision
	}{
		{"already equal", m, true, "A", "A", "review", nil, InSync},
		{"both reached the same value", m, true, "B", "B", "review", nil, InSync},
		{"first contact after joining", mark{}, false, "X", "A", "review", nil, Apply},
		{"cluster changed", m, true, "A", "B", "review", nil, Apply},
		{"earlier attempt failed", mark{"A", "B"}, true, "A", "B", "review", nil, Apply},
		{"direct change, ask", m, true, "L", "A", "review", nil, Drift},
		{"direct change, accept", m, true, "L", "A", "import", nil, Import},
		{"direct change, undo", m, true, "L", "A", "restore", nil, Restore},
		{"both changed is never last-write-wins", m, true, "L", "B", "import", nil, Conflict},
		{"both changed, ask", m, true, "L", "B", "review", nil, Conflict},
		{"reviewed and refused", m, true, "L", "A", "review", rejected, Restore},
		{"changed again after refusal", m, true, "M", "A", "review", rejected, Drift},
	} {
		if d := Decide(c.m, c.known, c.cur, c.want, c.pol, c.p); d != c.expect {
			t.Errorf("%s: got %s, want %s", c.name, d, c.expect)
		}
	}
}
