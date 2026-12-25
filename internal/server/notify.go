package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

// EventKinds are the notifications a user can choose from.
var EventKinds = []struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
}{
	{"node.offline", "Node offline"}, {"node.online", "Node recovered"}, {"leader.changed", "Leader changed"}, {"quorum.lost", "Majority lost"}, {"quorum.restored", "Majority restored"},
	{"dns.unhealthy", "DNS service unhealthy"}, {"dns.recovered", "DNS service recovered"}, {"resolver.unhealthy", "Recursive resolver unhealthy"}, {"resolver.recovered", "Recursive resolver recovered"},
	{"vip.failover", "Virtual address moved"}, {"vip.duplicate", "Duplicate virtual address"}, {"vip.config", "Virtual address setup failed"}, {"sync.failed", "Synchronization failed"}, {"config.drift", "Direct change detected"},
	{"config.conflict", "Conflicting changes"}, {"cert.expiring", "Certificate expiring"}, {"feed.failed", "Filter list not updating"}, {"security.threat", "Threat domain blocked"}, {"security.tunnel", "Possible DNS tunnel"},
	{"security.bypass", "Encrypted DNS lookup"}, {"security.dnssec", "DNSSEC failures"}, {"update.available", "Update available"}, {"update.failed", "Update failed"}, {"update.done", "Update finished"}, {"backup.failed", "Backup failed"},
}

type notifier struct {
	a    *App
	ch   chan store.Event
	mu   sync.Mutex
	sent map[string]*cool
}
type cool struct {
	at      time.Time
	skipped int
}

func newNotifier(a *App) *notifier {
	n := &notifier{a: a, ch: make(chan store.Event, 256), sent: map[string]*cool{}}
	go n.run()
	return n
}

func (n *notifier) push(e store.Event) {
	select {
	case n.ch <- e:
	default: // the event itself is already stored
	}
}

// admit applies the cooldown: one message per kind and subject, with a count of
// what was held back. A recovery clears the matching alarm.
func (n *notifier) admit(e *store.Event, cooldown time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	clears := map[string]string{"node.online": "node.offline", "quorum.restored": "quorum.lost", "dns.recovered": "dns.unhealthy", "resolver.recovered": "resolver.unhealthy"}
	k := e.Kind + "|" + e.Subject
	if x := clears[e.Kind]; x != "" {
		if c := n.sent[x+"|"+e.Subject]; c == nil {
			return false // the alarm was never sent, so neither is its recovery
		} else if time.Since(c.at) >= cooldown {
			delete(n.sent, x+"|"+e.Subject)
		}
	}
	if c := n.sent[k]; c != nil && time.Since(c.at) < cooldown {
		c.skipped++
		return false
	} else if c != nil && c.skipped > 0 {
		e.Detail = strings.TrimSpace(e.Detail + fmt.Sprintf(" This also happened %d more times since the last message.", c.skipped))
	}
	if len(n.sent) > 2000 {
		n.sent = map[string]*cool{}
	}
	n.sent[k] = &cool{at: time.Now()}
	return true
}

func (n *notifier) run() {
	for {
		var e store.Event
		select {
		case <-n.a.ctx.Done():
			return
		case e = <-n.ch:
		}
		s := n.a.settings()
		if len(s.Channels) == 0 || !n.admit(&e, time.Duration(max(1, s.NotifyCooldownMin))*time.Minute) {
			continue
		}
		for _, c := range s.Channels {
			if !c.Enabled || len(c.Events) > 0 && !slices.Contains(c.Events, e.Kind) {
				continue
			}
			go func() {
				var err error
				for i := 0; i < 4; i++ {
					ctx, cancel := context.WithTimeout(n.a.ctx, 20*time.Second)
					err = n.send(ctx, c, e)
					cancel()
					if err == nil {
						return
					}
					select {
					case <-n.a.ctx.Done():
						return
					case <-time.After(time.Duration(5<<(2*i)) * time.Second):
					}
				}
				n.a.Log.Warn("notification failed", "channel", c.Name, "error", secret.RedactText(err.Error()))
				_ = n.a.DB.AddEvent(store.Event{ID: secret.ID("ev"), TS: time.Now().UnixMilli(), Kind: "notify.failed", Class: "system", Severity: "warning", Title: "A notification could not be delivered through " + c.Name, Detail: secret.RedactText(err.Error())})
			}()
		}
	}
}

func (n *notifier) secret(c model.Channel) string {
	if c.SecretSealed == "" {
		return ""
	}
	b, _ := secret.Open(n.a.ckey, "channel", c.SecretSealed)
	return string(b)
}

