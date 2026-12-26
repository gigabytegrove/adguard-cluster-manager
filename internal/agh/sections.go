package agh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
)

// Section is one independently versioned part of the cluster configuration.
type Section struct {
	Key, Title string
	Read       func(context.Context, *Client) (any, error)
	Apply      func(ctx context.Context, c *Client, cur, want json.RawMessage) error
	Normalize  func(json.RawMessage) (any, error)
}

type Upstreams struct {
	Upstream      []string `json:"upstream_dns"`
	Bootstrap     []string `json:"bootstrap_dns"`
	Fallback      []string `json:"fallback_dns"`
	Mode          string   `json:"upstream_mode"`
	Timeout       int      `json:"upstream_timeout"`
	PrivatePTR    bool     `json:"use_private_ptr_resolvers"`
	LocalPTR      []string `json:"local_ptr_upstreams"`
	ResolveClient bool     `json:"resolve_clients"`
}

type DNSPolicy struct {
	RateLimit     int      `json:"ratelimit"`
	RateLimitV4   int      `json:"ratelimit_subnet_len_ipv4"`
	RateLimitV6   int      `json:"ratelimit_subnet_len_ipv6"`
	RateWhitelist []string `json:"ratelimit_whitelist"`
	BlockingMode  string   `json:"blocking_mode"`
	BlockingV4    string   `json:"blocking_ipv4,omitempty"`
	BlockingV6    string   `json:"blocking_ipv6,omitempty"`
	BlockedTTL    int      `json:"blocked_response_ttl"`
	ECS           bool     `json:"edns_cs_enabled"`
	ECSCustom     bool     `json:"edns_cs_use_custom"`
	ECSIP         string   `json:"edns_cs_custom_ip,omitempty"`
	DNSSEC        bool     `json:"dnssec_enabled"`
	DisableIPv6   bool     `json:"disable_ipv6"`
}

type Cache struct {
	Enabled    bool `json:"cache_enabled"`
	Size       int  `json:"cache_size"`
	TTLMin     int  `json:"cache_ttl_min"`
	TTLMax     int  `json:"cache_ttl_max"`
	Optimistic bool `json:"cache_optimistic"`
}

type Protection struct {
	Enabled bool `json:"enabled"`
}
type Filtering struct {
	Enabled  bool `json:"enabled"`
	Interval int  `json:"interval"`
}
type List struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}
type Rewrite struct {
	Domain  string `json:"domain"`
	Answer  string `json:"answer"`
	Enabled bool   `json:"enabled"`
}
type Rewrites struct {
	Enabled bool      `json:"enabled"`
	Items   []Rewrite `json:"items"`
}
type SafeSearch struct {
	Enabled    bool `json:"enabled"`
	Bing       bool `json:"bing"`
	DuckDuckGo bool `json:"duckduckgo"`
	Ecosia     bool `json:"ecosia"`
	Google     bool `json:"google"`
	Pixabay    bool `json:"pixabay"`
	Yandex     bool `json:"yandex"`
	YouTube    bool `json:"youtube"`
}
type Safety struct {
	SafeBrowsing bool       `json:"safebrowsing"`
	Parental     bool       `json:"parental"`
	SafeSearch   SafeSearch `json:"safesearch"`
}
type Services struct {
	Schedule map[string]any `json:"schedule"`
	IDs      []string       `json:"ids"`
}
type Access struct {
	Allowed    []string `json:"allowed_clients"`
	Disallowed []string `json:"disallowed_clients"`
	Hosts      []string `json:"blocked_hosts"`
}
type PersistentClient struct {
	Name             string         `json:"name"`
	IDs              []string       `json:"ids"`
	Tags             []string       `json:"tags"`
	Upstreams        []string       `json:"upstreams"`
	UseGlobal        bool           `json:"use_global_settings"`
	Filtering        bool           `json:"filtering_enabled"`
	Parental         bool           `json:"parental_enabled"`
	SafeBrowsing     bool           `json:"safebrowsing_enabled"`
	SafeSearch       SafeSearch     `json:"safe_search"`
	GlobalServices   bool           `json:"use_global_blocked_services"`
	Services         []string       `json:"blocked_services"`
	Schedule         map[string]any `json:"blocked_services_schedule"`
	IgnoreQueryLog   bool           `json:"ignore_querylog"`
	IgnoreStatistics bool           `json:"ignore_statistics"`
	CacheEnabled     bool           `json:"upstreams_cache_enabled"`
	CacheSize        int            `json:"upstreams_cache_size"`
}
type LogConfig struct {
	Enabled        bool     `json:"enabled"`
	Interval       float64  `json:"interval"`
	Ignored        []string `json:"ignored"`
	IgnoredEnabled bool     `json:"ignored_enabled"`
	// HealthLogged appears only in values read from a node whose log still
	// records health checks, so the difference triggers a correction.
	HealthLogged bool `json:"health_logged,omitempty"`
}
type QueryLogConfig struct {
	LogConfig
	Anonymize bool `json:"anonymize_client_ip"`
}
type Logging struct {
	QueryLog QueryLogConfig `json:"querylog"`
	Stats    LogConfig      `json:"stats"`
}

