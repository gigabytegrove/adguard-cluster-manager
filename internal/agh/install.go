package agh

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"strconv"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/shirou/gopsutil/v4/process"
	"gopkg.in/yaml.v3"
)

const releaseBase = "https://static.adtidy.org/adguardhome/release/"

func base() string {
	if u := os.Getenv("AGCM_AGH_MIRROR"); u != "" { // offline mirror with the same file layout
		return strings.TrimRight(u, "/") + "/"
	}
	return releaseBase
}

// Found describes an AdGuard Home installation on this machine.
type Found struct {
	Present    bool     `json:"present"`
	Binary     string   `json:"binary"`
	WorkDir    string   `json:"workDir"`
	ConfigPath string   `json:"configPath"`
	Service    string   `json:"service"`
	Running    bool     `json:"running"`
	Container  bool     `json:"container"`
	URL        string   `json:"url"`
	DNSBind    []string `json:"dnsBind"`
	DNSPort    int      `json:"dnsPort"`
	Users      []string `json:"users"`
	Version    string   `json:"version"`
	Notes      []string `json:"notes"`
}

type fileConfig struct {
	HTTP struct {
		Address string `yaml:"address"`
	} `yaml:"http"`
	Users []struct {
		Name string `yaml:"name"`
	} `yaml:"users"`
	DNS struct {
		Bind []string `yaml:"bind_hosts"`
		Port int      `yaml:"port"`
	} `yaml:"dns"`
	Schema int `yaml:"schema_version"`
}

func readConfig(p string) (c fileConfig, err error) {
	b, err := os.ReadFile(p)
	if err == nil {
		err = yaml.Unmarshal(b, &c)
	}
	return
}

func fill(f *Found) {
	c, err := readConfig(f.ConfigPath)
	if err != nil {
		f.Notes = append(f.Notes, "The configuration file could not be read: "+err.Error())
		return
	}
	h, p, err := net.SplitHostPort(c.HTTP.Address)
	if err == nil {
		if ip := net.ParseIP(h); h == "" || ip != nil && ip.IsUnspecified() {
			h = "127.0.0.1"
		}
		f.URL = "http://" + net.JoinHostPort(h, p)
	}
	f.DNSBind, f.DNSPort = c.DNS.Bind, c.DNS.Port
	for _, u := range c.Users {
		f.Users = append(f.Users, u.Name)
	}
	if len(c.Users) == 0 {
		f.Notes = append(f.Notes, "AdGuard Home has no password. Anyone on the network can change it.")
	}
}

// Detect finds native and containerized installations without changing anything.
func Detect(ctx context.Context) Found {
	f := Found{}
	ps, _ := process.ProcessesWithContext(ctx)
	for _, p := range ps {
		n, _ := p.Name()
		if !strings.EqualFold(strings.TrimSuffix(n, ".exe"), "AdGuardHome") {
			continue
		}
		f.Present, f.Running = true, true
		f.Binary, _ = p.Exe()
		args, _ := p.CmdlineSlice()
		cwd, _ := p.Cwd()
		if cg, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", p.Pid)); err == nil && (strings.Contains(string(cg), "docker") || strings.Contains(string(cg), "libpod") || strings.Contains(string(cg), "containerd")) && !sameRoot(int(p.Pid)) {
			f.Container = true
		}
		for i, a := range args {
			v := ""
			if j := strings.IndexByte(a, '='); j > 0 {
				a, v = a[:j], a[j+1:]
			} else if i+1 < len(args) {
				v = args[i+1]
			}
			switch a {
			case "-w", "--work-dir":
				f.WorkDir = v
			case "-c", "--config":
				f.ConfigPath = v
			}
		}
		if f.WorkDir == "" {
			f.WorkDir = filepath.Dir(f.Binary)
		} else if !filepath.IsAbs(f.WorkDir) {
			f.WorkDir = filepath.Join(cwd, f.WorkDir)
		}
		break
	}
	if !f.Present {
		dirs := []string{"/opt/AdGuardHome", "/usr/local/AdGuardHome", "/usr/local/bin/AdGuardHome", "/root/AdGuardHome", "/var/snap/adguard-home/current"}
		if runtime.GOOS == "windows" {
			dirs = []string{InstallDir(), `C:\AdGuardHome`}
		}
		for _, d := range dirs {
			if _, err := os.Stat(filepath.Join(d, "AdGuardHome.yaml")); err == nil {
				f.Present, f.WorkDir = true, d
				f.Binary = filepath.Join(d, binName())
				break
			}
		}
	}
	if s := platform.Service(ctx, "AdGuardHome"); s.Present {
		f.Service = "AdGuardHome"
		f.Present = true
	} else if s := platform.Service(ctx, "snap.adguard-home.adguard-home"); s.Present {
		f.Service = "snap.adguard-home.adguard-home"
		f.Present = true
	}
	if !f.Present {
		return f
	}
	if f.ConfigPath == "" {
		f.ConfigPath = filepath.Join(f.WorkDir, "AdGuardHome.yaml")
	} else if !filepath.IsAbs(f.ConfigPath) {
		f.ConfigPath = filepath.Join(f.WorkDir, f.ConfigPath)
	}
	if f.Container {
		f.Notes = append(f.Notes, "This instance runs in a container. It can be synchronized through its web address, but its updates and service stay under the container's control.")
		f.Binary, f.ConfigPath, f.WorkDir = "", "", ""
		return f
	}
	fill(&f)
	if f.Binary != "" {
		if o, err := platform.Run(ctx, f.Binary, "--version"); err == nil {
			if i := strings.LastIndex(o, "v"); i >= 0 {
				f.Version = strings.Fields(o[i:])[0]
			}
		}
	}
	return f
}

