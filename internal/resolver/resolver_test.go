package resolver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/nodecfg"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
)

func TestZoneRejectsConfigurationSyntax(t *testing.T) {
	for _, s := range []string{"", ".", "$(id)", "a b", "x;y", "-c", `a"b`, "a\nserver:", "{x}", "a..b"} {
		if z, err := zone(s); err == nil {
			t.Errorf("%q accepted as %q", s, z)
		}
	}
	for s, w := range map[string]string{"Home.ARPA": "home.arpa.", "1.168.192.in-addr.arpa.": "1.168.192.in-addr.arpa.", "_sip._tcp.lan": "_sip._tcp.lan."} {
		if z, err := zone(s); err != nil || z != w {
			t.Errorf("%q: %q %v", s, z, err)
		}
	}
}

func TestServerFormats(t *testing.T) {
	for _, c := range []struct {
		in   string
		tls  bool
		want string
	}{{"192.0.2.1", false, "192.0.2.1"}, {"192.0.2.1@5353", false, "192.0.2.1@5353"}, {"192.0.2.1#dns.example", true, "192.0.2.1@853#dns.example"}, {"192.0.2.1", true, ""}, {"example.com", false, ""}, {"192.0.2.1@99999", false, ""}} {
		got, err := server(c.in, c.tls)
		if (err != nil) != (c.want == "") || got != c.want {
			t.Errorf("%q: %q %v", c.in, got, err)
		}
	}
}

func TestRenderedDefaultsAreSafe(t *testing.T) {
	m := &Manager{Cfg: &nodecfg.Config{Resolver: nodecfg.Resolver{Addr: "127.0.0.1:5335"}}, Paths: platform.Paths{Data: "/d", Run: "/r"}, Mem: 1 << 30}
	v, err := Normalize(json.RawMessage(`{"dnssec":true,"qnameMinimization":true,"rebindProtection":true,"privateDomains":[],"forwardZones":[],"localRecords":[],"forwardServers":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	c := m.Render(v.(Policy))
	for _, w := range []string{"interface: 127.0.0.1\n", "access-control: 0.0.0.0/0 refuse", "auto-trust-anchor-file:", "qname-minimisation: yes", "private-address: 192.168.0.0/16"} {
		if !strings.Contains(c, w) {
			t.Errorf("missing %q", w)
		}
	}
	if strings.Contains(c, "forward-addr") {
		t.Error("lookups are forwarded although that was not chosen")
	}
}


func TestMultipleForwardingProvidersOrderAndCustomTransport(t *testing.T){
 v,err:=Normalize(json.RawMessage(`{"forwardAll":true,"forwardTls":true,"forwardServers":["9.9.9.9@853#dns.quad9.net","1.1.1.1@853#one.one.one.one","192.0.2.1@8853#dns.example.net"]}`))
 if err!=nil{t.Fatal(err)}
 p:=v.(Policy)
 if len(p.ForwardServers)!=3||p.ForwardServers[0]!="9.9.9.9@853#dns.quad9.net"||p.ForwardServers[2]!="192.0.2.1@8853#dns.example.net"{t.Fatal(p.ForwardServers)}
 if _,err:=Normalize(json.RawMessage(`{"forwardAll":true,"forwardTls":false,"forwardServers":["192.0.2.1@853#dns.example.net"]}`));err==nil{t.Fatal("silently accepted mixed transport")}
}
