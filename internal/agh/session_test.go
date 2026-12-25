package agh

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionIsReusedAndRenewed(t *testing.T) {
	logins, valid := 0, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/control/login" {
			logins++
			if b, _ := io.ReadAll(r.Body); !strings.Contains(string(b), `"password":"right"`) {
				w.WriteHeader(403)
				return
			}
			valid = fmt.Sprint("s", logins)
			http.SetCookie(w, &http.Cookie{Name: "agh_session", Value: valid})
			return
		}
		if k, err := r.Cookie("agh_session"); err != nil || k.Value != valid {
			w.WriteHeader(401)
			return
		}
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, `{"version":"v1.0.3%s"}`, strings.Trim(string(b), `"`))
	}))
	defer srv.Close()
	ctx := context.Background()
	for range 5 {
		if _, err := New(srv.URL, "u", "right").Status(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if logins != 1 {
		t.Errorf("%d logins for five requests", logins)
	}
	valid = "expired"
	var out Status
	if err := New(srv.URL, "u", "right").Do(ctx, "POST", "/x", "-body", &out); err != nil || out.Version != "v1.0.3-body" || logins != 2 {
		t.Error("an expired session was not renewed with the same request body", err, out.Version, logins)
	}
	if _, err := New(srv.URL, "u", "wrong").Status(ctx); err == nil || logins != 3 {
		t.Error("a wrong password must fail after exactly one attempt", err, logins)
	}
}
