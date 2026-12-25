package consensus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/raft"
	raftboltdb "github.com/hashicorp/raft-boltdb/v2"
)

var ErrNoLeader = errors.New("the cluster has no leader, so changes are paused; DNS keeps working with the last configuration")

type Cluster struct {
	NodeID  string
	FSM     *FSM
	raft    *raft.Raft
	store   *raftboltdb.BoltStore
	trans   *raft.NetworkTransport
	Forward func(ctx context.Context, leaderID string, c Command) (Result, error)
	Healthy func(nodeID string) bool
	log     *slog.Logger
}

func raftConfig(id string, w io.Writer) *raft.Config {
	c := raft.DefaultConfig()
	c.LocalID = raft.ServerID(id)
	// Relaxed timings keep slow ARM boards from causing needless elections.
	c.HeartbeatTimeout, c.ElectionTimeout, c.LeaderLeaseTimeout = 2*time.Second, 2*time.Second, time.Second
	c.CommitTimeout = 250 * time.Millisecond
	c.SnapshotThreshold, c.SnapshotInterval, c.TrailingLogs = 1024, 2*time.Minute, 512
	c.NoLegacyTelemetry = true
	c.Logger = hclog.New(&hclog.LoggerOptions{Name: "raft", Level: hclog.Warn, Output: w})
	return c
}

func openStores(dir string) (*raftboltdb.BoltStore, raft.SnapshotStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	st, err := raftboltdb.New(raftboltdb.Options{Path: filepath.Join(dir, "raft.db"), MsgpackUseNewTimeFormat: true})
	if err != nil {
		return nil, nil, fmt.Errorf("open consensus store: %w", err)
	}
	sn, err := raft.NewFileSnapshotStore(dir, 3, io.Discard)
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return st, sn, nil
}

// Start opens the consensus store and joins the raft group. When bootstrap is
// set, a new single-node group is created; this happens only in explicit setup.
func Start(nodeID, dir, advertise string, m *Mux, fsm *FSM, bootstrap bool, log *slog.Logger) (*Cluster, error) {
	st, sn, err := openStores(dir)
	if err != nil {
		return nil, err
	}
	w := hclog.DefaultOutput
	tr := raft.NewNetworkTransportWithConfig(&raft.NetworkTransportConfig{Stream: raftLayer{chanListener{m, m.raft}, strAddr(advertise)}, MaxPool: 3, Timeout: 10 * time.Second,
		Logger: hclog.New(&hclog.LoggerOptions{Name: "raft-net", Level: hclog.Error, Output: w}), MsgpackUseNewTimeFormat: true})
	cfg := raftConfig(nodeID, w)
	if bootstrap {
		if err = raft.BootstrapCluster(cfg, st, st, sn, tr, raft.Configuration{Servers: []raft.Server{{ID: raft.ServerID(nodeID), Address: raft.ServerAddress(advertise)}}}); err != nil {
			st.Close()
			return nil, err
		}
	}
	r, err := raft.NewRaft(cfg, fsm, st, st, sn, tr)
	if err != nil {
		st.Close()
		return nil, err
	}
	return &Cluster{NodeID: nodeID, FSM: fsm, raft: r, store: st, trans: tr, log: log}, nil
}

func (c *Cluster) Stop() {
	_ = c.raft.Shutdown().Error()
	c.trans.Close()
	c.store.Close()
}

func (c *Cluster) IsLeader() bool { return c.raft.State() == raft.Leader }
func (c *Cluster) Leader() string {
	_, id := c.raft.LeaderWithID()
	return string(id)
}
func (c *Cluster) LeaderCh() <-chan bool { return c.raft.LeaderCh() }

type Info struct {
	State        string    `json:"state"`
	Term         string    `json:"term"`
	LastIndex    uint64    `json:"lastIndex"`
	AppliedIndex uint64    `json:"appliedIndex"`
	CommitIndex  uint64    `json:"commitIndex"`
	LastContact  time.Time `json:"lastContact"`
	Snapshot     string    `json:"lastSnapshotIndex"`
}

