package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"golang.org/x/crypto/argon2"
)

// Argon2id with parameters that a small ARM board can handle at login time.
const argonT, argonM, argonP = 2, 19 * 1024, 1

var hashSlots = make(chan struct{}, 2) // bounds memory used by parallel logins

func HashPassword(p string) string {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	salt := secret.Random(16)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonM, argonT, argonP, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(argon2.IDKey([]byte(p), salt, argonT, argonM, argonP, 32)))
}

func CheckPassword(h, p string) bool {
	f := strings.Split(h, "$")
	if len(f) != 6 || f[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var par uint8
	if _, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &m, &t, &par); err != nil {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(f[4])
	want, e2 := base64.RawStdEncoding.DecodeString(f[5])
	if e1 != nil || e2 != nil {
		return false
	}
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(p), salt, t, m, par, uint32(len(want))), want) == 1
}

var dummyHash = HashPassword("timing equalizer")

func validatePassword(p string) error {
	if utf8.RuneCountInString(p) < 10 {
		return errors.New("use at least 10 characters for the password")
	}
	if len(p) > 200 {
		return errors.New("the password is too long")
	}
	return nil
}

func validateUserName(n string) error {
	if len(n) < 1 || len(n) > 64 || strings.ContainsFunc(n, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@", r))
	}) {
		return errors.New("user names may contain letters, digits, dots, dashes, underscores and @")
	}
	return nil
}

// TOTP implements RFC 6238 with the parameters used by authenticator apps.
func TOTP(key []byte, t time.Time) string {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(t.Unix()/30))
	m := hmac.New(sha1.New, key)
	m.Write(b[:])
	s := m.Sum(nil)
	o := s[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(s[o:o+4])&0x7fffffff)%1000000)
}

func (a *App) checkMFA(ctx context.Context, u model.User, code string) bool {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	key, err := secret.Open(a.ckey, "mfa", u.MFASealed)
	if err != nil || code == "" {
		return false
	}
	now := time.Now()
	for _, d := range []int{0, -30, 30} {
		t := now.Add(time.Duration(d) * time.Second)
		if secret.Equal(TOTP(key, t), code) {
			// Each code works once.
			return a.limiter.allow("totp|"+u.Name+"|"+strconv.FormatInt(t.Unix()/30, 10), 1, time.Hour)
		}
	}
	h := secret.Hash(strings.ToUpper(code))
	if i := slices.Index(u.MFARecovery, h); i >= 0 {
		u.MFARecovery = slices.Delete(slices.Clone(u.MFARecovery), i, i+1)
		_, err := a.propose(ctx, "user.put", who{Name: u.Name}, u)
		return err == nil
	}
	return false
}

type principal struct {
	User, Role, Session, CSRF, IP string
	Token                         bool
}

func (p principal) who() who { return who{p.User, p.IP} }

type prinKey struct{}

func principalOf(r *http.Request) principal {
	p, _ := r.Context().Value(prinKey{}).(principal)
	return p
}

var rank = map[string]int{model.RoleViewer: 1, model.RoleOperator: 2, model.RoleAdmin: 3}

const cookieName = "__Host-agcm"

func clientIP(r *http.Request) string { return hostOf(r.RemoteAddr) }

func (a *App) user(name string) (u model.User, ok bool) {
	a.read(func(s *model.State) {
		if x := s.Users[name]; x != nil && !x.Disabled {
			u, ok = *x, true
		}
	})
	return
}

