// Package secret provides sealing, random identifiers and redaction.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/crypto/argon2"
)

func Random(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func Token(n int) string { return base64.RawURLEncoding.EncodeToString(Random(n)) }
func ID(prefix string) string {
	return prefix + "_" + hex.EncodeToString(Random(8))
}
func Hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
func Equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// Seal encrypts with AES-256-GCM. The purpose string separates key usage.
func Seal(key []byte, purpose string, plain []byte) (string, error) {
	g, err := gcm(key, purpose)
	if err != nil {
		return "", err
	}
	nonce := Random(g.NonceSize())
	return base64.StdEncoding.EncodeToString(g.Seal(nonce, nonce, plain, []byte(purpose))), nil
}

func Open(key []byte, purpose, sealed string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	g, err := gcm(key, purpose)
	if err != nil {
		return nil, err
	}
	if len(raw) < g.NonceSize() {
		return nil, errors.New("sealed value is truncated")
	}
	return g.Open(nil, raw[:g.NonceSize()], raw[g.NonceSize():], []byte(purpose))
}

func gcm(key []byte, purpose string) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("encryption key is missing or has the wrong length")
	}
	k, err := hkdf.Key(sha256.New, key, nil, "agcm/"+purpose, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// SealPassphrase and OpenPassphrase protect exported backups.
func SealPassphrase(pass string, plain []byte) ([]byte, error) {
	salt := Random(16)
	key := argon2.IDKey([]byte(pass), salt, 3, 64*1024, 2, 32)
	s, err := Seal(key, "backup", plain)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"format": "agcm-encrypted-v1", "kdf": "argon2id;t=3;m=65536;p=2",
		"salt": base64.StdEncoding.EncodeToString(salt), "data": s})
}

func OpenPassphrase(pass string, blob []byte) ([]byte, error) {
	var e struct{ Format, Salt, Data string }
	if err := json.Unmarshal(blob, &e); err != nil || e.Format != "agcm-encrypted-v1" {
		return nil, errors.New("not an encrypted backup")
	}
	salt, err := base64.StdEncoding.DecodeString(e.Salt)
	if err != nil {
		return nil, err
	}
	out, err := Open(argon2.IDKey([]byte(pass), salt, 3, 64*1024, 2, 32), "backup", e.Data)
	if err != nil {
		return nil, errors.New("wrong passphrase or damaged backup")
	}
	return out, nil
}

// LoadOrCreateKey reads a 32-byte key file, creating it with owner-only access.
func LoadOrCreateKey(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		if len(b) != 32 {
			return nil, errors.New("key file " + path + " is damaged")
		}
		return b, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	k := Random(32)
	return k, WriteFile(path, k, 0o600)
}

// WriteFile writes atomically so that a power cut never leaves a partial file.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err != nil && !strings.Contains(err.Error(), "not supported") {
		f.Close()
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

var secretKeys = regexp.MustCompile(`(?i)(pass(word|phrase|wd)?(_?hash)?$|secret|token|private_?key|api_?key|authorization|cookie|sealed|certificate_chain|clusterkey|mfa|totp)`)
var urlUser = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s"']+@`)
var kvSecret = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key|authorization)(["']?\s*[:=]\s*["']?)([^\s"',;}]+)`)
var pem = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
var querySecret = regexp.MustCompile(`(?i)([?&](?:key|token|secret|password|auth|apikey|api_key|sig)=)[^&\s"']+`)

var pwHash = regexp.MustCompile(`\$(argon2[a-z]*|2[aby])\$[A-Za-z0-9+/=$,.]+`)

const Mask = "[redacted]"

// RedactText removes credentials from free text such as logs.
func RedactText(s string) string {
	s = pwHash.ReplaceAllString(pem.ReplaceAllString(s, Mask), Mask)
	s = urlUser.ReplaceAllString(s, "${1}"+Mask+"@")
	s = querySecret.ReplaceAllString(s, "${1}"+Mask)
	return kvSecret.ReplaceAllString(s, "${1}${2}"+Mask)
}

// RedactJSON masks sensitive keys at any depth; non-JSON input is treated as text.
func RedactJSON(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return []byte(RedactText(string(b)))
	}
	out, _ := json.Marshal(redact(v))
	return out
}

func redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if secretKeys.MatchString(k) {
				if s, ok := x.(string); !ok || s != "" {
					if _, isBool := x.(bool); !isBool && x != nil {
						t[k] = Mask
					}
				}
				continue
			}
			t[k] = redact(x)
		}
		return t
	case []any:
		for i := range t {
			t[i] = redact(t[i])
		}
		return t
	case string:
		return querySecret.ReplaceAllString(urlUser.ReplaceAllString(pwHash.ReplaceAllString(pem.ReplaceAllString(t, Mask), Mask), "${1}"+Mask+"@"), "${1}"+Mask)
	}
	return v
}
