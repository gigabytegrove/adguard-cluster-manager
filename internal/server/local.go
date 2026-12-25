package server

import (
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"

	"crypto/x509"
)

// LocalAccess lets the command-line tool talk to the running service. The file is
// readable by administrators of this machine only and changes at every start.
type LocalAccess struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	Cert  string `json:"certFingerprint"`
}

func LocalAccessFile(run string) string { return filepath.Join(run, "local-access.json") }

var localToken = secret.Token(32)

func (a *App) writeLocalAccess() {
	c := a.cert.Load()
	if c == nil {
		return
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return
	}
	h, p, _ := net.SplitHostPort(a.Cfg.MgmtListen)
	if ip := net.ParseIP(h); ip == nil || ip.IsUnspecified() {
		h = "127.0.0.1"
	}
	b, _ := json.Marshal(LocalAccess{"https://" + net.JoinHostPort(h, p), localToken, pki.Fingerprint(x)})
	if err := secret.WriteFile(LocalAccessFile(a.Paths.Run), b, 0o600); err != nil {
		a.Log.Warn("command-line access file could not be written", "error", err)
	}
}

func localPrincipal(r *http.Request) (principal, bool) {
	t := r.Header.Get("X-AGCM-Local")
	if t == "" || !secret.Equal(t, localToken) {
		return principal{}, false
	}
	return principal{User: brand.Short + " command", Role: model.RoleAdmin, Token: true, IP: clientIP(r)}, true
}
