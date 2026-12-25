// Package security holds list presets and local, explainable DNS heuristics.
// Nothing in this package contacts an external service.
package security

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
	"golang.org/x/net/publicsuffix"
)

type Preset struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Category string `json:"category"` // ads, malware, phishing, iot, bypass, abuse
	Impact   string `json:"impact"`   // low, medium, high
	About    string `json:"about"`
	License  string `json:"license"`
	Homepage string `json:"homepage"`
}

func reg(n int) string {
	return fmt.Sprintf("https://adguardteam.github.io/HostlistsRegistry/assets/filter_%d.txt", n)
}

const hz, gpl = "https://github.com/hagezi/dns-blocklists", "GPL-3.0"

// Presets use the copies published by the AdGuard hostlist registry.
var Presets = []Preset{
	{"adguard", "AdGuard DNS filter", reg(1), "ads", "low", "General ad and tracker blocking maintained by AdGuard.", gpl, "https://github.com/AdguardTeam/AdGuardSDNSFilter"},
	{"hagezi-normal", "HaGeZi Multi Normal", reg(34), "ads", "low", "Ads, tracking, metrics and some threats, tuned to avoid breakage.", gpl, hz},
	{"hagezi-pro", "HaGeZi Multi Pro", reg(48), "ads", "low", "Broader coverage. Recommended by its author for most homes.", gpl, hz},
	{"hagezi-proplus", "HaGeZi Multi Pro++", reg(51), "ads", "medium", "Aggressive. Some apps and sites will need allowlist entries.", gpl, hz},
	{"hagezi-ultimate", "HaGeZi Multi Ultimate", reg(49), "ads", "high", "Very aggressive. Expect broken features; an administrator must be available to fix them.", gpl, hz},
	{"oisd-small", "OISD Small", reg(5), "ads", "low", "Compact list for devices with little memory.", gpl, "https://oisd.nl"},
	{"hagezi-tif", "HaGeZi Threat Intelligence Feeds", reg(44), "malware", "low", "Malware, scam, phishing and command-and-control domains. Large: needs roughly 150 MB of extra memory.", gpl, hz},
	{"urlhaus", "Malicious URL Blocklist (URLhaus)", reg(11), "malware", "low", "Domains that recently delivered malware.", "CC0-1.0", "https://gitlab.com/malware-filter/urlhaus-filter"},
	{"phishing-army", "Phishing Army", reg(18), "phishing", "low", "Phishing domains collected from several reporting projects.", "CC-BY-NC-4.0", "https://phishing.army"},
	{"phish-tank", "PhishTank and OpenPhish", reg(30), "phishing", "low", "Active phishing sites.", "CC-BY-SA-4.0", "https://gitlab.com/malware-filter/phishing-filter"},
	{"scam", "Scam Blocklist by DurableNapkin", reg(10), "phishing", "low", "Fraudulent shops and scams.", "MIT", "https://github.com/durablenapkin/scamblocklist"},
	{"hagezi-badware", "HaGeZi Badware Hoster", reg(55), "malware", "medium", "Free hosting services often abused by attackers. Also blocks their legitimate users.", gpl, hz},
	{"hagezi-dyndns", "HaGeZi Dynamic DNS", reg(54), "abuse", "medium", "Dynamic DNS services used by malware, and by many home servers.", gpl, hz},
	{"hagezi-tlds", "HaGeZi Most Abused TLDs", reg(56), "abuse", "high", "Blocks whole top-level domains. Legitimate sites on them stop working.", gpl, hz},
	{"hagezi-bypass", "HaGeZi Encrypted DNS, VPN, Tor and Proxy Bypass", reg(52), "bypass", "high", "Stops devices from avoiding your DNS. Also breaks VPN apps and some browsers' secure DNS.", gpl, hz},
	{"hagezi-samsung", "HaGeZi Samsung tracker", reg(61), "iot", "low", "Device telemetry from Samsung phones and TVs.", gpl, hz},
	{"hagezi-apple", "HaGeZi Apple tracker", reg(67), "iot", "medium", "Apple device telemetry.", gpl, hz},
	{"hagezi-windows", "HaGeZi Windows and Office tracker", reg(63), "iot", "medium", "Microsoft telemetry.", gpl, hz},
	{"hagezi-xiaomi", "HaGeZi Xiaomi tracker", reg(60), "iot", "low", "Xiaomi device telemetry.", gpl, hz},
	{"hagezi-lg", "HaGeZi LG webOS tracker", reg(72), "iot", "medium", "LG TV telemetry and ads.", gpl, hz},
	{"smart-tv", "Smart-TV Blocklist", reg(7), "iot", "medium", "Telemetry from several TV brands. Some streaming features may stop.", "MIT", "https://github.com/Perflyst/PiHoleBlocklist"},
	{"pushnotify", "Anti Push Notifications", reg(39), "ads", "medium", "Website push-notification providers.", "Dandelicence 1.4", "https://github.com/DandelionSprout/adfilt"},
}

var byURL = func() map[string]Preset {
	m := map[string]Preset{}
	for _, p := range Presets {
		m[p.URL] = p
	}
	return m
}()

// Category classifies a blocked query from the reason and list that blocked it.
func Category(reason, listURL string, custom bool) string {
	switch reason {
	case "FilteredSafeBrowsing":
		return "malware"
	case "FilteredParental":
		return "adult"
	case "FilteredBlockedService":
		return "service"
	case "FilteredSafeSearch":
		return "safesearch"
	}
	if custom {
		return "custom"
	}
	if p, ok := byURL[listURL]; ok {
		return p.Category
	}
	l := strings.ToLower(listURL)
	for _, w := range []string{"malware", "threat", "tif", "urlhaus"} {
		if strings.Contains(l, w) {
			return "malware"
		}
	}
	if strings.Contains(l, "phish") || strings.Contains(l, "scam") {
		return "phishing"
	}
	return "ads"
}

