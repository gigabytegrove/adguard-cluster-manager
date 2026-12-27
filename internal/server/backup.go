package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
)

func runtimeOS() string { return runtime.GOOS + "/" + platform.Arch() }

type Manifest struct {
	Format    string            `json:"format"`
	Version   string            `json:"version"`
	CreatedAt time.Time         `json:"createdAt"`
	Kind      string            `json:"kind"`
	Node      string            `json:"node"`
	NodeName  string            `json:"nodeName"`
	Cluster   string            `json:"cluster"`
	ClusterID string            `json:"clusterId"`
	Revision  uint64            `json:"revision"`
	Secrets   bool              `json:"secrets"`
	Files     map[string]string `json:"files"` // name → SHA-256
}

type BackupInfo struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Encrypted bool      `json:"encrypted"`
	Valid     bool      `json:"valid"`
	Error     string    `json:"error,omitempty"`
	Revision  uint64    `json:"revision"`
}

// clusterExport is the restorable part of the replicated state.
type clusterExport struct {
	Policies          map[string]*model.DNSPolicy         `json:"policies,omitempty"`
	DefaultPolicyName string                              `json:"defaultPolicyName,omitempty"`
	Networks          map[string]model.ServiceNetwork     `json:"networks,omitempty"`
	Name              string                              `json:"name"`
	Revision          uint64                              `json:"revision"`
	Sections          map[string]json.RawMessage          `json:"sections"`
	Overrides         map[string]map[string]model.Section `json:"overrides"`
	VIPs              map[string]*model.VIP               `json:"vips"`
	Settings          model.Settings                      `json:"settings"`
	Nodes             []map[string]string                 `json:"nodes"`
	Secrets           *exportSecrets                      `json:"secrets,omitempty"`
}
type exportSecrets struct {
	ClusterKey []byte                 `json:"clusterKey"`
	Cluster    model.Cluster          `json:"cluster"`
	Users      map[string]*model.User `json:"users"`
}

var backupName = regexp.MustCompile(`^agcm-[0-9]{8}-[0-9]{6}-[a-z]+(\.tar\.gz|\.agcmbackup)$`)

// createBackup writes a verified archive. Secrets are included only in encrypted backups.
func (a *App) createBackup(ctx context.Context, kind, passphrase string, history bool) (string, error) {
	a.bak.Lock()
	defer a.bak.Unlock()
	if passphrase != "" && len(passphrase) < 10 {
		return "", errors.New("use at least 10 characters for the backup passphrase")
	}
	files := map[string][]byte{}
	m := Manifest{Format: "agcm-backup-v1", Version: brand.Version, CreatedAt: time.Now().UTC(), Kind: kind, Node: a.Cfg.NodeID, NodeName: a.Cfg.NodeName, Secrets: passphrase != "", Files: map[string]string{}}
	var ex clusterExport
	a.read(func(s *model.State) {
		m.Cluster, m.ClusterID, m.Revision = s.Cluster.Name, s.Cluster.ID, s.Revision
		ex = clusterExport{Policies: s.Policies, DefaultPolicyName: s.DefaultPolicyName, Networks: s.Networks, Name: s.Cluster.Name, Revision: s.Revision, Sections: map[string]json.RawMessage{}, Overrides: s.Overrides, VIPs: s.VIPs, Settings: s.Settings}
		for k, v := range s.Sections {
			ex.Sections[k] = v.Value
		}
		for _, n := range s.Nodes {
			ex.Nodes = append(ex.Nodes, map[string]string{"id": n.ID, "name": n.Name, "address": n.ClusterAddr, "role": n.Role, "policyId": model.PolicyID(n.PolicyID)})
		}
		ch := slices.Clone(s.Settings.Channels)
		for i := range ch {
			ch[i].SecretSealed = ""
		}
		if passphrase != "" {
			ex.Secrets = &exportSecrets{ClusterKey: a.ckey, Cluster: s.Cluster, Users: s.Users}
		} else {
			ex.Settings.Channels = ch
		}
		files["cluster.json"], _ = json.MarshalIndent(ex, "", " ")
	})
	if m.ClusterID == "" {
		return "", errNoCluster
	}
	if p := a.Cfg.AGH.ConfigPath; p != "" {
		if b, err := os.ReadFile(p); err == nil {
			if passphrase == "" {
				b = redactYAML(b)
			}
			files["AdGuardHome.yaml"] = b
		}
	}
	if b, err := os.ReadFile(a.res.ConfPath()); err == nil && a.Cfg.Resolver.Managed {
		files["unbound.conf"] = b
	}
	if history {
		p := filepath.Join(a.Paths.Data, "history-export.db")
		if err := a.DB.BackupTo(p); err != nil {
			return "", err
		}
		b, err := os.ReadFile(p)
		os.Remove(p)
		if err != nil {
			return "", err
		}
		files["history.db"] = b
	}
	for n, b := range files {
		h := sha256.Sum256(b)
		m.Files[n] = hex.EncodeToString(h[:])
	}
	files["manifest.json"], _ = json.MarshalIndent(m, "", " ")
	out, err := pack(files)
	if err != nil {
		return "", err
	}
	name := "agcm-" + m.CreatedAt.Format("20060102-150405") + "-" + kind
	if passphrase != "" {
		if out, err = secret.SealPassphrase(passphrase, out); err != nil {
			return "", err
		}
		name += ".agcmbackup"
	} else {
		name += ".tar.gz"
	}
	p := filepath.Join(a.Paths.Backups(), name)
	if err = secret.WriteFile(p, out, 0o600); err != nil {
		return "", err
	}
	// Read it back: a backup counts only once it has been verified.
	if _, _, err = a.openBackup(name, passphrase); err != nil {
		os.Remove(p)
		return "", fmt.Errorf("the new backup failed verification: %w", err)
	}
	return name, nil
}