// At inspects an installation in a directory chosen by the user.
func At(ctx context.Context, dir string) (Found, error) {
	f := Found{Present: true, WorkDir: filepath.Clean(dir), Binary: filepath.Join(dir, binName()), ConfigPath: filepath.Join(dir, "AdGuardHome.yaml")}
	if _, err := os.Stat(f.ConfigPath); err != nil {
		return f, fmt.Errorf("no AdGuardHome.yaml was found in %s", dir)
	}
	if platform.Service(ctx, "AdGuardHome").Present {
		f.Service = "AdGuardHome"
	}
	fill(&f)
	return f, nil
}

func binName() string {
	if runtime.GOOS == "windows" {
		return "AdGuardHome.exe"
	}
	return "AdGuardHome"
}

func InstallDir() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("ProgramFiles"), "AdGuardHome")
	}
	return "/opt/AdGuardHome"
}

type Release struct {
	Version string `json:"version"`
	URL     string `json:"announcement_url"`
}

// Latest reads the official release channel.
func Latest(ctx context.Context) (r Release, err error) {
	b, err := platform.Fetch(ctx, base()+"version.json", 1<<20)
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	return
}

// DownloadRelease fetches and verifies the official archive, then extracts it.
func DownloadRelease(ctx context.Context, dst string, log func(string)) (string, error) {
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	file := "AdGuardHome_" + runtime.GOOS + "_" + platform.Arch() + ext
	sums, err := platform.Fetch(ctx, base()+"checksums.txt", 1<<20)
	if err != nil {
		return "", fmt.Errorf("could not read the official checksums: %w", err)
	}
	want := ""
	for _, l := range strings.Split(string(sums), "\n") {
		if p := strings.Fields(l); len(p) == 2 && strings.TrimPrefix(p[1], "./") == file {
			want = p[0]
		}
	}
	if want == "" {
		return "", fmt.Errorf("AdGuard does not publish a build for %s %s", runtime.GOOS, platform.Arch())
	}
	arc := filepath.Join(dst, file)
	log("Downloading " + file + " from " + base())
	if err = platform.Download(ctx, base()+file, arc, 200<<20); err != nil {
		return "", err
	}
	b, err := os.ReadFile(arc)
	if err != nil {
		return "", err
	}
	if h := sha256.Sum256(b); !strings.EqualFold(hex.EncodeToString(h[:]), want) {
		return "", errors.New("the downloaded file does not match the official checksum; nothing was installed")
	}
	log("Checksum verified: " + want)
	out := filepath.Join(dst, "extracted")
	if ext == ".zip" {
		err = unzip(arc, out)
	} else {
		err = untar(arc, out)
	}
	if err != nil {
		return "", err
	}
	d := filepath.Join(out, "AdGuardHome")
	if _, err = os.Stat(filepath.Join(d, binName())); err != nil {
		return "", errors.New("the archive does not contain AdGuard Home")
	}
	return d, nil
}

func safeJoin(dir, name string) (string, error) {
	p := filepath.Join(dir, filepath.FromSlash(name))
	if p != dir && !strings.HasPrefix(p, dir+string(os.PathSeparator)) {
		return "", errors.New("the archive contains an unsafe path")
	}
	return p, nil
}

func save(p string, r io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(r, 400<<20))
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

func untar(arc, dir string) error {
	f, err := os.Open(arc)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		p, err := safeJoin(dir, h.Name)
		if err != nil {
			return err
		}
		if err = save(p, t, os.FileMode(h.Mode)&0o755); err != nil {
			return err
		}
	}
}