func (a *App) setCookie(w http.ResponseWriter, v string, exp time.Time) {
	c := &http.Cookie{Name: cookieName, Value: v, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, Expires: exp}
	if v == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (a *App) startSession(w http.ResponseWriter, r *http.Request, u model.User) (string, error) {
	tok, csrf := secret.Token(32), secret.Token(24)
	now := time.Now()
	exp := now.Add(time.Duration(max(1, a.settings().SessionHours)) * time.Hour)
	ua := r.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	// Only a hash is stored, so a copied database cannot be used to log in.
	if err := a.DB.Exec("INSERT INTO sessions VALUES(?,?,?,?,?,?,?,?,?)", secret.Hash(tok), u.Name, now.UnixMilli(), now.UnixMilli(), exp.UnixMilli(), clientIP(r), ua, u.Epoch, csrf); err != nil {
		return "", err
	}
	a.setCookie(w, tok, exp)
	return csrf, nil
}

// authenticate resolves a session cookie or API token.
func (a *App) authenticate(w http.ResponseWriter, r *http.Request) (principal, bool) {
	if p, ok := localPrincipal(r); ok {
		return p, true
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer "+brand.APIKeyPrefix) {
		t := secret.Hash(strings.TrimPrefix(h, "Bearer "))
		var p principal
		a.read(func(s *model.State) {
			for _, x := range s.APITokens {
				if secret.Equal(x.Hash, t) && (x.ExpiresAt == nil || time.Now().Before(*x.ExpiresAt)) {
					p = principal{User: "token:" + x.Name, Role: x.Role, Token: true, IP: clientIP(r)}
				}
			}
		})
		return p, p.Role != ""
	}
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) > 100 {
		return principal{}, false
	}
	id := secret.Hash(c.Value)
	var name, csrf string
	var seen, exp int64
	var epoch int
	found := false
	_ = a.DB.Rows(r.Context(), "SELECT user,seen,expires,epoch,csrf FROM sessions WHERE id=?", []any{id}, func(x *sql.Rows) error {
		found = true
		return x.Scan(&name, &seen, &exp, &epoch, &csrf)
	})
	now := time.Now()
	u, ok := a.user(name)
	revoked := false
	a.read(func(s *model.State) { _, revoked = s.RevokedSessions[id] })
	if !found || !ok || revoked || now.UnixMilli() > exp || u.Epoch != epoch {
		if found {
			_ = a.DB.Exec("DELETE FROM sessions WHERE id=?", id)
		}
		return principal{}, false
	}
	// Active sessions are extended silently; revocation is checked on every request.
	if now.Sub(time.UnixMilli(seen)) > 10*time.Minute {
		e := now.Add(time.Duration(max(1, a.settings().SessionHours)) * time.Hour)
		_ = a.DB.Exec("UPDATE sessions SET seen=?,expires=?,ip=? WHERE id=?", now.UnixMilli(), e.UnixMilli(), clientIP(r), id)
		if w != nil {
			a.setCookie(w, c.Value, e)
		}
	}
	return principal{User: u.Name, Role: u.Role, Session: id, CSRF: csrf, IP: clientIP(r)}, true
}

// Session is what other parts of the interface may see about a login.
type Session struct {
	ID      string `json:"id"`
	User    string `json:"user"`
	Created int64  `json:"created"`
	Seen    int64  `json:"seen"`
	Expires int64  `json:"expires"`
	IP      string `json:"ip"`
	Agent   string `json:"agent"`
}

func (a *App) sessions(ctx context.Context) ([]Session, error) {
	out := []Session{}
	err := a.DB.Rows(ctx, "SELECT id,user,created,seen,expires,ip,agent FROM sessions WHERE expires>? ORDER BY seen DESC", []any{time.Now().UnixMilli()}, func(x *sql.Rows) error {
		var s Session
		e := x.Scan(&s.ID, &s.User, &s.Created, &s.Seen, &s.Expires, &s.IP, &s.Agent)
		if u, ok := a.user(s.User); ok && e == nil {
			_ = u
			out = append(out, s)
		}
		return e
	})
	return out, err
}

func newMFA(user, cluster string) (key []byte, uri string) {
	key = secret.Random(20)
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(key)
	label := strings.NewReplacer(" ", "%20", ":", "").Replace(cluster) + ":" + user
	return key, "otpauth://totp/" + label + "?secret=" + s + "&issuer=" + strings.ReplaceAll(cluster, " ", "%20")
}
