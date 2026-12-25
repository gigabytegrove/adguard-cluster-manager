// Package agh talks to official AdGuard Home releases through their HTTP API.
package agh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

// MinVersion is the oldest release whose API covers every synchronized section.
const MinVersion = "0.107.72"

type Client struct {
	URL, User, Pass string
	HTTP            *http.Client
	version         string
	Record          func(store.SyncOp) // receives redacted request and response bodies
	section         string
}

type APIError struct {
	Status int
	Body   string
	Path   string
}

func (e *APIError) Error() string {
	switch e.Status {
	case 401, 403:
		return "AdGuard Home rejected the stored credentials; update them on the node page"
	case 429:
		return "AdGuard Home is temporarily blocking logins after failed attempts"
	}
	return fmt.Sprintf("AdGuard Home %s answered %d: %s", e.Path, e.Status, strings.TrimSpace(e.Body))
}

func New(url, user, pass string) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), User: user, Pass: pass,
		HTTP: &http.Client{Timeout: 90 * time.Second, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// With returns a copy that records every write call.
func (c *Client) With(section string, rec func(store.SyncOp)) *Client {
	x := *c
	x.section, x.Record = section, rec
	return &x
}

func clip(b []byte) string {
	s := string(secret.RedactJSON(b))
	if len(s) > 65536 {
		return s[:65536] + "… [truncated, " + strconv.Itoa(len(s)) + " bytes]"
	}
	return s
}

// session is a login shared by all clients with the same credentials. AdGuard Home checks a
// password with bcrypt on every request that uses basic authentication, which takes seconds
// per synchronization on small ARM boards; a session needs that only once.
type session struct {
	mu     sync.Mutex
	cookie string
}

var sessions sync.Map

func (c *Client) session() *session {
	v, _ := sessions.LoadOrStore(secret.Hash(c.URL+"\x00"+c.User+"\x00"+c.Pass), &session{})
	return v.(*session)
}

// login returns the current session, or a new one if the current one is the rejected one.
// An empty result without an error means that basic authentication has to be used.
func (c *Client) login(ctx context.Context, rejected string) (string, error) {
	s := c.session()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cookie != "" && s.cookie != rejected {
		return s.cookie, nil
	}
	s.cookie = ""
	b, _ := json.Marshal(map[string]string{"name": c.User, "password": c.Pass})
	req, err := http.NewRequestWithContext(ctx, "POST", c.URL+"/control/login", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	switch res.StatusCode {
	case 401, 403, 429:
		return "", &APIError{res.StatusCode, "", "/login"}
	}
	for _, k := range res.Cookies() {
		if k.Name == "agh_session" {
			s.cookie = k.Value
		}
	}
	return s.cookie, nil
}

func (c *Client) send(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	rejected := ""
	for {
		req, err := http.NewRequestWithContext(ctx, method, c.URL+"/control"+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		cookie := ""
		if c.User != "" {
			if cookie, err = c.login(ctx, rejected); err != nil {
				return nil, err
			}
			if cookie != "" {
				req.AddCookie(&http.Cookie{Name: "agh_session", Value: cookie})
			} else {
				req.SetBasicAuth(c.User, c.Pass)
			}
		}
		res, err := c.HTTP.Do(req)
		if err == nil && cookie != "" && rejected == "" && (res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode == 302) {
			res.Body.Close()
			rejected = cookie // it expired or AdGuard Home lost it
			continue
		}
		return res, err
	}
}

// Do calls one control endpoint. in and out may be nil.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	t0 := time.Now()
	res, err := c.send(ctx, method, path, body)
	if e := (*APIError)(nil); errors.As(err, &e) {
		return e
	}
	op := store.SyncOp{Section: c.section, Method: method, Path: "/control" + path, Request: clip(body), At: t0.UnixMilli()}
	defer func() {
		if c.Record != nil {
			c.Record(op)
		}
	}()
	if err != nil {
		op.Micros, op.Error = time.Since(t0).Microseconds(), secret.RedactText(err.Error())
		return fmt.Errorf("AdGuard Home is not reachable: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	op.Micros, op.Status, op.Response = time.Since(t0).Microseconds(), res.StatusCode, clip(b)
	if err != nil {
		op.Error = err.Error()
		return err
	}
	if res.StatusCode >= 300 {
		e := &APIError{res.StatusCode, clip(b), path}
		if res.StatusCode < 400 {
			e = &APIError{401, "", path}
			if strings.Contains(res.Header.Get("Location"), "install") {
				return errors.New("AdGuard Home has not finished its first-run setup")
			}
		}
		op.Error = e.Error()
		return e
	}
	if out != nil {
		if err = json.Unmarshal(b, out); err != nil {
			op.Error = "unexpected response: " + err.Error()
			return fmt.Errorf("AdGuard Home %s returned an unexpected response: %w", path, err)
		}
	}
	return nil
}

type Status struct {
	Version            string   `json:"version"`
	Running            bool     `json:"running"`
	ProtectionEnabled  bool     `json:"protection_enabled"`
	ProtectionDuration int64    `json:"protection_disabled_duration"`
	DNSAddresses       []string `json:"dns_addresses"`
	DNSPort            int      `json:"dns_port"`
	HTTPPort           int      `json:"http_port"`
	StartTime          float64  `json:"start_time"`
	DHCPAvailable      bool     `json:"dhcp_available"`
}

func (c *Client) Status(ctx context.Context) (s Status, err error) {
	if err = c.Do(ctx, "GET", "/status", nil, &s); err == nil {
		c.version = strings.TrimPrefix(s.Version, "v")
	}
	return
}

func (c *Client) Version(ctx context.Context) string {
	if c.version == "" {
		_, _ = c.Status(ctx)
	}
	return c.version
}

// AtLeast compares dotted versions. A pre-release sorts before its final release.
func AtLeast(have, want string) bool {
	pre := func(s string) string {
		_, x, _ := strings.Cut(strings.SplitN(s, "+", 2)[0], "-")
		return x
	}
	p := func(s string) (o [3]int) {
		s = strings.TrimPrefix(s, "v")
		if i := strings.IndexAny(s, "-+"); i >= 0 {
			s = s[:i]
		}
		for i, x := range strings.SplitN(s, ".", 3) {
			o[i], _ = strconv.Atoi(x)
		}
		return
	}
	a, b := p(have), p(want)
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	x, y := pre(have), pre(want)
	return x == y || x == "" || y != "" && x > y
}