func clean(l []string) []string {
	out := []string{}
	for _, s := range l {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
func sorted(l []string) []string { l = clean(l); sort.Strings(l); return l }

// Canon renders a value in the stable form used for hashing and comparison.
func Canon(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func parse[T any](raw json.RawMessage) (T, error) {
	var v T
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return v, fmt.Errorf("invalid value: %w", err)
	}
	return v, nil
}

func norm[T any](fn func(*T) error) func(json.RawMessage) (any, error) {
	return func(raw json.RawMessage) (any, error) {
		v, err := parse[T](raw)
		if err != nil {
			return nil, err
		}
		if err = fn(&v); err != nil {
			return nil, err
		}
		return v, nil
	}
}

func readNorm[T any](get func(context.Context, *Client) (T, error), fn func(*T) error) func(context.Context, *Client) (any, error) {
	return func(ctx context.Context, c *Client) (any, error) {
		v, err := get(ctx, c)
		if err != nil {
			return nil, err
		}
		_ = fn(&v) // values already accepted by AdGuard Home are never rejected
		return v, nil
	}
}

func getDNS[T any](ctx context.Context, c *Client) (v T, err error) {
	err = c.Do(ctx, "GET", "/dns_info", nil, &v)
	return
}

func dnsApply(ctx context.Context, c *Client, _, want json.RawMessage) error {
	return c.Do(ctx, "POST", "/dns_config", want, nil)
}

func normUp(v *Upstreams) error {
	v.Upstream, v.Bootstrap, v.Fallback, v.LocalPTR = clean(v.Upstream), clean(v.Bootstrap), clean(v.Fallback), clean(v.LocalPTR)
	if v.Mode == "" {
		v.Mode = "load_balance"
	}
	if v.Timeout <= 0 {
		v.Timeout = 10
	}
	if !slices.Contains([]string{"load_balance", "parallel", "fastest_addr"}, v.Mode) {
		return errors.New("unknown upstream mode")
	}
	if len(v.Upstream) == 0 {
		return errors.New("at least one upstream server is required")
	}
	if len(v.Bootstrap) == 0 { // AdGuard Home replaces an empty list with public resolvers
		return errors.New("at least one bootstrap server is required; use the local resolver to avoid public DNS")
	}
	return nil
}

// Cluster policy must not depend on the operating system's implicit PTR
// resolver: it may point back at AdGuard Home or be absent on a new node.
// Keep explicit private upstreams intact and never substitute a public DNS.
func normPortableUp(v *Upstreams) error {
	if err := normUp(v); err != nil {
		return err
	}
	if len(v.LocalPTR) == 0 {
		v.PrivatePTR = false
	}
	return nil
}

func normPolicy(v *DNSPolicy) error {
	v.RateWhitelist = sorted(v.RateWhitelist)
	if v.BlockingMode != "custom_ip" {
		v.BlockingV4, v.BlockingV6 = "", ""
	} else {
		a, e1 := netip.ParseAddr(v.BlockingV4)
		b, e2 := netip.ParseAddr(v.BlockingV6)
		if e1 != nil || e2 != nil || !a.Is4() || !b.Is6() {
			return errors.New("custom blocking needs one IPv4 and one IPv6 address")
		}
	}
	if !v.ECSCustom {
		v.ECSIP = ""
	} else if _, err := netip.ParseAddr(v.ECSIP); err != nil {
		return errors.New("the EDNS client subnet address is not valid")
	}
	if !slices.Contains([]string{"default", "refused", "nxdomain", "null_ip", "custom_ip"}, v.BlockingMode) {
		return errors.New("unknown blocking mode")
	}
	if v.RateLimit < 0 || v.BlockedTTL < 0 || v.RateLimitV4 < 0 || v.RateLimitV4 > 32 || v.RateLimitV6 < 0 || v.RateLimitV6 > 128 {
		return errors.New("a DNS limit is out of range")
	}
	return nil
}

func normCache(v *Cache) error {
	if v.Size < 0 || v.TTLMin < 0 || v.TTLMax < 0 || v.TTLMax > 0 && v.TTLMin > v.TTLMax {
		return errors.New("cache values are out of range")
	}
	if v.Enabled && v.Size == 0 {
		return errors.New("an enabled cache needs a size above zero")
	}
	return nil
}

func isHTTP(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func normLists(v *[]List) error {
	seen, out := map[string]bool{}, []List{}
	for _, l := range *v {
		l.URL, l.Name = strings.TrimSpace(l.URL), strings.TrimSpace(l.Name)
		if !isHTTP(l.URL) {
			return fmt.Errorf("%q is not a web address; lists stored in local files stay local to each node", l.URL)
		}
		if seen[l.URL] {
			return fmt.Errorf("the list %s appears twice", l.URL)
		}
		seen[l.URL] = true
		if l.Name == "" {
			l.Name = l.URL
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	*v = out
	return nil
}

// FilterStatus is AdGuard Home's own report about its lists.
type FilterStatus struct {
	Enabled  bool `json:"enabled"`
	Interval int  `json:"interval"`
	Filters  []struct {
		List
		ID          int64  `json:"id"`
		RulesCount  int    `json:"rules_count"`
		LastUpdated string `json:"last_updated"`
	} `json:"filters"`
	Whitelist []struct {
		List
		ID          int64  `json:"id"`
		RulesCount  int    `json:"rules_count"`
		LastUpdated string `json:"last_updated"`
	} `json:"whitelist_filters"`
	UserRules []string `json:"user_rules"`
}

func (c *Client) Filters(ctx context.Context) (f FilterStatus, err error) {
	err = c.Do(ctx, "GET", "/filtering/status", nil, &f)
	return
}

func readLists(white bool) func(context.Context, *Client) (any, error) {
	return func(ctx context.Context, c *Client) (any, error) {
		f, err := c.Filters(ctx)
		if err != nil {
			return nil, err
		}
		out := []List{}
		src := f.Filters
		if white {
			src = f.Whitelist
		}
		for _, x := range src {
			if isHTTP(x.URL) {
				out = append(out, x.List)
			}
		}
		_ = normLists(&out)
		return out, nil
	}
}

func applyLists(white bool) func(context.Context, *Client, json.RawMessage, json.RawMessage) error {
	return func(ctx context.Context, c *Client, cur, want json.RawMessage) error {
		have, err := parse[[]List](cur)
		if err != nil {
			return err
		}
		need, err := parse[[]List](want)
		if err != nil {
			return err
		}
		m := map[string]List{}
		for _, l := range have {
			m[l.URL] = l
		}
		var errs []error // one unreachable list must not block the others
		fail := func(l List, err error) {
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", l.Name, err))
			}
		}
		set := func(l List) error {
			return c.Do(ctx, "POST", "/filtering/set_url", map[string]any{"url": l.URL, "whitelist": white, "data": l}, nil)
		}
		for _, l := range need {
			h, ok := m[l.URL]
			if !ok {
				err := c.Do(ctx, "POST", "/filtering/add_url", map[string]any{"name": l.Name, "url": l.URL, "whitelist": white}, nil)
				if err == nil && !l.Enabled {
					err = set(l)
				}
				fail(l, err)
			} else if h != l {
				fail(l, set(l))
			}
			delete(m, l.URL)
		}
		for _, l := range have {
			if _, gone := m[l.URL]; gone {
				fail(l, c.Do(ctx, "POST", "/filtering/remove_url", map[string]any{"url": l.URL, "whitelist": white}, nil))
			}
		}
		return errors.Join(errs...)
	}
}

func normRules(v *[]string) error {
	out := []string{}
	for _, s := range *v {
		if strings.ContainsAny(s, "\x00") {
			return errors.New("rules contain invalid characters")
		}
		for _, l := range strings.Split(s, "\n") {
			out = append(out, strings.TrimSpace(l))
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	*v = out
	return nil
}

func validDomain(d string) bool {
	d = strings.TrimPrefix(d, "*.")
	if d == "" || len(d) > 253 {
		return false
	}
	for _, l := range strings.Split(strings.TrimSuffix(d, "."), ".") {
		if l == "" || len(l) > 63 || strings.ContainsAny(l, " \t\r\n/\\\"'<>|") {
			return false
		}
	}
	return true
}

func normRewrites(v *Rewrites) error {
	seen, out := map[string]bool{}, []Rewrite{}
	for _, r := range v.Items {
		r.Domain, r.Answer = strings.ToLower(strings.TrimSpace(r.Domain)), strings.TrimSpace(r.Answer)
		if !validDomain(r.Domain) {
			return fmt.Errorf("%q is not a valid domain", r.Domain)
		}
		if _, err := netip.ParseAddr(r.Answer); err != nil && r.Answer != "A" && r.Answer != "AAAA" && !validDomain(r.Answer) {
			return fmt.Errorf("%q is not a valid answer for %s", r.Answer, r.Domain)
		}
		if k := r.Domain + "\x00" + r.Answer; !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Domain != out[j].Domain {
			return out[i].Domain < out[j].Domain
		}
		return out[i].Answer < out[j].Answer
	})
	v.Items = out
	return nil
}

func getRewrites(ctx context.Context, c *Client) (v Rewrites, err error) {
	if err = c.Do(ctx, "GET", "/rewrite/list", nil, &v.Items); err == nil {
		err = c.Do(ctx, "GET", "/rewrite/settings", nil, &struct {
			E *bool `json:"enabled"`
		}{&v.Enabled})
	}
	return
}

func applyRewrites(ctx context.Context, c *Client, cur, want json.RawMessage) error {
	have, err := parse[Rewrites](cur)
	if err != nil {
		return err
	}
	need, err := parse[Rewrites](want)
	if err != nil {
		return err
	}
	k := func(r Rewrite) string { return r.Domain + "\x00" + r.Answer }
	m := map[string]Rewrite{}
	for _, r := range have.Items {
		m[k(r)] = r
	}
	var errs []error
	for _, r := range need.Items {
		h, ok := m[k(r)]
		if !ok {
			errs = append(errs, c.Do(ctx, "POST", "/rewrite/add", r, nil))
		} else if h != r {
			errs = append(errs, c.Do(ctx, "PUT", "/rewrite/update", map[string]any{"target": h, "update": r}, nil))
		}
		delete(m, k(r))
	}
	for _, r := range have.Items {
		if _, gone := m[k(r)]; gone {
			errs = append(errs, c.Do(ctx, "POST", "/rewrite/delete", r, nil))
		}
	}
	if have.Enabled != need.Enabled {
		errs = append(errs, c.Do(ctx, "PUT", "/rewrite/settings/update", Protection{need.Enabled}, nil))
	}
	return errors.Join(errs...)
}

func validClientID(s string) bool {
	if _, err := netip.ParseAddr(s); err == nil {
		return true
	}
	if _, err := netip.ParsePrefix(s); err == nil {
		return true
	}
	if _, err := net.ParseMAC(s); err == nil {
		return true
	}
	if len(s) > 63 || s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func normClients(v *[]PersistentClient) error {
	names, ids := map[string]bool{}, map[string]string{}
	out := []PersistentClient{}
	for _, p := range *v {
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" || names[p.Name] {
			return fmt.Errorf("client name %q is empty or used twice", p.Name)
		}
		names[p.Name] = true
		p.IDs, p.Tags, p.Upstreams, p.Services = sorted(p.IDs), sorted(p.Tags), clean(p.Upstreams), sorted(p.Services)
		if len(p.IDs) == 0 {
			return fmt.Errorf("client %s needs at least one identifier", p.Name)
		}
		for _, i := range p.IDs {
			if !validClientID(i) {
				return fmt.Errorf("%q is not an IP address, network, MAC address or lowercase client ID", i)
			}
			if o := ids[i]; o != "" {
				return fmt.Errorf("%s is used by both %s and %s", i, o, p.Name)
			}
			ids[i] = p.Name
		}
		if p.Schedule == nil {
			p.Schedule = map[string]any{"time_zone": "UTC"}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	*v = out
	return nil
}

func getClients(ctx context.Context, c *Client) ([]PersistentClient, error) {
	var r struct {
		Clients []PersistentClient `json:"clients"`
	}
	err := c.Do(ctx, "GET", "/clients", nil, &r)
	return r.Clients, err
}

func applyClients(ctx context.Context, c *Client, cur, want json.RawMessage) error {
	have, err := parse[[]PersistentClient](cur)
	if err != nil {
		return err
	}
	need, err := parse[[]PersistentClient](want)
	if err != nil {
		return err
	}
	m := map[string]string{}
	for _, p := range have {
		m[p.Name] = string(Canon(p))
	}
	keep := map[string]bool{}
	for _, p := range need {
		keep[p.Name] = true
	}
	del := func(n string) error {
		return c.Do(ctx, "POST", "/clients/delete", map[string]string{"name": n}, nil)
	}
	var errs []error
	for _, p := range have {
		if !keep[p.Name] {
			errs = append(errs, del(p.Name))
		}
	}
	var redo []PersistentClient // identifiers may be moving between two clients
	for _, p := range need {
		if h, ok := m[p.Name]; ok && h != string(Canon(p)) {
			if c.Do(ctx, "POST", "/clients/update", map[string]any{"name": p.Name, "data": p}, nil) != nil {
				redo = append(redo, p)
			}
		}
	}
	for _, p := range redo {
		errs = append(errs, del(p.Name))
	}
	for _, p := range need {
		if _, ok := m[p.Name]; !ok || slices.ContainsFunc(redo, func(r PersistentClient) bool { return r.Name == p.Name }) {
			if err := c.Do(ctx, "POST", "/clients/add", p, nil); err != nil {
				errs = append(errs, fmt.Errorf("client %s: %w", p.Name, err))
			}
		}
	}
	return errors.Join(errs...)
}

func getSafety(ctx context.Context, c *Client) (v Safety, err error) {
	var e Protection
	if err = c.Do(ctx, "GET", "/safebrowsing/status", nil, &e); err != nil {
		return
	}
	v.SafeBrowsing = e.Enabled
	if err = c.Do(ctx, "GET", "/parental/status", nil, &e); err != nil {
		return
	}
	v.Parental = e.Enabled
	err = c.Do(ctx, "GET", "/safesearch/status", nil, &v.SafeSearch)
	return
}

func applySafety(ctx context.Context, c *Client, cur, want json.RawMessage) error {
	have, err := parse[Safety](cur)
	if err != nil {
		return err
	}
	need, err := parse[Safety](want)
	if err != nil {
		return err
	}
	toggle := func(name string, on bool) error {
		if AtLeast(c.Version(ctx), "1.0.1") { // the enable/disable calls are deprecated from 1.0.1
			return c.Do(ctx, "PUT", "/"+name, Protection{on}, nil)
		}
		return c.Do(ctx, "POST", "/"+name+map[bool]string{true: "/enable", false: "/disable"}[on], nil, nil)
	}
	var errs []error
	if have.SafeBrowsing != need.SafeBrowsing {
		errs = append(errs, toggle("safebrowsing", need.SafeBrowsing))
	}
	if have.Parental != need.Parental {
		errs = append(errs, toggle("parental", need.Parental))
	}
	if have.SafeSearch != need.SafeSearch {
		errs = append(errs, c.Do(ctx, "PUT", "/safesearch/settings", need.SafeSearch, nil))
	}
	return errors.Join(errs...)
}

func normServices(v *Services) error {
	v.IDs = sorted(v.IDs)
	if v.Schedule == nil {
		v.Schedule = map[string]any{"time_zone": "UTC"}
	}
	return nil
}

func normAccess(v *Access) error {
	v.Allowed, v.Disallowed, v.Hosts = sorted(v.Allowed), sorted(v.Disallowed), sorted(v.Hosts)
	for _, x := range append(slices.Clone(v.Allowed), v.Disallowed...) {
		if !validClientID(x) {
			return fmt.Errorf("%q is not an IP address, network or client ID", x)
		}
	}
	for _, x := range v.Allowed {
		if slices.Contains(v.Disallowed, x) {
			return fmt.Errorf("%s is both allowed and disallowed", x)
		}
	}
	return nil
}

// The health-check domain is excluded from logs and statistics so that checks
// never distort them. The managed entry is hidden from the cluster value.
const healthIgnore = "||" + brand.HealthZone + "^"

func hideHealth(l *LogConfig) {
	l.HealthLogged = false
	l.Ignored = slices.DeleteFunc(sorted(l.Ignored), func(s string) bool { return s == healthIgnore })
	if len(l.Ignored) == 0 {
		l.IgnoredEnabled = false
	}
}
func showHealth(l LogConfig) LogConfig {
	if len(l.Ignored) == 0 || l.IgnoredEnabled {
		l.Ignored, l.IgnoredEnabled = append(slices.Clone(l.Ignored), healthIgnore), true
	}
	return l
}

func normLogging(v *Logging) error {
	hideHealth(&v.QueryLog.LogConfig)
	hideHealth(&v.Stats)
	if v.QueryLog.Interval < 0 || v.Stats.Interval < 0 {
		return errors.New("retention must not be negative")
	}
	return nil
}

func readLogging(ctx context.Context, c *Client) (any, error) {
	var v Logging
	if err := c.Do(ctx, "GET", "/querylog/config", nil, &v.QueryLog); err != nil {
		return nil, err
	}
	if err := c.Do(ctx, "GET", "/stats/config", nil, &v.Stats); err != nil {
		return nil, err
	}
	counted := func(l LogConfig) bool {
		return !slices.Contains(l.Ignored, healthIgnore) && (l.IgnoredEnabled || len(l.Ignored) == 0)
	}
	q, s := counted(v.QueryLog.LogConfig), counted(v.Stats)
	_ = normLogging(&v)
	v.QueryLog.HealthLogged, v.Stats.HealthLogged = q, s
	return v, nil
}

func applyLogging(ctx context.Context, c *Client, _, want json.RawMessage) error {
	v, err := parse[Logging](want)
	if err != nil {
		return err
	}
	v.QueryLog.HealthLogged, v.Stats.HealthLogged = false, false
	v.QueryLog.LogConfig, v.Stats = showHealth(v.QueryLog.LogConfig), showHealth(v.Stats)
	return errors.Join(c.Do(ctx, "PUT", "/querylog/config/update", v.QueryLog, nil), c.Do(ctx, "PUT", "/stats/config/update", v.Stats, nil))
}

func getProtection(ctx context.Context, c *Client) (p Protection, err error) {
	s, err := c.Status(ctx)
	// A timed pause started on a node is temporary, so it is not a configuration change.
	return Protection{s.ProtectionEnabled || s.ProtectionDuration > 0}, err
}

func ok[T any](*T) error { return nil }

// Sections lists everything that is synchronized, in the order it is applied.
var Sections = []Section{
	{"upstreams", "Upstream servers", readNorm(getDNS[Upstreams], normUp), dnsApply, norm(normPortableUp)},
	{"dns", "DNS policy", readNorm(getDNS[DNSPolicy], normPolicy), dnsApply, norm(normPolicy)},
	{"cache", "DNS cache", readNorm(getDNS[Cache], normCache), dnsApply, norm(normCache)},
	{"access", "Access control", readNorm(func(ctx context.Context, c *Client) (v Access, err error) {
		err = c.Do(ctx, "GET", "/access/list", nil, &v)
		return
	}, normAccess), func(ctx context.Context, c *Client, _, want json.RawMessage) error {
		return c.Do(ctx, "POST", "/access/set", want, nil)
	}, norm(normAccess)},
	{"filtering", "Filtering engine", readNorm(func(ctx context.Context, c *Client) (Filtering, error) {
		f, err := c.Filters(ctx)
		return Filtering{f.Enabled, f.Interval}, err
	}, ok[Filtering]), func(ctx context.Context, c *Client, _, want json.RawMessage) error {
		return c.Do(ctx, "POST", "/filtering/config", want, nil)
	}, norm(func(f *Filtering) error {
		if f.Interval < 0 || f.Interval > 8760 {
			return errors.New("the update interval must be between 0 and 8760 hours")
		}
		return nil
	})},
	{"allowlists", "Allowlists", readLists(true), applyLists(true), norm(normLists)},
	{"blocklists", "Blocklists", readLists(false), applyLists(false), norm(normLists)},
	{"rules", "Custom rules", readNorm(func(ctx context.Context, c *Client) ([]string, error) {
		f, err := c.Filters(ctx)
		return f.UserRules, err
	}, normRules), func(ctx context.Context, c *Client, _, want json.RawMessage) error {
		return c.Do(ctx, "POST", "/filtering/set_rules", map[string]any{"rules": want}, nil)
	}, norm(normRules)},
	{"rewrites", "DNS rewrites", readNorm(getRewrites, normRewrites), applyRewrites, norm(normRewrites)},
	{"safety", "Safe browsing and search", readNorm(getSafety, ok[Safety]), applySafety, norm(ok[Safety])},
	{"services", "Blocked services", readNorm(func(ctx context.Context, c *Client) (v Services, err error) {
		err = c.Do(ctx, "GET", "/blocked_services/get", nil, &v)
		return
	}, normServices), func(ctx context.Context, c *Client, _, want json.RawMessage) error {
		return c.Do(ctx, "PUT", "/blocked_services/update", want, nil)
	}, norm(normServices)},
	{"clients", "Client policies", readNorm(getClients, normClients), applyClients, norm(normClients)},
	{"logging", "Query log and statistics", readLogging, applyLogging, norm(normLogging)},
	{"protection", "Protection", readNorm(getProtection, ok[Protection]), func(ctx context.Context, c *Client, _, want json.RawMessage) error {
		return c.Do(ctx, "POST", "/protection", want, nil)
	}, norm(ok[Protection])},
}

func Find(key string) *Section {
	for i := range Sections {
		if Sections[i].Key == key {
			return &Sections[i]
		}
	}
	return nil
}

// ReadAll returns every section in canonical form.
func ReadAll(ctx context.Context, c *Client) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for _, s := range Sections {
		v, err := s.Read(ctx, c)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", strings.ToLower(s.Title), err)
		}
		out[s.Key] = Canon(v)
	}
	return out, nil
}

// Capability documents how one AdGuard Home setting is handled.
type Capability struct {
	Setting string `json:"setting"`
	Section string `json:"section"`
	Read    string `json:"read"`
	Write   string `json:"write"`
	Restart bool   `json:"restart"`
	Scope   string `json:"scope"` // cluster, node, unsupported
	Notes   string `json:"notes,omitempty"`
}

// Capabilities is the audited matrix for the AdGuard Home v1.0.3 API.
var Capabilities = []Capability{
	{"Upstream, bootstrap, fallback and private reverse-DNS servers", "upstreams", "GET /dns_info", "POST /dns_config", false, "cluster", ""},
	{"Upstream mode and timeout", "upstreams", "GET /dns_info", "POST /dns_config", false, "cluster", "upstream_timeout from 0.107.57"},
	{"Upstream file", "", "GET /dns_info", "configuration file", true, "node", "Refers to a local path"},
	{"Rate limits, blocking mode, EDNS client subnet, DNSSEC, IPv6", "dns", "GET /dns_info", "POST /dns_config", false, "cluster", ""},
	{"DNS cache size, TTLs and optimistic caching", "cache", "GET /dns_info", "POST /dns_config", false, "cluster", "cache_enabled from 0.107.64"},
	{"Allowed and disallowed clients, blocked hosts", "access", "GET /access/list", "POST /access/set", false, "cluster", ""},
	{"Filtering switch and update interval", "filtering", "GET /filtering/status", "POST /filtering/config", false, "cluster", "Free-form intervals from 0.107.78"},
	{"Blocklists and allowlists by web address", "blocklists, allowlists", "GET /filtering/status", "POST /filtering/add_url, set_url, remove_url", false, "cluster", "Numeric list identifiers differ per node and are ignored"},
	{"Lists loaded from local files", "", "GET /filtering/status", "POST /filtering/add_url", false, "node", "Left untouched on each node"},
	{"Custom filtering rules", "rules", "GET /filtering/status", "POST /filtering/set_rules", false, "cluster", ""},
	{"DNS rewrites (local A, AAAA and CNAME records)", "rewrites", "GET /rewrite/list, /rewrite/settings", "POST /rewrite/add, delete; PUT /rewrite/update, /rewrite/settings/update", false, "cluster", "Per-record and global switches from 0.107.68"},
	{"Safe browsing and parental control", "safety", "GET /safebrowsing/status, /parental/status", "PUT /safebrowsing, /parental", false, "cluster", "Before 1.0.1 the enable and disable calls are used instead"},
	{"Safe search", "safety", "GET /safesearch/status", "PUT /safesearch/settings", false, "cluster", ""},
	{"Blocked services and schedule", "services", "GET /blocked_services/get", "PUT /blocked_services/update", false, "cluster", ""},
	{"Persistent clients and their policies", "clients", "GET /clients", "POST /clients/add, update, delete", false, "cluster", "Discovered clients are per node and never copied"},
	{"Query log and statistics settings", "logging", "GET /querylog/config, /stats/config", "PUT /querylog/config/update, /stats/config/update", false, "cluster", "The health-check domain is always excluded"},
	{"Protection switch", "protection", "GET /status", "POST /protection", false, "cluster", "A timed pause is treated as temporary and local"},
	{"Encryption certificates, server name and ports", "", "GET /tls/status", "POST /tls/configure", false, "node", "Contains private keys and local paths"},
	{"DHCP server", "", "GET /dhcp/status", "POST /dhcp/set_config", false, "node", "Two active DHCP servers with the same range would conflict"},
	{"Listening addresses and ports", "", "GET /status", "configuration file", true, "node", ""},
	{"Admin users and password", "", "configuration file", "configuration file", true, "node", "Passwords are never shared between nodes"},
	{"UI language and theme", "", "GET /profile", "PUT /profile/update", false, "node", "Personal preference"},
	{"Query log and statistics contents", "", "GET /querylog, /stats", "none", false, "node", "Combined for display, never copied"},
	{"DNS64, bogus NXDOMAIN, ipset, HTTP/3, DNSCrypt, session length", "", "configuration file", "configuration file", true, "unsupported", "No API; edit AdGuardHome.yaml on each node"},
}
