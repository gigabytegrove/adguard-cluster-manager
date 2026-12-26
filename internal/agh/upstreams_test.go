package agh

import (
	"encoding/json"
	"testing"
)

func TestPortablePrivatePTR(t *testing.T) {
	for _, tc := range []struct {
		name string
		servers []string
		enabled bool
		want bool
	}{
		{"implicit OS fallback", nil, true, false},
		{"blank values", []string{" ", ""}, true, false},
		{"explicit internal server", []string{"192.0.2.53"}, true, true},
		{"disabled with retained server", []string{"192.0.2.53"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := Upstreams{Upstream: []string{"127.0.0.1:5335"}, Bootstrap: []string{"127.0.0.1:5335"}, LocalPTR: tc.servers, PrivatePTR: tc.enabled}
			raw := Canon(u)
			v, err := Find("upstreams").Normalize(raw)
			if err != nil { t.Fatal(err) }
			var got Upstreams
			if err := json.Unmarshal(Canon(v), &got); err != nil { t.Fatal(err) }
			if got.PrivatePTR != tc.want { t.Fatalf("private PTR: got %v, want %v", got.PrivatePTR, tc.want) }
			if len(got.Upstream) != 1 || got.Upstream[0] != u.Upstream[0] { t.Fatal("ordinary upstream changed") }
			if len(got.LocalPTR) != len(clean(tc.servers)) { t.Fatal("explicit private server changed") }
		})
	}
}
