package server

import (
	"testing"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

func TestTOTPVectors(t *testing.T) { // RFC 6238, appendix B, last six digits
	key := []byte("12345678901234567890")
	for at, w := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if g := TOTP(key, time.Unix(at, 0)); g != w {
			t.Errorf("%d: %s, want %s", at, g, w)
		}
	}
}

func TestPasswords(t *testing.T) {
	h := HashPassword("a good password")
	if !CheckPassword(h, "a good password") || CheckPassword(h, "a bad password") || CheckPassword("", "") {
		t.Error("password check is wrong")
	}
}

func TestTokens(t *testing.T) {
	in := tokenBody{Addrs: []string{"1.2.3.4:8444"}, CA: "f", ID: "i", Key: "k"}
	if out, err := decodeToken(" " + encodeToken(in) + "\n"); err != nil || out.Key != "k" || out.Addrs[0] != in.Addrs[0] {
		t.Error(out, err)
	}
	for _, s := range []string{"", "AGCM1.", "AGCM1.e30", "nonsense"} {
		if _, err := decodeToken(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestLimiterRefills(t *testing.T) {
	l := newLimiter()
	for i := 0; i < 3; i++ {
		if !l.allow("k", 3, 90*time.Millisecond) {
			t.Fatal("refused too early")
		}
	}
	if l.allow("k", 3, 90*time.Millisecond) {
		t.Error("limit not enforced")
	}
	time.Sleep(50 * time.Millisecond)
	if !l.allow("k", 3, 90*time.Millisecond) {
		t.Error("did not refill")
	}
}

func TestNotificationCooldown(t *testing.T) {
	n := &notifier{sent: map[string]*cool{}}
	down, up := store.Event{Kind: "node.offline", Subject: "a"}, store.Event{Kind: "node.online", Subject: "a"}
	if n.admit(&up, time.Hour) {
		t.Error("recovery sent without an alarm")
	}
	if !n.admit(&down, time.Hour) || n.admit(&down, time.Hour) {
		t.Error("alarm must be sent exactly once")
	}
	if other := (store.Event{Kind: "node.offline", Subject: "b"}); !n.admit(&other, time.Hour) {
		t.Error("another node is a different alarm")
	}
	if !n.admit(&up, time.Hour) {
		t.Error("recovery was not sent")
	}
}

func TestSpreadsheetCells(t *testing.T) {
	if cell("=1+1") != "'=1+1" || cell("example.com") != "example.com" {
		t.Error("formula protection is wrong")
	}
}
