package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/server"
)

// client talks to the service on this machine and accepts only its certificate.
type client struct {
	acc       server.LocalAccess
	h         *http.Client
	setupCode string
}

func newClient(p platform.Paths) (*client, error) {
	b, err := os.ReadFile(server.LocalAccessFile(p.Run))
	if os.IsPermission(err) {
		return nil, needRoot()
	}
	if err != nil {
		return nil, errors.New("the service is not running on this machine")
	}
	c := &client{}
	if err = json.Unmarshal(b, &c.acc); err != nil {
		return nil, err
	}
	c.h = &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, // the exact certificate is compared below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			x, err := x509.ParseCertificate(raw[0])
			if err != nil {
				return err
			}
			if pki.Fingerprint(x) != c.acc.Cert {
				return errors.New("another program is answering on the management port")
			}
			return nil
		}}}}
	return c, nil
}

func (c *client) port() string { u, _ := url.Parse(c.acc.URL); return u.Port() }

func (c *client) do(method, path string, in, out any) error {
	var rd io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequest(method, c.acc.URL+"/api/v1"+path, rd)
	if err != nil {
		return err
	}
	r.Header.Set("X-AGCM-Local", c.acc.Token)
	r.Header.Set("X-Setup-Code", c.setupCode)
	res, err := c.h.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		var e struct{ Error string }
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("the service answered %s", res.Status)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

func hiddenLine(r *bufio.Reader) string {
	restore := echoOff()
	s, _ := r.ReadString('\n')
	restore()
	fmt.Println()
	return strings.TrimRight(s, "\r\n")
}