func unzip(arc, dir string) error {
	z, err := zip.OpenReader(arc)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, e := range z.File {
		if e.FileInfo().IsDir() {
			continue
		}
		p, err := safeJoin(dir, e.Name)
		if err != nil {
			return err
		}
		r, err := e.Open()
		if err != nil {
			return err
		}
		err = save(p, r, 0o755)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Unzip is shared with the Windows resolver installer.
func Unzip(arc, dir string) error { return unzip(arc, dir) }

type FreshOptions struct {
	WebHost, DNSHost string
	WebPort, DNSPort int
	User, Password   string
}

// InstallFresh sets up a new official AdGuard Home. The first-run wizard is
// completed on loopback, so it is never reachable from the network.
func InstallFresh(ctx context.Context, src string, o FreshOptions, log func(string)) (Found, error) {
	dir := InstallDir()
	if _, err := os.Stat(filepath.Join(dir, "AdGuardHome.yaml")); err == nil {
		return Found{}, fmt.Errorf("%s already contains a configuration; choose to adopt it instead", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Found{}, err
	}
	es, err := os.ReadDir(src)
	if err != nil {
		return Found{}, err
	}
	for _, e := range es {
		r, err := os.Open(filepath.Join(src, e.Name()))
		if err != nil {
			return Found{}, err
		}
		mode := os.FileMode(0o644)
		if e.Name() == binName() {
			mode = 0o755
		}
		err = save(filepath.Join(dir, e.Name()), r, mode)
		r.Close()
		if err != nil {
			return Found{}, err
		}
	}
	bin := filepath.Join(dir, binName())
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Found{}, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	log("Completing first-run setup on loopback")
	run, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(run, bin, "-w", dir, "--web-addr", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), "--no-check-update")
	cmd.WaitDelay = 5 * time.Second
	if err = cmd.Start(); err != nil {
		cancel()
		return Found{}, err
	}
	stop := func() { cancel(); _ = cmd.Wait() }
	c := New("http://127.0.0.1:"+strconv.Itoa(port), "", "")
	body := map[string]any{"web": map[string]any{"ip": o.WebHost, "port": o.WebPort}, "dns": map[string]any{"ip": o.DNSHost, "port": o.DNSPort}, "username": o.User, "password": o.Password}
	for i := 0; ; i++ {
		if err = c.Do(ctx, "POST", "/install/configure", body, nil); err == nil {
			break
		}
		var ae *APIError
		if errors.As(err, &ae) || i > 100 {
			stop()
			return Found{}, fmt.Errorf("AdGuard Home first-run setup failed: %w", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	cfg := filepath.Join(dir, "AdGuardHome.yaml")
	for i := 0; i < 50; i++ { // wait until the new configuration is on disk
		if x, err := readConfig(cfg); err == nil && len(x.Users) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop()
	if x, err := readConfig(cfg); err != nil || len(x.Users) == 0 {
		return Found{}, errors.New("AdGuard Home did not save its configuration")
	}
	log("Registering the AdGuard Home service")
	if os.Getenv("AGCM_CONTAINER")=="1"&&runtime.GOOS=="linux"{
 err=platform.InstallUnit(ctx,"AdGuardHome","[Service]\nExecStart="+bin+" -w "+dir+" -c "+cfg+"\n")
 if err==nil{err=platform.Control(ctx,"AdGuardHome","start")}
 }else{_,err=platform.Run(ctx,bin,"-w",dir,"-c",cfg,"-s","install")}
 if err!=nil{
		return Found{}, err
	}
	f := Found{Present: true, Binary: bin, WorkDir: dir, ConfigPath: cfg, Service: "AdGuardHome", Running: true}
	fill(&f)
	return f, WaitReady(ctx, New(f.URL, o.User, o.Password), 40*time.Second)
}

// Uninstall removes a copy that this application installed.
func Uninstall(ctx context.Context, bin, dir string, keepData bool) error {
	var err error
 if os.Getenv("AGCM_CONTAINER")=="1"&&runtime.GOOS=="linux"{err=platform.RemoveUnit(ctx,"AdGuardHome")}else{_,err=platform.Run(ctx,bin,"-s","uninstall")}
	if !keepData && dir == InstallDir() {
		err = errors.Join(err, os.RemoveAll(dir))
	}
	return err
}

// WaitReady waits until the API answers.
func WaitReady(ctx context.Context, c *Client, d time.Duration) error {
	var err error
	for end := time.Now().Add(d); time.Now().Before(end); {
		var s Status
		if s, err = c.Status(ctx); err == nil {
			if !AtLeast(s.Version, MinVersion) {
				return fmt.Errorf("AdGuard Home %s is too old; version %s or newer is required. Update AdGuard Home first", s.Version, MinVersion)
			}
			return nil
		}
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
	return err
}

// UpdateSelf asks AdGuard Home to run its own official updater.
func (c *Client) UpdateSelf(ctx context.Context) error {
	return c.Do(ctx, "POST", "/update", nil, nil)
}
