package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
)

// selfUpdate runs from a copy of the previous program. It installs a verified
// package, waits for the new version to answer and restores the old one if it does not.
func selfUpdate(args []string) error {
	f := flag.NewFlagSet("self-update", flag.ContinueOnError)
	pkg, kind, exe := f.String("package", "", ""), f.String("kind", "", ""), f.String("exe", "", "")
	expect, url := f.String("expect", "", ""), f.String("url", "", "")
	if err := f.Parse(args); err != nil {
		return err
	}
	if err := needRoot(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	dir := filepath.Dir(*pkg)
	log, _ := os.OpenFile(filepath.Join(platform.DefaultPaths().Log, "update.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	say := func(s string) {
		fmt.Fprintf(log, "%s %s\n", time.Now().Format(time.RFC3339), s)
	}
	defer log.Close()
	say("installing " + filepath.Base(*pkg))
	// Save both program files; restoring them is enough to return to the old version.
	files := []string{*exe}
	if h := helperPath(*exe); h != "" {
		files = append(files, h)
	}
	for i, p := range files {
		if err := cp(p, filepath.Join(dir, fmt.Sprintf("previous-%d", i))); err != nil {
			return err
		}
	}
	time.Sleep(2 * time.Second) // lets the service finish its reply
	err := install(ctx, *pkg, *kind, files)
	if err == nil {
		err = platform.Control(ctx, brand.Slug, "restart")
	}
	if err == nil {
		err = waitVersion(*url, *expect, 90*time.Second)
	}
	if err == nil {
		say("version " + *expect + " is running")
		return nil
	}
	say("update failed, restoring the previous version: " + err.Error())
	_ = platform.Control(ctx, brand.Slug, "stop")
	for i, p := range files {
		if e := swap(filepath.Join(dir, fmt.Sprintf("previous-%d", i)), p); e != nil {
			say(e.Error())
		}
	}
	if e := platform.Control(ctx, brand.Slug, "restart"); e != nil {
		say(e.Error())
	}
	return err
}

func helperPath(exe string) string {
	for _, p := range []string{"/usr/libexec/" + brand.Slug + "/agcm-dnscheck", filepath.Join(filepath.Dir(exe), "agcm-dnscheck")} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func cp(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return secret.WriteFile(dst, b, 0o755)
}

func swap(src, dst string) error {
	if runtime.GOOS == "windows" { // a running program can be renamed but not overwritten
		_ = os.Remove(dst + ".old")
		_ = os.Rename(dst, dst+".old")
	}
	return cp(src, dst)
}

func install(ctx context.Context, pkg, kind string, files []string) error {
	switch kind {
	case "deb":
		_, err := platform.RunEnv(ctx, []string{"DEBIAN_FRONTEND=noninteractive"}, "dpkg", "--force-confold", "-i", pkg)
		return err
	case "rpm":
		_, err := platform.Run(ctx, "rpm", "-U", "--replacepkgs", pkg)
		return err
	}
	dir := filepath.Join(filepath.Dir(pkg), "new")
	if err := extract(pkg, dir); err != nil {
		return err
	}
	if err := platform.Control(ctx, brand.Slug, "stop"); err != nil {
		return err
	}
	for _, f := range files {
		if err := swap(filepath.Join(dir, filepath.Base(f)), f); err != nil {
			return err
		}
	}
	return nil
}

func extract(pkg, dir string) error {
	save := func(name string, r io.Reader) error {
		b, err := io.ReadAll(io.LimitReader(r, 300<<20))
		if err != nil {
			return err
		}
		return secret.WriteFile(filepath.Join(dir, filepath.Base(name)), b, 0o755)
	}
	if strings.HasSuffix(pkg, ".zip") {
		z, err := zip.OpenReader(pkg)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, e := range z.File {
			if strings.HasSuffix(e.Name, ".exe") {
				r, err := e.Open()
				if err != nil {
					return err
				}
				err = save(e.Name, r)
				r.Close()
				if err != nil {
					return err
				}
			}
		}
		return nil
	}
	f, err := os.Open(pkg)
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
		if n := filepath.Base(h.Name); h.Typeflag == tar.TypeReg && (n == brand.Slug || n == "agcm-dnscheck") {
			if err = save(n, t); err != nil {
				return err
			}
		}
	}
}

func waitVersion(url, want string, d time.Duration) error {
	// Loopback, and only the version number is read, so the certificate is not checked.
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	got := "nothing"
	good := 0
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second) {
		r, err := c.Get(url + "/api/v1/health")
		if err != nil {
			good = 0
			continue
		}
		var v struct{ Version string }
		_ = json.NewDecoder(r.Body).Decode(&v)
		r.Body.Close()
		got = v.Version
		if got == want {
			if good++; good >= 5 {
				return nil
			}
		}
	}
	return errors.New("the new version did not become ready; the service reported " + got)
}
