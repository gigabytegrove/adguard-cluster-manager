package security

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

func TestTunnelHeuristic(t *testing.T) {
	l := Limits{Tunnel: true, UniqueLabels: 60, LabelLength: 28, Bypass: true}
	count := func(name func(int) string, typ string) (n int) {
		d := NewDetector()
		for i := 0; i < 300; i++ {
			for _, e := range d.Inspect(store.Query{TS: time.Now().UnixMilli(), Client: "c", Domain: name(i), Type: typ, Decision: "allowed"}, l) {
				if e.Kind == "security.tunnel" {
					n++
				}
			}
		}
		return
	}
	const al = "abcdefghijklmnopqrstuvwxyz234567"
	rnd := func(int) string {
		b := make([]byte, 45)
		for i := range b {
			b[i] = al[rand.Intn(len(al))]
		}
		return string(b) + ".t.example.com"
	}
	if n := count(rnd, "TXT"); n != 1 {
		t.Errorf("tunnel reported %d times, want once", n)
	}
	if n := count(func(i int) string { return fmt.Sprintf("img%d.cdn.example.com", i) }, "A"); n != 0 {
		t.Error("ordinary numbered hosts were reported")
	}
	if n := count(func(int) string { return "a-long-but-single-host-name-here.example.com" }, "A"); n != 0 {
		t.Error("one repeated name was reported")
	}
}

func TestPresetsAreDistinct(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Presets {
		if seen[p.URL] || seen[p.ID] || p.About == "" || p.License == "" {
			t.Error("bad preset", p.ID)
		}
		seen[p.URL], seen[p.ID] = true, true
	}
}