var yamlSecret = regexp.MustCompile(`(?m)^(\s*(?:- )?(?:password|private_key|certificate_chain)\s*:\s*).+$`)

func redactYAML(b []byte) []byte {
	return []byte(secret.RedactText(string(yamlSecret.ReplaceAll(b, []byte(`${1}"[redacted]"`)))))
}

func pack(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	t := tar.NewWriter(z)
	names := []string{}
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := t.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(files[n])), ModTime: time.Now()}); err != nil {
			return nil, err
		}
		if _, err := t.Write(files[n]); err != nil {
			return nil, err
		}
	}
	err := closeAll(t, z)
	return buf.Bytes(), err
}

func closeAll(c ...io.Closer) error {
	for _, x := range c {
		if err := x.Close(); err != nil {
			return err
		}
	}
	return nil
}

func unpack(b []byte) (m Manifest, files map[string][]byte, err error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return m, nil, errors.New("this is not a backup file")
	}
	files = map[string][]byte{}
	total := int64(0)
	for t := tar.NewReader(z); ; {
		h, e := t.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return m, nil, fmt.Errorf("the backup is damaged: %w", e)
		}
		if total += h.Size; total > 2<<30 || len(files) > 20 {
			return m, nil, errors.New("the backup is too large")
		}
		d, e := io.ReadAll(t)
		if e != nil {
			return m, nil, fmt.Errorf("the backup is damaged: %w", e)
		}
		files[h.Name] = d
	}
	if err = json.Unmarshal(files["manifest.json"], &m); err != nil || m.Format != "agcm-backup-v1" {
		return m, nil, errors.New("the backup has no valid manifest")
	}
	for n, want := range m.Files {
		if h := sha256.Sum256(files[n]); hex.EncodeToString(h[:]) != want {
			return m, nil, fmt.Errorf("%s in the backup is damaged", n)
		}
	}
	return m, files, nil
}

func (a *App) backupPath(name string) (string, error) {
	if !backupName.MatchString(name) {
		return "", errors.New("unknown backup")
	}
	return filepath.Join(a.Paths.Backups(), name), nil
}

func (a *App) openBackup(name, passphrase string) (Manifest, map[string][]byte, error) {
	p, err := a.backupPath(name)
	if err != nil {
		return Manifest{}, nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return Manifest{}, nil, errors.New("the backup was not found on this node")
	}
	return openBackupBytes(b, passphrase)
}

func openBackupBytes(b []byte, passphrase string) (Manifest, map[string][]byte, error) {
	if len(b) > 0 && b[0] == '{' {
		if passphrase == "" {
			return Manifest{}, nil, errors.New("this backup is encrypted; enter its passphrase")
		}
		var err error
		if b, err = secret.OpenPassphrase(passphrase, b); err != nil {
			return Manifest{}, nil, err
		}
	}
	return unpack(b)
}

