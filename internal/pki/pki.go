// Package pki issues and checks cluster identity certificates.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
)

const (
	CALifetime   = 20 * 365 * 24 * time.Hour
	NodeLifetime = 365 * 24 * time.Hour
	RenewBefore  = 60 * 24 * time.Hour
)

func NewKey() (*ecdsa.PrivateKey, []byte, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	b, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, nil, err
	}
	return k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}), nil
}

func ParseKey(p []byte) (*ecdsa.PrivateKey, error) {
	b, _ := pem.Decode(p)
	if b == nil {
		return nil, errors.New("no private key found")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	e, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("unexpected private key type")
	}
	return e, nil
}

func ParseCert(p []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(p)
	if b == nil {
		return nil, errors.New("no certificate found")
	}
	return x509.ParseCertificate(b.Bytes)
}

func Fingerprint(c *x509.Certificate) string {
	h := sha256.Sum256(c.Raw)
	return hex.EncodeToString(h[:])
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}

func encode(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func NewCA(clusterID, name string) (certPEM, keyPEM []byte, err error) {
	k, kp, err := NewKey()
	if err != nil {
		return nil, nil, err
	}
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: name + " cluster CA", Organization: []string{brand.Name}, SerialNumber: clusterID},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(CALifetime), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return nil, nil, err
	}
	return encode(der), kp, nil
}

// NewCSR creates a node key locally; the private key never leaves the node.
func NewCSR(nodeID string) (csrPEM, keyPEM []byte, err error) {
	k, kp, err := NewKey()
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: nodeID}}, k)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), kp, nil
}

func SignCSR(caCert, caKey, csrPEM []byte, clusterID, nodeID string, hosts []string) ([]byte, error) {
	b, _ := pem.Decode(csrPEM)
	if b == nil {
		return nil, errors.New("invalid certificate request")
	}
	csr, err := x509.ParseCertificateRequest(b.Bytes)
	if err != nil {
		return nil, err
	}
	if err = csr.CheckSignature(); err != nil {
		return nil, err
	}
	if csr.Subject.CommonName != nodeID {
		return nil, errors.New("certificate request does not match the node identifier")
	}
	ca, err := ParseCert(caCert)
	if err != nil {
		return nil, err
	}
	key, err := ParseKey(caKey)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: nodeID, Organization: []string{brand.Name}, OrganizationalUnit: []string{clusterID}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(NodeLifetime), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, DNSNames: []string{nodeID}}
	addHosts(t, hosts)
	der, err := x509.CreateCertificate(rand.Reader, t, ca, csr.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return encode(der), nil
}

func addHosts(t *x509.Certificate, hosts []string) {
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			t.IPAddresses = append(t.IPAddresses, ip)
		} else if h != "" && len(h) < 250 {
			t.DNSNames = append(t.DNSNames, h)
		}
	}
}

// SelfSigned protects the setup page before the node belongs to a cluster.
func SelfSigned(hosts []string) (tls.Certificate, error) {
	k, kp, err := NewKey()
	if err != nil {
		return tls.Certificate{}, err
	}
	t := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: brand.Name + " setup"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(NodeLifetime), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	addHosts(t, hosts)
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(encode(der), kp)
}

// VerifyPeer checks the chain and returns the node identifier and fingerprint.
func VerifyPeer(raw [][]byte, caPEM []byte, clusterID string, usage x509.ExtKeyUsage) (id, fp string, err error) {
	if len(raw) == 0 {
		return "", "", errors.New("peer presented no certificate")
	}
	leaf, err := x509.ParseCertificate(raw[0])
	if err != nil {
		return "", "", err
	}
	ca, err := ParseCert(caPEM)
	if err != nil {
		return "", "", err
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
		return "", "", err
	}
	if len(leaf.Subject.OrganizationalUnit) != 1 || leaf.Subject.OrganizationalUnit[0] != clusterID {
		return "", "", fmt.Errorf("certificate belongs to a different cluster")
	}
	return leaf.Subject.CommonName, Fingerprint(leaf), nil
}

// VerifyPinned accepts a server whose chain ends in the CA named by an enrollment token.
func VerifyPinned(raw [][]byte, caFP string) error {
	var leaf, ca *x509.Certificate
	for i, r := range raw {
		c, err := x509.ParseCertificate(r)
		if err != nil {
			return err
		}
		if i == 0 {
			leaf = c
		}
		if Fingerprint(c) == caFP {
			ca = c
		}
	}
	if ca == nil || leaf == nil {
		return errors.New("the server is not the cluster named by this enrollment token")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	_, err := leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}
