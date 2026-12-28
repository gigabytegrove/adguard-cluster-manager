package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
)

// Migration is deliberately staged. The last member of the source cluster can
// retire its old management identity only after the destination is authenticated
// and the old configuration is backed up. Other members must first be removed
// by the source administrator using its normal membership controls.
type migrationRequest struct {
	Token       string `json:"token"`
	JoinAddress string `json:"joinAddress"`
	SourceID    string `json:"sourceId"`
	Review      string `json:"review"`
	Passphrase  string `json:"passphrase"`
}
type migrationTarget struct {
	ClusterID    string          `json:"clusterId"`
	PolicyID     string          `json:"policyId"`
	PolicyName   string          `json:"policyName"`
	ClusterName  string          `json:"clusterName"`
	NewPolicy    bool            `json:"newPolicy"`
	Backup       string          `json:"backup"`
	SeedResolver json.RawMessage `json:"seedResolver,omitempty"`
}

func migrationSourceCheck(s *model.State, nodeID string) error {
	if s.Cluster.ID == "" || len(s.Nodes) != 1 || s.Nodes[nodeID] == nil || s.Nodes[nodeID].Role != model.RoleVoter {
		return errors.New("remove other source cluster members through its Nodes page first; the last voting node must be this machine")
	}
	if s.Plan != nil && s.Plan.Status == "running" {
		return errors.New("wait for the rolling update to finish")
	}
	if len(s.VIPs) > 0 || len(s.Networks) > 0 {
		return errors.New("move clients to working DNS addresses and remove source virtual addresses and managed service networks before retiring this cluster")
	}
	return nil
}
func (a *App) migrationSource() (string, error) {
	c := a.C()
	if c == nil || !c.IsLeader() || len(c.Servers()) != 1 || c.Barrier() != nil {
		return "", errors.New("the source must be a healthy one-member cluster with this node as leader")
	}
	var id string
	var e error
	a.read(func(s *model.State) { id = s.Cluster.ID; e = migrationSourceCheck(s, a.Cfg.NodeID) })
	if e != nil {
		return "", e
	}
	if id == "" || id != a.Cfg.ClusterID {
		return "", errors.New("source membership cannot be verified")
	}
	return id, nil
}
func (a *App) migrationPreview(ctx context.Context, q migrationRequest) (map[string]any, error) {
	if a.setupRecoveryRequired() {
		return nil, errors.New("finish the existing enrollment recovery first")
	}
	source, err := a.migrationSource()
	if err != nil {
		return nil, err
	}
	review, _, _, err := a.reviewJoin(ctx, SetupRequest{Token: q.Token, JoinAddress: q.JoinAddress})
	if err != nil {
		return nil, err
	}
	if source == review.ClusterID {
		return nil, errors.New("the destination is the current cluster; use the node's policy assignment instead")
	}
	return map[string]any{"sourceId": source, "destination": review}, nil
}
func (a *App) migrationPrepare(ctx context.Context, q migrationRequest) (map[string]any, error) {
	if !a.retiring.CompareAndSwap(false, true) {
		return nil, errors.New("migration is already running")
	}
	defer a.retiring.Store(false)
	// Drain previously accepted proposals; new ones see the retirement flag.
	a.migrationMu.Lock()
	a.migrationMu.Unlock()
	if a.planBusy.Load() {
		return nil, errors.New("wait for rolling maintenance to finish")
	}
	p, err := a.migrationPreview(ctx, q)
	if err != nil {
		return nil, err
	}
	r := p["destination"].(*SetupJoinReview)
	if q.SourceID != p["sourceId"].(string) || q.Review != r.Review {
		return nil, errors.New("review and explicitly confirm the current source and destination first")
	}
	if len(q.Passphrase) < 10 {
		return nil, errors.New("an encrypted backup requires a passphrase of at least 10 characters")
	}
	name, err := a.createBackup(ctx, "migration", q.Passphrase, true)
	if err != nil {
		return nil, err
	}
	if _, err = a.backupAGH(ctx); err != nil {
		return nil, err
	}
	source, err := a.migrationSource()
	if err != nil {
		return nil, err
	}
	if source != q.SourceID {
		return nil, errors.New("source changed while making the backup")
	}
	t := migrationTarget{ClusterID: r.ClusterID, PolicyID: r.PolicyID, PolicyName: r.PolicyName, ClusterName: r.ClusterName, NewPolicy: r.NewPolicy, Backup: name}
	if t.NewPolicy {
		a.read(func(s *model.State) {
			if pol := s.NodePolicy(a.Cfg.NodeID); pol != nil {
				t.SeedResolver = pol.Sections[resolverSection].Value
			}
		})
	}
	// Retain a protected exact local identity and Raft snapshot for offline
	// recovery. Do not restore it while another destination membership exists.
	archive, err := os.MkdirTemp(a.Paths.Backups(), "migration-original-")
	if err != nil {
		return nil, err
	}
	for _, f := range []string{"node.json", "local.key", "cluster.key", "ca.pem", "node.pem", "node.key"} {
		raw, e := os.ReadFile(a.file(f))
		if e != nil {
			return nil, e
		}
		if e = secret.WriteFile(filepath.Join(archive, f), raw, 0o600); e != nil {
			return nil, e
		}
	}
	if err = a.DB.BackupTo(filepath.Join(archive, "local.db")); err != nil {
		return nil, err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	if err = secret.WriteFile(a.file("migration-target.json"), b, 0o600); err != nil {
		return nil, err
	}
	// A crash during detach must not boot a fresh cluster or resume the old Raft
	// membership automatically. Retain the journal until all steps are verified.
	if err = a.markSetupPending("migration-detach", enrollPreview{ClusterID: r.ClusterID, PolicyID: r.PolicyID}); err != nil {
		return nil, err
	}
	a.Cfg.Removed = true
	if err = a.Cfg.Save(); err != nil {
		return nil, err
	}
	a.stopCluster(false)
	if err = os.Rename(a.Paths.Raft(), filepath.Join(archive, "raft")); err != nil {
		return nil, err
	}
	if err = os.Rename(a.stateCache(), filepath.Join(archive, "state.json")); err != nil {
		return nil, err
	}
	a.leaveLocal()
	if a.C() != nil || a.Cfg.ClusterID != "" {
		return nil, errors.New("source detach was incomplete; preserve the backup and recovery journal")
	}
	for _, f := range []string{"ca.pem", "node.pem", "node.key", "cluster.key"} {
		if _, err = os.Stat(a.file(f)); !os.IsNotExist(err) {
			return nil, errors.New("source identity still exists; recovery is required")
		}
	}
	if _, err = os.Stat(a.Paths.Raft()); !os.IsNotExist(err) {
		return nil, errors.New("old Raft files remain; recovery is required")
	}
	if _, err = os.Stat(a.stateCache()); !os.IsNotExist(err) {
		return nil, errors.New("old cluster state remains; recovery is required")
	}
	a.Cfg.Removed = false
	if err = a.Cfg.Save(); err != nil {
		return nil, err
	}
	if err = os.Remove(a.file("setup-pending.json")); err != nil {
		return nil, err
	}
	return map[string]any{"backup": name, "original": filepath.Base(archive), "destination": r, "next": "Run agcm setup or open this node's setup page and use the reviewed destination token. Independent creation is disabled."}, nil
}
func (a *App) migrationTarget() (*migrationTarget, error) {
	b, err := os.ReadFile(a.file("migration-target.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var t migrationTarget
	if err = json.Unmarshal(b, &t); err != nil {
		return nil, err
	}
	if strings.TrimSpace(t.ClusterID) == "" || strings.TrimSpace(t.PolicyID) == "" {
		return nil, errors.New("migration target is incomplete")
	}
	return &t, nil
}
func (a *App) migrationRoutes(need func(string, string, handler)) {
	need(model.RoleAdmin, "POST /migration/preview", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, e := body[migrationRequest](r)
		if e != nil {
			return nil, e
		}
		return a.migrationPreview(r.Context(), q)
	})
	need(model.RoleAdmin, "POST /migration/prepare", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		q, e := body[migrationRequest](r)
		if e != nil {
			return nil, e
		}
		return a.migrationPrepare(r.Context(), q)
	})
}