func (a *App) backups() []BackupInfo {
	out := []BackupInfo{}
	es, _ := os.ReadDir(a.Paths.Backups())
	for _, e := range es {
		if !backupName.MatchString(e.Name()) {
			continue
		}
		i, err := e.Info()
		if err != nil {
			continue
		}
		x := BackupInfo{Name: e.Name(), Size: i.Size(), At: i.ModTime(), Encrypted: strings.HasSuffix(e.Name(), ".agcmbackup"), Valid: true}
		x.Kind = strings.TrimSuffix(strings.TrimSuffix(strings.SplitN(e.Name(), "-", 4)[3], ".tar.gz"), ".agcmbackup")
		if !x.Encrypted {
			m, _, err := a.openBackup(e.Name(), "")
			x.Revision = m.Revision
			if err != nil {
				x.Valid, x.Error = false, err.Error()
			}
		}
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// pruneBackups keeps the newest automatic backups. Manual ones are never deleted.
func (a *App) pruneBackups(keep int) {
	n := 0
	for _, b := range a.backups() {
		if b.Kind == "automatic" || b.Kind == "update" {
			if n++; n > max(1, keep) {
				os.Remove(filepath.Join(a.Paths.Backups(), b.Name))
			}
		}
	}
}

// restorePlan validates a backup and returns the proposals it would make.
func restorePlan(files map[string][]byte) (clusterExport, error) {
	var ex clusterExport
	if err := json.Unmarshal(files["cluster.json"], &ex); err != nil {
		return ex, errors.New("the backup contains no cluster configuration")
	}
	for k, v := range ex.Sections {
		n, err := normalizeSection(k, v)
		if err != nil {
			return ex, fmt.Errorf("%s: %w", title(k), err)
		}
		ex.Sections[k] = n
	}
	for _, p := range ex.Policies {
		if p == nil {
			return ex, errors.New("invalid DNS policy in backup")
		}
		for k, v := range p.Sections {
			n, e := normalizeSection(k, v.Value)
			if e != nil {
				return ex, e
			}
			v.Value = n
			p.Sections[k] = v
		}
	}
	return ex, nil
}

var aghName = regexp.MustCompile(`^AdGuardHome-[0-9]{8}-[0-9]{6}\.yaml$`)

func (a *App) aghBackupDir() string { return filepath.Join(a.Paths.Backups(), "adguard") }

// backupAGH keeps an exact, verified copy of the local AdGuard Home configuration.
func (a *App) backupAGH(ctx context.Context) (string, error) {
	var b []byte
	var err error
	ts := time.Now().UTC().Format("20060102-150405")
	name := "AdGuardHome-" + ts + ".yaml"
	if p := a.Cfg.AGH.ConfigPath; p != "" {
		if b, err = os.ReadFile(p); err != nil {
			return "", err
		}
	} else { // containers: the API is the only supported view
		s, err := agh.ReadAll(ctx, a.client())
		if err != nil {
			return "", err
		}
		b, _ = json.MarshalIndent(s, "", " ")
		name = "api-" + ts + ".json"
	}
	p := filepath.Join(a.aghBackupDir(), name)
	if err = secret.WriteFile(p, b, 0o600); err != nil {
		return "", err
	}
	if c, err := os.ReadFile(p); err != nil || !bytes.Equal(b, c) {
		return "", errors.New("the copy does not match the original")
	}
	return name, nil
}

func (a *App) aghBackups() []BackupInfo {
	out := []BackupInfo{}
	es, _ := os.ReadDir(a.aghBackupDir())
	for _, e := range es {
		if i, err := e.Info(); err == nil && !e.IsDir() {
			out = append(out, BackupInfo{Name: e.Name(), Size: i.Size(), At: i.ModTime(), Kind: "adguard", Valid: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// restoreAGH puts back a node's own AdGuard Home file and undoes that if DNS fails.
func (a *App) restoreAGH(ctx context.Context, name string) error {
	g := a.Cfg.AGH
	if !aghName.MatchString(name) || g.ConfigPath == "" || g.Service == "" {
		return errors.New("this backup cannot be restored automatically")
	}
	src := filepath.Join(a.aghBackupDir(), name)
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	safety, err := a.backupAGH(ctx)
	if err != nil {
		return err
	}
	put := func(b []byte) error {
		if err := platform.Control(ctx, g.Service, "stop"); err != nil {
			return err
		}
		werr := secret.WriteFile(g.ConfigPath, b, 0o600)
		return errors.Join(werr, platform.Control(ctx, g.Service, "start"))
	}
	if err = put(b); err == nil {
		err = agh.WaitReady(ctx, a.client(), 40*time.Second)
	}
	if err != nil {
		old, _ := os.ReadFile(filepath.Join(a.aghBackupDir(), safety))
		return fmt.Errorf("the restored configuration did not work, so the previous one was put back: %w", errors.Join(err, put(old)))
	}
	a.rec.kick()
	return nil
}