func (c *Cluster) Info() Info {
	s := c.raft.Stats()
	return Info{State: c.raft.State().String(), Term: s["term"], LastIndex: c.raft.LastIndex(), AppliedIndex: c.raft.AppliedIndex(), CommitIndex: c.raft.CommitIndex(), LastContact: c.raft.LastContact(), Snapshot: s["last_snapshot_index"]}
}

// Propose commits a change through the leader and waits until this node has applied it.
func (c *Cluster) Propose(ctx context.Context, op, actor, ip string, data any) (json.RawMessage, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	cmd := Command{Op: op, Actor: actor, Node: c.NodeID, IP: ip, At: time.Now().UTC(), Data: b}
	var res Result
	for try := 0; ; try++ {
		if c.IsLeader() {
			res, err = c.ApplyLocal(cmd)
		} else if l := c.Leader(); l != "" {
			res, err = c.Forward(ctx, l, cmd)
		} else {
			err = ErrNoLeader
		}
		// Only "no leader" outcomes are retried: those are known not to have been applied.
		if err == nil || try >= 8 || !(errors.Is(err, ErrNoLeader)) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if err != nil {
		return nil, err
	}
	for i := 0; i < 100 && c.raft.AppliedIndex() < res.Index; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	return res.Data, nil
}

// ApplyLocal commits on this node, which must be the leader.
func (c *Cluster) ApplyLocal(cmd Command) (Result, error) {
	b, err := json.Marshal(cmd)
	if err != nil {
		return Result{}, err
	}
	f := c.raft.Apply(b, 10*time.Second)
	if err = f.Error(); err != nil {
		if errors.Is(err, raft.ErrNotLeader) || errors.Is(err, raft.ErrRaftShutdown) || errors.Is(err, raft.ErrLeadershipTransferInProgress) {
			return Result{}, ErrNoLeader
		}
		return Result{}, fmt.Errorf("the change could not be confirmed by a majority of voting nodes: %w", err)
	}
	r, ok := f.Response().(reply)
	if !ok {
		return Result{}, errors.New("unexpected consensus reply")
	}
	if r.err != nil {
		return Result{Index: f.Index()}, r.err
	}
	d, _ := json.Marshal(r.data)
	return Result{Index: f.Index(), Data: d}, nil
}

func (c *Cluster) Servers() map[string]raft.Server {
	out := map[string]raft.Server{}
	f := c.raft.GetConfiguration()
	if f.Error() == nil {
		for _, s := range f.Configuration().Servers {
			out[string(s.ID)] = s
		}
	}
	return out
}

func (c *Cluster) Transfer(id string) error {
	if !c.IsLeader() {
		return ErrNoLeader
	}
	if id == "" {
		return c.raft.LeadershipTransfer().Error()
	}
	s, ok := c.Servers()[id]
	if !ok || s.Suffrage != raft.Voter {
		return errors.New("only a voting member can become the leader")
	}
	return c.raft.LeadershipTransferToServer(s.ID, s.Address).Error()
}

func (c *Cluster) Barrier() error  { return c.raft.Barrier(10 * time.Second).Error() }
func (c *Cluster) Snapshot() error { return c.raft.Snapshot().Error() }

// TargetVoters is the safe automatic voter count: odd, and at most five.
// Two nodes keep one voter, because two voters would stop writes when either failed.
func TargetVoters(nodes int) int {
	if nodes >= 5 {
		return 5
	}
	if nodes%2 == 0 {
		return max(1, nodes-1)
	}
	return nodes
}

// BalanceRoles chooses at most one role change for nodes that are not pinned.
func BalanceRoles(st *model.State, leader string, healthy func(string) bool) (id, role string) {
	ids := make([]string, 0, len(st.Nodes))
	for k := range st.Nodes {
		ids = append(ids, k)
	}
	sort.Slice(ids, func(i, j int) bool { return st.Nodes[ids[i]].JoinedAt.Before(st.Nodes[ids[j]].JoinedAt) })
	v, want := st.Voters(), TargetVoters(len(ids))
	if v < want {
		var ready []string
		for _, k := range ids {
			if n := st.Nodes[k]; n.Role == model.RoleNonVoter && !n.RolePinned && healthy(k) {
				ready = append(ready, k)
			}
		}
		// Moving from an odd count passes through an even one, so wait until enough nodes are ready.
		if v+len(ready) >= want || (v%2 == 0 && len(ready) > 0) {
			return ready[0], model.RoleVoter
		}
	}
	if v > want {
		for pass := 0; pass < 2; pass++ {
			for i := len(ids) - 1; i >= 0; i-- {
				n := st.Nodes[ids[i]]
				if n.Role == model.RoleVoter && !n.RolePinned && ids[i] != leader && (pass == 1 || !healthy(ids[i])) {
					return ids[i], model.RoleNonVoter
				}
			}
		}
	}
	return "", ""
}

// Converge makes the raft configuration match the replicated node list. Leader only.
func (c *Cluster) Converge() error {
	if !c.IsLeader() {
		return nil
	}
	want := map[string]model.Node{}
	c.FSM.Read(func(s *model.State) {
		for k, n := range s.Nodes {
			want[k] = *n
		}
	})
	if len(want) == 0 {
		return nil
	}
	have := c.Servers()
	for id, n := range want {
		h, ok := have[id]
		addr := raft.ServerAddress(n.ClusterAddr)
		voter := n.Role == model.RoleVoter
		switch {
		case !ok && voter && !c.Healthy(id):
			// An unreachable new voter would raise the quorum without helping it.
			if err := c.raft.AddNonvoter(raft.ServerID(id), addr, 0, 10*time.Second).Error(); err != nil {
				return err
			}
		case !ok || h.Address != addr || (h.Suffrage == raft.Voter) != voter:
			var err error
			if voter {
				if ok && h.Suffrage != raft.Voter && !c.Healthy(id) {
					continue
				}
				err = c.raft.AddVoter(raft.ServerID(id), addr, 0, 10*time.Second).Error()
			} else if ok && h.Suffrage == raft.Voter {
				if id == c.NodeID { // hand over before demoting ourselves
					return c.raft.LeadershipTransfer().Error()
				}
				if err = c.raft.DemoteVoter(raft.ServerID(id), 0, 10*time.Second).Error(); err == nil && h.Address != addr {
					err = c.raft.AddNonvoter(raft.ServerID(id), addr, 0, 10*time.Second).Error()
				}
			} else {
				err = c.raft.AddNonvoter(raft.ServerID(id), addr, 0, 10*time.Second).Error()
			}
			if err != nil {
				return err
			}
		}
	}
	for id := range have {
		if _, ok := want[id]; !ok {
			if id == c.NodeID {
				return c.raft.LeadershipTransfer().Error()
			}
			if err := c.raft.RemoveServer(raft.ServerID(id), 0, 10*time.Second).Error(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Recover rebuilds a single-voter cluster from this node's data after a permanent
// loss of quorum. Every other member is revoked, so a returning old majority can
// never authenticate against the recovered cluster.
func Recover(nodeID, dir, advertise string, now time.Time) (*model.State, error) {
	st, sn, err := openStores(dir)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	fsm := NewFSM("", nil)
	_, tr := raft.NewInmemTransport(raft.ServerAddress(advertise))
	conf := raft.Configuration{Servers: []raft.Server{{ID: raft.ServerID(nodeID), Address: raft.ServerAddress(advertise)}}}
	d, _ := json.Marshal(Key{ID: nodeID})
	cmd, _ := json.Marshal(Command{Op: "cluster.recover", Actor: "recovery", Node: nodeID, At: now, Data: d})
	last, err := st.LastIndex()
	if err != nil {
		return nil, err
	}
	if snaps, _ := sn.List(); len(snaps) > 0 && snaps[0].Index > last {
		last = snaps[0].Index
	}
	if last == 0 {
		return nil, errors.New("no consensus data was found on this node")
	}
	term := uint64(1)
	var l raft.Log
	if st.GetLog(last, &l) == nil {
		term = l.Term
	} else if snaps, _ := sn.List(); len(snaps) > 0 {
		term = snaps[0].Term
	}
	if err = st.StoreLog(&raft.Log{Index: last + 1, Term: term, Type: raft.LogCommand, Data: cmd}); err != nil {
		return nil, err
	}
	if err = raft.RecoverCluster(raftConfig(nodeID, io.Discard), fsm, st, st, sn, tr, conf); err != nil {
		return nil, err
	}
	return fsm.Copy(), nil
}
