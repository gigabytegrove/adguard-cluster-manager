// Package platform hides operating system differences behind small functions.
package platform

import (
	"bytes"
	"context"
 "encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
)

type Paths struct{ Config, Data, Run, Log string }

func (p Paths) Raft() string    { return filepath.Join(p.Data, "raft") }
func (p Paths) DB() string      { return filepath.Join(p.Data, "local.db") }
func (p Paths) Backups() string { return filepath.Join(p.Data, "backups") }
func (p Paths) VIP() string     { return filepath.Join(p.Data, "vrrp") }

// DefaultPaths honours AGCM_HOME so that tests can run isolated nodes.
func DefaultPaths() Paths {
	if h := os.Getenv("AGCM_HOME"); h != "" {
		return Paths{filepath.Join(h, "etc"), filepath.Join(h, "data"), filepath.Join(h, "run"), filepath.Join(h, "log")}
	}
	return osPaths()
}

// Run executes a fixed program without a shell. Arguments are never interpreted.
func Run(ctx context.Context, name string, args ...string) (string, error) {
	return RunEnv(ctx, nil, name, args...)
}

func RunEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Env = append(os.Environ(), append([]string{"LC_ALL=C"}, env...)...)
	c.WaitDelay = 5 * time.Second
	hide(c)
	var b bytes.Buffer
	c.Stdout, c.Stderr = &b, &b
	err := c.Run()
	out := strings.TrimSpace(secret.RedactText(b.String()))
	if err != nil {
		tail := out
		if len(tail) > 1500 {
			tail = "…" + tail[len(tail)-1500:]
		}
		return out, fmt.Errorf("%s failed: %w: %s", filepath.Base(name), err, tail)
	}
	return out, nil
}

type ServiceStatus struct {
	Name    string `json:"name"`
	Present bool   `json:"present"`
	Active  bool   `json:"active"`
	State   string `json:"state"`
	Since   string `json:"since,omitempty"`
}

var ErrNoServiceManager = errors.New("no supported service manager was found on this system")

// LocalIPs lists usable addresses with their interface names.
type IfaceAddr struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
	Prefix    string `json:"prefix"`
	MAC       string `json:"mac"`
	Up        bool   `json:"up"`
 Kind string `json:"kind,omitempty"`
 Parent string `json:"parent,omitempty"`
 VLAN int `json:"vlan,omitempty"`
 Managed bool `json:"managed,omitempty"`
}

func Addresses() []IfaceAddr {
	out := []IfaceAddr{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		before:=len(out)
 as, _ := i.Addrs()
		for _, a := range as {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.IsLinkLocalUnicast() {
				continue
			}
			ones, _ := n.Mask.Size()
			out = append(out, IfaceAddr{Interface:i.Name, Address:n.IP.String(), Prefix:fmt.Sprintf("%s/%d", n.IP, ones), MAC:i.HardwareAddr.String(), Up:i.Flags&net.FlagUp != 0})
		}
 if before==len(out){out=append(out,IfaceAddr{Interface:i.Name,MAC:i.HardwareAddr.String(),Up:i.Flags&net.FlagUp!=0})}
 }
 return out
}

// PrimaryIP guesses the address other machines use to reach this one.
func PrimaryIP() string {
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil { // no packet is sent
		defer c.Close()
		if a := c.LocalAddr().(*net.UDPAddr).IP; !a.IsLoopback() && !a.IsUnspecified() {
			return a.String()
		}
	}
	for _, a := range Addresses() {
		if a.Address!="" && a.Up && !strings.HasPrefix(a.Interface, "docker") && !strings.HasPrefix(a.Interface, "veth") && net.ParseIP(a.Address).To4() != nil {
			return a.Address
		}
	}
	return "127.0.0.1"
}

// PortBusy tries to bind the port and reports the owner when it is taken.
func PortBusy(host string, port int) (bool, string) {
	addr := net.JoinHostPort(host, fmt.Sprint(port))
	busy := false
	if l, err := net.Listen("tcp", addr); err != nil {
		busy = !errors.Is(err, os.ErrPermission)
	} else {
		l.Close()
	}
	if p, err := net.ListenPacket("udp", addr); err != nil {
		busy = busy || !errors.Is(err, os.ErrPermission)
	} else {
		p.Close()
	}
	if !busy {
		return false, ""
	}
	return true, portOwner(port)
}

var Downloader = &http.Client{Timeout: 15 * time.Minute, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: 60 * time.Second}}

// Download saves an HTTPS resource. Redirects to plain HTTP are refused.
func Download(ctx context.Context, url, dst string, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", brand.Slug+"/"+brand.Version)
	res, err := Downloader.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("download %s: server answered %s", url, res.Status)
	}
	if res.Request.URL.Scheme != "https" && os.Getenv("AGCM_ALLOW_HTTP_DOWNLOADS") != "test-only" {
		return errors.New("refusing a download over an unencrypted connection")
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(res.Body, limit+1))
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && n > limit {
		err = errors.New("download is larger than expected")
	}
	if err == nil && res.ContentLength > 0 && n != res.ContentLength {
		err = errors.New("download was interrupted")
	}
	return err
}

func Fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	f, err := os.CreateTemp("", "agcm-*")
	if err != nil {
		return nil, err
	}
	f.Close()
	defer os.Remove(f.Name())
	if err = Download(ctx, url, f.Name(), limit); err != nil {
		return nil, err
	}
	return os.ReadFile(f.Name())
}

// Arch returns the architecture name used in release files, including the ARM level.
func Arch() string {
	if runtime.GOARCH == "arm" {
		return "armv" + ArmLevel()
	}
	return runtime.GOARCH
}

func Which(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
		for _, d := range []string{"/usr/sbin", "/sbin", "/usr/local/sbin", "/usr/bin", "/usr/local/bin"} {
			if p := filepath.Join(d, n); runtime.GOOS != "windows" {
				if s, err := os.Stat(p); err == nil && s.Mode()&0o111 != 0 {
					return p
				}
			}
		}
	}
	return ""
}

// DescribeInterfaces enriches inventory without making address checks depend on iproute2.
func DescribeInterfaces(ctx context.Context, addrs []IfaceAddr) []IfaceAddr {
 if runtime.GOOS!="linux" {return addrs}
 out,err:=Run(ctx,"ip","-j","-d","link","show");if err!=nil{return addrs}
 var links []struct{
  Name string `json:"ifname"`; Index int `json:"ifindex"`; Parent string `json:"link"`; ParentIndex int `json:"link_index"`; Alias string `json:"ifalias"`
  Info struct{Kind string `json:"info_kind"`; Data struct{ID int `json:"id"`} `json:"info_data"`} `json:"linkinfo"`
 }
 if json.Unmarshal([]byte(out),&links)!=nil{return addrs}
 names:=map[int]string{};for _,l:=range links{names[l.Index]=l.Name}
 for i:=range addrs{for _,l:=range links{if l.Name==addrs[i].Interface{
  addrs[i].Kind=l.Info.Kind;addrs[i].Parent=l.Parent
  if l.Parent==""&&l.ParentIndex!=0{addrs[i].Parent=names[l.ParentIndex]}
  if l.Info.Kind=="vlan"{addrs[i].VLAN=l.Info.Data.ID}
  addrs[i].Managed=strings.HasPrefix(l.Alias,"agcm:")
 }}}
 return addrs
}
