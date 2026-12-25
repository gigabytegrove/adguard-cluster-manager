package agh

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

func freePort() int {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// startReal runs an official AdGuard Home binary named by AGH_BIN.
func startReal(t *testing.T) *Client {
	bin := os.Getenv("AGH_BIN")
	if bin == "" {
		t.Skip("AGH_BIN is not set")
	}
	dir, web, dns := t.TempDir(), freePort(), freePort()
	cmd := exec.Command(bin, "-w", dir, "--web-addr", fmt.Sprintf("127.0.0.1:%d", web), "--no-check-update")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	c := New(fmt.Sprintf("http://127.0.0.1:%d", web), "", "")
	for i := 0; ; i++ {
		err := c.Do(context.Background(), "POST", "/install/configure", map[string]any{"web": map[string]any{"ip": "127.0.0.1", "port": web},
			"dns": map[string]any{"ip": "127.0.0.1", "port": dns}, "username": "admin", "password": "correct-horse-9"}, nil)
		if err == nil {
			break
		}
		if i > 50 {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(time.Second)
	c.User, c.Pass = "admin", "correct-horse-9"
	return c
}

// TestEverySectionRoundTrips writes each section to a real server and reads it back.
func TestEverySectionRoundTrips(t *testing.T) {
	c := startReal(t)
	ctx := context.Background()
	lists := http.NewServeMux()
	lists.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "||%s.example^\n", r.URL.Path[1:]) })
	srv := httptest.NewServer(lists)
	defer srv.Close()

	steps := map[string][]string{
		"upstreams": {`{"upstream_dns":["127.0.0.1:5335","[/lan/]192.168.1.1"],"bootstrap_dns":["127.0.0.1:5335"],"fallback_dns":[],"upstream_mode":"parallel","upstream_timeout":7,"use_private_ptr_resolvers":true,"local_ptr_upstreams":["192.168.1.1"],"resolve_clients":true}`},
		"dns": {`{"ratelimit":0,"ratelimit_subnet_len_ipv4":32,"ratelimit_subnet_len_ipv6":64,"ratelimit_whitelist":["10.0.0.1"],"blocking_mode":"custom_ip","blocking_ipv4":"10.9.9.9","blocking_ipv6":"fd00::9","blocked_response_ttl":30,"edns_cs_enabled":true,"edns_cs_use_custom":true,"edns_cs_custom_ip":"192.0.2.9","dnssec_enabled":true,"disable_ipv6":true}`,
			`{"ratelimit":50,"ratelimit_subnet_len_ipv4":24,"ratelimit_subnet_len_ipv6":56,"ratelimit_whitelist":[],"blocking_mode":"nxdomain","blocked_response_ttl":10,"edns_cs_enabled":false,"edns_cs_use_custom":false,"dnssec_enabled":false,"disable_ipv6":false}`},
		"cache":     {`{"cache_enabled":true,"cache_size":8388608,"cache_ttl_min":30,"cache_ttl_max":3600,"cache_optimistic":true}`, `{"cache_enabled":false,"cache_size":0,"cache_ttl_min":0,"cache_ttl_max":0,"cache_optimistic":false}`},
		"access":    {`{"allowed_clients":[],"disallowed_clients":["10.1.0.0/16","bad-client"],"blocked_hosts":["version.bind","example.org"]}`, `{"allowed_clients":[],"disallowed_clients":[],"blocked_hosts":[]}`},
		"filtering": {`{"enabled":true,"interval":72}`, `{"enabled":true,"interval":0}`},
		"blocklists": {fmt.Sprintf(`[{"name":"One","url":"%s/one","enabled":true},{"name":"Two","url":"%s/two","enabled":false}]`, srv.URL, srv.URL),
			fmt.Sprintf(`[{"name":"Two renamed","url":"%s/two","enabled":true}]`, srv.URL), `[]`},
		"allowlists": {fmt.Sprintf(`[{"name":"Allow","url":"%s/allow","enabled":true}]`, srv.URL), `[]`},
		"rules":      {`["||ads.example^","","! comment","@@||ok.example^"]`, `[]`},
		"rewrites": {`{"enabled":true,"items":[{"domain":"nas.lan","answer":"192.168.0.10","enabled":true},{"domain":"*.dev.lan","answer":"nas.lan","enabled":true}]}`,
			`{"enabled":true,"items":[{"domain":"nas.lan","answer":"192.168.0.10","enabled":false},{"domain":"nas.lan","answer":"fd00::10","enabled":true}]}`, `{"enabled":false,"items":[]}`},
		"safety":   {`{"safebrowsing":true,"parental":true,"safesearch":{"enabled":true,"bing":false,"duckduckgo":true,"ecosia":true,"google":true,"pixabay":true,"yandex":true,"youtube":false}}`, `{"safebrowsing":false,"parental":false,"safesearch":{"enabled":false,"bing":true,"duckduckgo":true,"ecosia":true,"google":true,"pixabay":true,"yandex":true,"youtube":true}}`},
		"services": {`{"schedule":{"time_zone":"America/New_York","mon":{"start":28800000,"end":61200000}},"ids":["tiktok","youtube"]}`, `{"schedule":{"time_zone":"UTC"},"ids":[]}`},
		"clients": {`[{"name":"Laptop","ids":["10.0.0.5"],"tags":["device_laptop"],"upstreams":[],"use_global_settings":false,"filtering_enabled":true,"parental_enabled":false,"safebrowsing_enabled":true,"safe_search":{"enabled":true,"bing":true,"duckduckgo":true,"ecosia":true,"google":true,"pixabay":true,"yandex":true,"youtube":true},"use_global_blocked_services":false,"blocked_services":["tiktok"],"blocked_services_schedule":{"time_zone":"UTC"},"ignore_querylog":false,"ignore_statistics":true,"upstreams_cache_enabled":false,"upstreams_cache_size":0},{"name":"TV","ids":["10.0.0.6"],"tags":[],"upstreams":[],"use_global_settings":true,"use_global_blocked_services":true,"blocked_services":[],"blocked_services_schedule":{"time_zone":"UTC"}}]`,
			// the two clients swap identifiers, which AdGuard Home rejects as a plain update
			`[{"name":"Laptop","ids":["10.0.0.6"],"use_global_settings":true,"use_global_blocked_services":true},{"name":"TV","ids":["10.0.0.5"],"use_global_settings":true,"use_global_blocked_services":true}]`, `[]`},
		"logging":    {`{"querylog":{"enabled":true,"interval":86400000,"ignored":["||x.lan^"],"ignored_enabled":true,"anonymize_client_ip":true},"stats":{"enabled":true,"interval":604800000,"ignored":[],"ignored_enabled":false}}`},
		"protection": {`{"enabled":false}`, `{"enabled":true}`},
	}
	for _, s := range Sections {
		if len(steps[s.Key]) == 0 {
			t.Errorf("section %s is not tested", s.Key)
		}
		for i, raw := range steps[s.Key] {
			cur, err := s.Read(ctx, c)
			if err != nil {
				t.Fatalf("%s read: %v", s.Key, err)
			}
			want, err := s.Normalize(json.RawMessage(raw))
			if err != nil {
				t.Fatalf("%s normalize: %v", s.Key, err)
			}
			if err = s.Apply(ctx, c, Canon(cur), Canon(want)); err != nil {
				t.Errorf("%s step %d apply: %v", s.Key, i, err)
				continue
			}
			got, err := s.Read(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			if string(Canon(got)) != string(Canon(want)) {
				t.Errorf("%s step %d\n got %s\nwant %s", s.Key, i, Canon(got), Canon(want))
			}
		}
	}
}

func TestVersionCompare(t *testing.T) {
	for _, x := range []struct {
		a, b string
		w    bool
	}{{"v1.0.3", "1.0.1", true}, {"v0.107.79", "1.0.1", false}, {"0.107.72", "0.107.72", true}, {"v1.0.0-b.2", "1.0.1", false}, {"1.0.0-rc.1", "1.0.0", false}, {"1.0.0", "1.0.0-rc.1", true}, {"1.0.0-rc.2", "1.0.0-rc.1", true}} {
		if AtLeast(x.a, x.b) != x.w {
			t.Error(x)
		}
	}
}
