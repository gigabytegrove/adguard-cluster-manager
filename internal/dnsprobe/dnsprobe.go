// Package dnsprobe performs real DNS lookups for health checks and diagnostics.
package dnsprobe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/miekg/dns"
)

type Result struct {
	Server  string   `json:"server"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Net     string   `json:"net"`
	OK      bool     `json:"ok"`
	RCode   string   `json:"rcode,omitempty"`
	AD      bool     `json:"authenticated"`
	Answers []string `json:"answers"`
	Micros  int64    `json:"us"`
	Error   string   `json:"error,omitempty"`
}

func addr(s string) string {
	if _, _, err := net.SplitHostPort(s); err != nil {
		return net.JoinHostPort(strings.Trim(s, "[]"), "53")
	}
	return s
}

// Query sends one DNS question. network is "udp" or "tcp".
func Query(ctx context.Context, server, name, qtype, network string, dnssec bool) Result {
	r := Result{Server: addr(server), Name: dns.Fqdn(name), Type: strings.ToUpper(qtype), Net: network, Answers: []string{}}
	t, ok := dns.StringToType[r.Type]
	if !ok {
		r.Error = "unknown record type"
		return r
	}
	if _, ok := dns.IsDomainName(r.Name); !ok {
		r.Error = "invalid domain name"
		return r
	}
	m := new(dns.Msg)
	m.SetQuestion(r.Name, t)
	m.SetEdns0(1232, dnssec)
	m.AuthenticatedData = true
	c := &dns.Client{Net: network, Timeout: 5 * time.Second}
	t0 := time.Now()
	a, _, err := c.ExchangeContext(ctx, m, r.Server)
	if err == nil && a.Truncated && network == "udp" {
		c.Net = "tcp"
		a, _, err = c.ExchangeContext(ctx, m, r.Server)
	}
	r.Micros = time.Since(t0).Microseconds()
	if err != nil {
		r.Error = err.Error()
		return r
	}
	r.RCode, r.AD = dns.RcodeToString[a.Rcode], a.AuthenticatedData
	for _, x := range a.Answer {
		r.Answers = append(r.Answers, strings.ReplaceAll(x.String(), "\t", " "))
	}
	r.OK = a.Rcode == dns.RcodeSuccess
	return r
}

// HealthName returns a unique name, so no cache can hide a broken resolver.
func HealthName() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b) + "." + brand.HealthZone
}

// Health verifies the whole local path. With the managed resolver the answer comes
// from Unbound through AdGuard Home and needs no Internet access. Otherwise the
// fallback name is resolved normally.
func Health(ctx context.Context, server, fallback string) error {
    return HealthProtocol(ctx,server,fallback,"udp")
}

// HealthProtocol verifies a particular transport on the configured DNS address.
func HealthProtocol(ctx context.Context, server, fallback, network string) error {
	name, want := HealthName(), brand.HealthAnswer
	if fallback != "" {
		name, want = fallback, ""
	}
	r := Query(ctx, server, name, "A", network, false)
	switch {
	case r.Error != "":
		return errors.New(r.Error)
	case want == "" && (r.RCode == "NOERROR" || r.RCode == "NXDOMAIN"):
		return nil
	case !r.OK:
		return fmt.Errorf("DNS answered %s", r.RCode)
	case want != "" && (len(r.Answers) == 0 || !strings.HasSuffix(r.Answers[0], want)):
		return errors.New("DNS answered without the expected record")
	}
	return nil
}

