package secret

import (
	"strings"
	"testing"
)

func TestRedaction(t *testing.T) {
	in := `{"user":"admin","password":"p1","nested":[{"apiKey":"k1","token":"t1","ok":"yes"}],"url":"https://u:p2@h/x?token=t2&a=1","tokenEnabled":true,"passwordHash":"$argon2id$v=19$m=1,t=2,p=1$AAAA$BBBB","note":"was $2a$10$CCCC"}`
	out := string(RedactJSON([]byte(in)))
	for _, s := range []string{"p1", "k1", "t1", "p2", "t2", "$argon2id", "$2a$"} {
		if strings.Contains(out, "$2a") || strings.Contains(out, `"`+s) || strings.Contains(out, s+"@") || strings.Contains(out, "="+s) {
			t.Errorf("%s leaked: %s", s, out)
		}
	}
	if !strings.Contains(out, "admin") || !strings.Contains(out, "yes") {
		t.Error("harmless values were removed", out)
	}
	pem := "x -----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY----- y"
	if s := RedactText(pem + " password=abc"); strings.Contains(s, "AAAA") || strings.Contains(s, "abc") {
		t.Error(s)
	}
}

func TestSealing(t *testing.T) {
	k := Random(32)
	s, err := Seal(k, "a", []byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := Open(k, "a", s); err != nil || string(b) != "data" {
		t.Error(err)
	}
	if _, err := Open(k, "b", s); err == nil {
		t.Error("purpose is not enforced")
	}
	b, _ := SealPassphrase("correct", []byte("x"))
	if _, err := OpenPassphrase("wrong", b); err == nil {
		t.Error("wrong passphrase accepted")
	}
}
