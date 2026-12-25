package server

import (
	"os"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
)

func pkiFingerprint(pemText string) (string, error) {
	c, err := pki.ParseCert([]byte(pemText))
	if err != nil {
		return "", err
	}
	return pki.Fingerprint(c), nil
}

func (a *App) deleteBackup(name string) error {
	p, err := a.backupPath(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}