func Threat(category string) bool { return category == "malware" || category == "phishing" }

// bypass lists names that public encrypted-DNS services use.
var bypass = map[string]string{
	"dns.google": "Google", "dns.google.com": "Google", "cloudflare-dns.com": "Cloudflare", "mozilla.cloudflare-dns.com": "Cloudflare (Firefox)", "chrome.cloudflare-dns.com": "Cloudflare (Chrome)",
	"one.one.one.one": "Cloudflare", "security.cloudflare-dns.com": "Cloudflare", "family.cloudflare-dns.com": "Cloudflare", "dns.quad9.net": "Quad9", "dns9.quad9.net": "Quad9", "dns10.quad9.net": "Quad9",
	"doh.opendns.com": "OpenDNS", "dns.opendns.com": "OpenDNS", "doh.familyshield.opendns.com": "OpenDNS", "dns.adguard-dns.com": "AdGuard DNS", "unfiltered.adguard-dns.com": "AdGuard DNS", "family.adguard-dns.com": "AdGuard DNS",
	"dns.nextdns.io": "NextDNS", "firefox.dns.nextdns.io": "NextDNS (Firefox)", "doh.cleanbrowsing.org": "CleanBrowsing", "dns.mullvad.net": "Mullvad", "doh.dns.apple.com": "Apple", "dns.controld.com": "Control D", "freedns.controld.com": "Control D",
	"doh.xfinity.com": "Xfinity", "dns.alidns.com": "AliDNS", "doh.pub": "DNSPod", "mask.icloud.com": "iCloud Private Relay", "mask-h2.icloud.com": "iCloud Private Relay",
}

type Limits struct {
	Tunnel       bool
	UniqueLabels int
	LabelLength  int
	Bypass       bool
}

type window struct {
	start  time.Time
	labels map[string]struct{}
	chars  int
	ent    float64
	n      int
	txt    int
}

// Detector keeps bounded per-client windows in memory.
type Detector struct {
	mu   sync.Mutex
	win  map[string]*window
	sent map[string]time.Time
}

func NewDetector() *Detector {
	return &Detector{win: map[string]*window{}, sent: map[string]time.Time{}}
}

func Entropy(s string) float64 {
	if s == "" {
		return 0
	}
	c := map[rune]int{}
	for _, r := range s {
		c[r]++
	}
	e, n := 0.0, float64(len([]rune(s)))
	for _, x := range c {
		p := float64(x) / n
		e -= p * math.Log2(p)
	}
	return e
}

const maxWindows = 5000

// Inspect returns events for suspicious patterns. One finding is reported per
// client and domain per hour.
func (d *Detector) Inspect(q store.Query, l Limits) []store.Event {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.UnixMilli(q.TS)
	var out []store.Event
	who := q.Client
	if q.ClientName != "" {
		who = q.ClientName + " (" + q.Client + ")"
	}
	emit := func(key, kind, sev, title, detail string) {
		if t, ok := d.sent[key]; ok && now.Sub(t) < time.Hour {
			return
		}
		if len(d.sent) > maxWindows {
			d.sent = map[string]time.Time{}
		}
		d.sent[key] = now
		out = append(out, store.Event{Kind: kind, Class: "security", Severity: sev, Title: title, Detail: detail, Subject: q.Client, TS: q.TS})
	}
	if q.Decision == "blocked" && Threat(q.Category) {
		emit("t|"+q.Client+"|"+q.Domain, "security.threat", "warning", who+" tried to reach a listed "+q.Category+" domain", q.Domain+" was blocked by "+q.List+".")
	}
	if l.Bypass {
		if p, ok := bypass[q.Domain]; ok {
			emit("b|"+q.Client+"|"+p, "security.bypass", "info", who+" looked up an encrypted DNS service", q.Domain+" belongs to "+p+". The device may send some lookups around this cluster. The lookup was "+q.Decision+".")
		}
	}
	if !l.Tunnel || q.Decision == "blocked" {
		return out
	}
	base, err := publicsuffix.EffectiveTLDPlusOne(q.Domain)
	if err != nil || len(q.Domain) <= len(base) {
		return out
	}
	sub := strings.TrimSuffix(q.Domain[:len(q.Domain)-len(base)], ".")
	k := q.Client + "|" + base
	w := d.win[k]
	if w == nil || now.Sub(w.start) > 5*time.Minute {
		if len(d.win) >= maxWindows {
			for x, y := range d.win {
				if now.Sub(y.start) > 5*time.Minute {
					delete(d.win, x)
				}
			}
			if len(d.win) >= maxWindows {
				return out
			}
		}
		w = &window{start: now, labels: map[string]struct{}{}}
		d.win[k] = w
	}
	if _, seen := w.labels[sub]; seen || len(w.labels) > 4096 {
		return out
	}
	w.labels[sub] = struct{}{}
	w.n++
	w.chars += len(sub)
	w.ent += Entropy(sub)
	if q.Type == "TXT" || q.Type == "NULL" || q.Type == "CNAME" {
		w.txt++
	}
	avg, ent := float64(w.chars)/float64(w.n), w.ent/float64(w.n)
	if w.n >= l.UniqueLabels && avg >= float64(l.LabelLength) && ent >= 3.3 {
		sev := "warning"
		if w.txt*2 > w.n {
			sev = "critical"
		}
		emit("u|"+k, "security.tunnel", sev, "Possible DNS tunnel from "+who, fmt.Sprintf("%d different names under %s in five minutes, averaging %.0f characters with entropy %.1f. %d used data-carrying record types. Content networks and security tools can look similar.", w.n, base, avg, ent, w.txt))
	}
	return out
}