func validateChannel(c model.Channel) error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("a channel name is required")
	}
	switch c.Type {
	case "webhook", "monita", "ntfy":
		u, err := url.Parse(c.URL)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
			return errors.New("a valid web address is required for " + c.Name)
		}
	case "email":
		if c.SMTPHost == "" || c.SMTPPort < 1 || c.SMTPPort > 65535 || !strings.Contains(c.From, "@") || len(c.To) == 0 {
			return errors.New("mail server, port, sender and recipient are required for " + c.Name)
		}
		for _, x := range append([]string{c.From, c.SMTPHost}, c.To...) {
			if strings.ContainsAny(x, "\r\n<>") {
				return errors.New("a mail address contains invalid characters")
			}
		}
	default:
		return errors.New("unknown channel type")
	}
	return nil
}

func (n *notifier) send(ctx context.Context, c model.Channel, e store.Event) error {
	cluster := ""
	n.a.read(func(s *model.State) { cluster = s.Cluster.Name })
	node, key := n.a.nodeName(e.Node), n.secret(c)
	if c.Type == "email" {
		return sendMail(ctx, c, key, fmt.Sprintf("[%s] %s", cluster, e.Title), fmt.Sprintf("%s\n\n%s\n\nCluster: %s\nNode: %s\nTime: %s\nSeverity: %s\n", e.Title, e.Detail, cluster, node, time.UnixMilli(e.TS).Format(time.RFC1123), e.Severity))
	}
	body, _ := json.Marshal(map[string]any{"id": e.ID, "event": e.Kind, "severity": e.Severity, "title": e.Title, "message": e.Detail, "cluster": cluster, "node": node, "subject": e.Subject, "timestamp": time.UnixMilli(e.TS).UTC().Format(time.RFC3339), "source": brand.Slug})
	h, url := http.Header{"Content-Type": {"application/json"}}, c.URL
	switch c.Type {
	case "webhook":
		if key != "" {
			m := hmac.New(sha256.New, []byte(key))
			m.Write(body)
			h.Set("X-AGCM-Signature", "sha256="+hex.EncodeToString(m.Sum(nil)))
		}
	case "monita": // POST /message with an application token
		url = strings.TrimRight(url, "/")
		if !strings.HasSuffix(url, "/message") {
			url += "/message"
		}
		if key != "" {
			h.Set("X-Monita-Key", key)
		}
		msg := e.Detail
		if msg == "" {
			msg = e.Title
		}
		body, _ = json.Marshal(map[string]any{"title": cluster + ": " + e.Title, "message": msg + "\n\nNode: " + node, "priority": map[string]int{"critical": 9, "error": 7, "warning": 5}[e.Severity] + 1})
	case "ntfy":
		body = []byte(e.Title + "\n" + e.Detail)
		h = http.Header{"Title": {mime.QEncoding.Encode("utf-8", cluster+": "+e.Kind)}, "Priority": {map[string]string{"critical": "5", "error": "4", "warning": "3"}[e.Severity]}}
		if h.Get("Priority") == "" {
			h.Set("Priority", "2")
		}
		if key != "" {
			h.Set("Authorization", "Bearer "+key)
		}
	}
	r, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header = h
	r.Header.Set("User-Agent", brand.Slug+"/"+brand.Version)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode >= 300 {
		return fmt.Errorf("the receiver answered %s", res.Status)
	}
	return nil
}

func sendMail(ctx context.Context, c model.Channel, pass, subject, text string) error {
	addr := net.JoinHostPort(c.SMTPHost, fmt.Sprint(c.SMTPPort))
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	if t, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(t)
	}
	cfg := &tls.Config{ServerName: c.SMTPHost, MinVersion: tls.VersionTLS12}
	if c.SMTPTLS == "tls" {
		conn = tls.Client(conn, cfg)
	}
	s, err := smtp.NewClient(conn, c.SMTPHost)
	if err != nil {
		conn.Close()
		return err
	}
	defer s.Close()
	if c.SMTPTLS == "starttls" || c.SMTPTLS == "" {
		if err = s.StartTLS(cfg); err != nil {
			return fmt.Errorf("the mail server refused encryption: %w", err)
		}
	}
	if c.SMTPUser != "" {
		if c.SMTPTLS == "none" {
			return errors.New("a mail password is never sent over an unencrypted connection")
		}
		if err = s.Auth(smtp.PlainAuth("", c.SMTPUser, pass, c.SMTPHost)); err != nil {
			return err
		}
	}
	if err = s.Mail(c.From); err != nil {
		return err
	}
	for _, t := range c.To {
		if err = s.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := s.Data()
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s", c.From, strings.Join(c.To, ", "), mime.QEncoding.Encode("utf-8", subject), time.Now().Format(time.RFC1123Z), strings.ReplaceAll(text, "\n", "\r\n"))
	if err = w.Close(); err != nil {
		return err
	}
	return s.Quit()
}
