// Package server is the cluster manager service: node lifecycle, peer calls,
// reconciliation, monitoring and the administration API.
package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/nodecfg"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/resolver"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/security"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

type App struct {
	Paths platform.Paths
	Cfg   *nodecfg.Config
	DB    *store.DB
	Log   *slog.Logger

	key            []byte // protects secrets that belong to this machine
	ckey           []byte // protects secrets inside the replicated state
	mux            *consensus.Mux
	cl             atomic.Pointer[consensus.Cluster]
	clMu           sync.Mutex
	clStop         context.CancelFunc
	vip            vip.Backend
	res            *resolver.Manager
	hub            *hub
	rec            *reconciler
	det            *security.Detector
	rpcc           *http.Client
	methods        map[string]rpcFn
	peers          peerTable
	live           atomic.Pointer[Live]
	uiSeen         atomic.Int64
	setup          *setupState
	ctx            context.Context
	cancel         context.CancelFunc
	applied        applyQueue
	revSeen        sync.Map // policy and revision → time received
	cert           atomic.Pointer[tls.Certificate]
	http           *http.Server
	limiter        *limiter
	notifier       *notifier
	discovered     discoveryTable
	updates        updateInfo
	releaseTargets releaseTargetCache
	planBusy       atomic.Bool
	retiring       atomic.Bool
	migrationMu    sync.RWMutex
	bak            sync.Mutex
	joining        sync.Mutex
}

func New(p platform.Paths, log *slog.Logger) (*App, error) {
	for _, d := range []string{p.Config, p.Data, p.Run, p.Log, p.Backups()} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return nil, err
		}
	}
	platform.Protect(p)
	cfg, err := nodecfg.Load(p.Config)
	if err != nil {
		return nil, fmt.Errorf("read node settings: %w", err)
	}
	key, err := secret.LoadOrCreateKey(filepath.Join(p.Config, "local.key"))
	if err != nil {
		return nil, err
	}
	db, err := store.Open(p.DB())
	if err != nil {
		return nil, fmt.Errorf("open local database: %w", err)
	}
	a := &App{Paths: p, Cfg: cfg, DB: db, Log: log, key: key, hub: newHub(), det: security.NewDetector(), limiter: newLimiter()}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.res = &resolver.Manager{Cfg: cfg, Paths: p, Mem: totalMem()}
	a.vip = vip.New(p)
	a.rec = newReconciler(a)
	a.notifier = newNotifier(a)
	a.setup = newSetupState(a)
	a.registerRPC()
	if db.Recovered != "" {
		log.Warn("damaged local database was replaced", "saved", db.Recovered)
		a.event("system.database", "system", "warning", "The local history database was damaged and has been replaced", "The damaged file was kept as "+filepath.Base(db.Recovered)+". Cluster configuration was not affected.", "")
	}
	return a, nil
}

// Run serves until the context ends.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.Cfg.ClusterListen)
	if err != nil {
		return fmt.Errorf("cluster port: %w", err)
	}
	a.mux = consensus.NewMux(ln, a.authorizePeer)
	a.rpcc = &http.Client{Transport: &http.Transport{DialTLSContext: a.dialPeer, MaxIdleConnsPerHost: 2, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 10 * time.Minute}}
	rpc := &http.Server{Handler: a.rpcHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, ErrorLog: quiet(),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, peerKey{}, consensus.PeerOf(c))
		}}
	enroll := &http.Server{Handler: a.enrollHandler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: quiet()}
	go rpc.Serve(a.mux.RPCListener())
	go enroll.Serve(a.mux.EnrollListener())
	if err = a.loadCert(); err != nil {
		return err
	}
	mln, err := net.Listen("tcp", a.Cfg.MgmtListen)
	if err != nil {
		return fmt.Errorf("web interface port: %w", err)
	}
	a.http = &http.Server{Handler: a.webHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quiet(),
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return a.cert.Load(), nil }}}
	go a.http.ServeTLS(mln, "", "")
	a.Log.Info("web interface ready", "address", mln.Addr().String(), "version", brand.Version)

	if a.Cfg.ClusterID != "" && !a.Cfg.Removed {
		if err = a.startCluster(false); err != nil {
			// DNS does not depend on this service, so stay up and show the problem.
			a.Log.Error("cluster data could not be opened", "error", err)
			a.event("cluster.start", "cluster", "critical", "Cluster data could not be opened", err.Error(), "")
		}
	} else {
		a.setup.announce()
	}
	go a.discoveryLoop()
	go a.healthLoop()
	go a.maintenanceLoop()
	<-ctx.Done()
	a.cancel()
	sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
	defer c()
	_ = a.http.Shutdown(sctx)
	a.stopCluster(true)
	a.mux.Close()
	a.DB.Close()
	return nil
}

func (a *App) file(n string) string { return filepath.Join(a.Paths.Config, n) }

func (a *App) loadCert() error {
	defer a.writeLocalAccess()
	if a.Cfg.TLSCert != "" {
		c, err := tls.LoadX509KeyPair(a.Cfg.TLSCert, a.Cfg.TLSKey)
		if err == nil {
			a.cert.Store(&c)
			return nil
		}
		a.Log.Error("the custom web certificate could not be loaded; using the built-in one", "error", err)
	}
	if i, err := a.identity(); err == nil {
		a.cert.Store(&i.Cert)
		return nil
	}
	c, err := pki.SelfSigned(append(localHosts(), a.Cfg.NodeName))
	if err != nil {
		return err
	}
	a.cert.Store(&c)
	return nil
}

func localHosts() []string {
	out := []string{"localhost", "127.0.0.1", "::1"}
	for _, i := range platform.Addresses() {
		out = append(out, i.Address)
	}
	return out
}

func (a *App) identity() (*consensus.Identity, error) {
	ca, err := os.ReadFile(a.file("ca.pem"))
	if err != nil {
		return nil, err
	}
	crt, err := os.ReadFile(a.file("node.pem"))
	if err != nil {
		return nil, err
	}
	key, err := os.ReadFile(a.file("node.key"))
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(append(append([]byte{}, crt...), ca...), key)
	if err != nil {
		return nil, err
	}
	return &consensus.Identity{NodeID: a.Cfg.NodeID, ClusterID: a.Cfg.ClusterID, CA: ca, Cert: pair}, nil
}

func (a *App) saveIdentity(ca, crt, key []byte) error {
	return errors.Join(secret.WriteFile(a.file("ca.pem"), ca, 0o644), secret.WriteFile(a.file("node.pem"), crt, 0o644), secret.WriteFile(a.file("node.key"), key, 0o600))
}

// C returns the running cluster, or nil before setup.
func (a *App) C() *consensus.Cluster { return a.cl.Load() }

func (a *App) startCluster(bootstrap bool) error {
	a.clMu.Lock()
	defer a.clMu.Unlock()
	if a.cl.Load() != nil {
		return errors.New("the cluster is already running on this node")
	}
	i, err := a.identity()
	if err != nil {
		return err
	}
	if a.ckey, err = os.ReadFile(a.file("cluster.key")); err != nil {
		return err
	}
	a.mux.SetIdentity(i)
	_ = a.loadCert()
	a.applied.start(a)
	fsm := consensus.NewFSM(a.stateCache(), a.applied.push)
	a.setFSM(fsm)
	c, err := consensus.Start(a.Cfg.NodeID, a.Paths.Raft(), a.Cfg.ClusterAddr, a.mux, fsm, bootstrap, a.Log)
	if err != nil {
		a.setFSM(nil)
		return err
	}
	c.Forward = func(ctx context.Context, leader string, cmd consensus.Command) (r consensus.Result, err error) {
		err = a.call(ctx, leader, "propose", cmd, &r)
		if err != nil && errors.Is(err, errUnreachable) {
			err = fmt.Errorf("%w (the leader did not answer)", err)
		}
		return
	}
	c.Healthy = a.peerHealthy
	a.cl.Store(c)
	ctx, stop := context.WithCancel(a.ctx)
	saved := make(chan struct{})
	go func() { fsm.Persist(ctx.Done()); close(saved) }()
	a.clStop = func() { stop(); <-saved }
	go a.leaderLoop(ctx, c)
	go a.watchCluster(ctx, c)
	go a.peerLoop(ctx)
	go a.rec.run(ctx)
	go a.vipLoop(ctx)
	go a.queryLoop(ctx)
	go a.metricLoop(ctx)
	go a.resolverHistoryLoop(ctx)
	return nil
}

func (a *App) stateCache() string { return filepath.Join(a.Paths.Data, "state.json") }

func (a *App) stopCluster(handover bool) {
	a.clMu.Lock()
	defer a.clMu.Unlock()
	c := a.cl.Swap(nil)
	if c == nil {
		return
	}
	if handover && c.IsLeader() && len(c.Servers()) > 1 {
		_ = c.Transfer("")
	}
	a.clStop()
	c.Stop()
}

var fsmMu sync.RWMutex

func (a *App) setFSM(f *consensus.FSM) { fsmMu.Lock(); a.peers.fsm = f; fsmMu.Unlock() }
func (a *App) fsm() *consensus.FSM     { fsmMu.RLock(); defer fsmMu.RUnlock(); return a.peers.fsm }

// read gives fn the replicated state; it is a no-op before setup.
func (a *App) read(fn func(*model.State)) {
	if f := a.fsm(); f != nil {
		f.Read(fn)
	}
}

func (a *App) settings() (s model.Settings) {
	s = model.DefaultSettings()
	a.read(func(st *model.State) {
		if st.Cluster.ID != "" {
			s = st.Settings
		}
	})
	return
}

func (a *App) nodeName(id string) (n string) {
	n = id
	a.read(func(s *model.State) {
		if x := s.Nodes[id]; x != nil {
			n = x.Name
		}
	})
	return
}

// authorizePeer is the membership check applied to every peer connection.
func (a *App) authorizePeer(id, fp string) error {
	err := errors.New("this node is not a member of the cluster")
	known := false
	a.read(func(s *model.State) {
		if s.Cluster.ID == "" {
			return
		}
		known = true
		if _, bad := s.Revoked[fp]; bad {
			err = errors.New("this certificate has been revoked")
			return
		}
		if n := s.Nodes[id]; n != nil && fp != "" && (n.CertFP == fp || n.PrevCertFP == fp) {
			err = nil
		}
	})
	if !known && a.Cfg.Members[id] == fp && fp != "" { // consensus data has not arrived yet
		return nil
	}
	return err
}

var errNoCluster = errors.New("this node has not been set up yet")

func (a *App) propose(ctx context.Context, op string, w who, data any) (json.RawMessage, error) {
	a.migrationMu.RLock()
	defer a.migrationMu.RUnlock()
	if a.retiring.Load() {
		return nil, errors.New("cluster retirement is in progress")
	}
	c := a.C()
	if c == nil {
		return nil, errNoCluster
	}
	return c.Propose(ctx, op, w.Name, w.IP, data)
}

type who struct{ Name, IP string }

var system = who{Name: "system"}

// client returns an API client for the local AdGuard Home.
func (a *App) client() *agh.Client {
	p, _ := secret.Open(a.key, "agh", a.Cfg.AGH.PassSealed)
	return agh.New(a.Cfg.AGH.URL, a.Cfg.AGH.User, string(p))
}

func (a *App) setAGHPassword(p string) error {
	s, err := secret.Seal(a.key, "agh", []byte(p))
	if err == nil {
		a.Cfg.AGH.PassSealed = s
	}
	return err
}

// healthFallback is empty when the health zone is answered by the managed resolver.
func (a *App) healthFallback() string {
	if a.Cfg.Resolver.Managed && a.usesLocalResolver() {
		return ""
	}
	return "example.com"
}

func (a *App) usesLocalResolver() (yes bool) {
	port := a.Cfg.Resolver.Addr
	a.read(func(s *model.State) {
		v, _, ok := s.Desired(a.Cfg.NodeID, "upstreams")
		if !ok {
			return
		}
		var u agh.Upstreams
		_ = json.Unmarshal(v, &u)
		for _, x := range u.Upstream {
			yes = yes || x == port || x == "udp://"+port || x == "tcp://"+port
		}
		yes = yes && len(u.Upstream) == 1
	})
	return
}

// applyQueue hands committed commands to slower local work without blocking raft.
type applyQueue struct {
	mu   sync.Mutex
	q    []appliedCmd
	wake chan struct{}
	once sync.Once
}
type appliedCmd struct {
	index uint64
	c     consensus.Command
	err   error
}

func (q *applyQueue) push(i uint64, c consensus.Command, err error) {
	q.mu.Lock()
	q.q = append(q.q, appliedCmd{i, c, err})
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *applyQueue) start(a *App) {
	q.once.Do(func() {
		q.wake = make(chan struct{}, 1)
		go func() {
			for {
				select {
				case <-a.ctx.Done():
					return
				case <-q.wake:
				}
				q.mu.Lock()
				l := q.q
				q.q = nil
				q.mu.Unlock()
				for _, x := range l {
					a.onApplied(x)
				}
			}
		}()
	})
}

var quietOps = map[string]bool{"status.ack": true, "snapshot.restore": true, "plan.put": true}

func (a *App) onApplied(x appliedCmd) {
	op := x.c.Op
	if !quietOps[op] {
		_ = a.DB.AddAudit(store.Audit{Index: int64(x.index), TS: x.c.At.UnixMilli(), Actor: x.c.Actor, Node: x.c.Node, IP: x.c.IP, Op: op, Detail: auditDetail(x.c), Error: errText(x.err)})
	}
	if x.err != nil {
		return
	}
	switch {
	case op == "config.propose" || op == "cluster.bootstrap" || op == "snapshot.restore" || strings.HasPrefix(op, "policy."):
		a.read(func(s *model.State) {
			if p := s.NodePolicy(a.Cfg.NodeID); p != nil {
				a.revSeen.LoadOrStore(fmt.Sprintf("%s:%d", p.ID, p.Revision), time.Now())
			}
		})
		a.rec.kick()
		a.kickVIP()
		a.hub.send("config", nil)
		if strings.HasPrefix(op, "policy.") {
			a.hub.send("cluster", nil)
		}
	case strings.HasPrefix(op, "override.") || strings.HasPrefix(op, "pending."):
		a.rec.kick()
		a.hub.send("config", nil)
	case strings.HasPrefix(op, "network."):
		a.kickVIP()
		a.hub.send("cluster", nil)
	case strings.HasPrefix(op, "node.") || strings.HasPrefix(op, "vip.") || op == "cluster.recover":
		a.mux.DropConns(a.authorizePeer)
		a.kickVIP()
		a.rec.kick()
		a.hub.send("cluster", nil)
	case op == "status.ack":
		a.kickVIP()
		a.hub.send("sync", nil)
	case op == "plan.put":
		a.hub.send("update", nil)
	default:
		a.hub.send("settings", nil)
	}
	if op == "node.enroll" || op == "node.remove" {
		var p struct {
			ID   string `json:"id"`
			Node model.Node
		}
		_ = json.Unmarshal(x.c.Data, &p)
		if time.Since(x.c.At) < time.Minute && a.C() != nil && a.C().IsLeader() {
			// The log is replayed after a restart; the identifier keeps the event unique.
			e := store.Event{ID: fmt.Sprintf("ev_log%d", x.index), TS: x.c.At.UnixMilli(), Kind: "node.joined", Class: "cluster", Severity: "info", Title: p.Node.Name + " joined the cluster", Subject: p.Node.ID}
			if op == "node.remove" {
				e.Kind, e.Title, e.Detail, e.Subject = "node.removed", "A node was removed and its access revoked", p.ID, p.ID
			}
			a.emit(e)
		}
	}
}

func auditDetail(c consensus.Command) string {
	b := secret.RedactJSON(c.Data)
	switch c.Op {
	case "config.propose": // values are kept in the revision history
		var p consensus.Propose
		_ = json.Unmarshal(c.Data, &p)
		k := []string{}
		for s := range p.Changes {
			k = append(k, s)
		}
		b, _ = json.Marshal(map[string]any{"sections": k, "message": p.Message, "source": p.Source, "policyId": model.PolicyID(p.PolicyID)})
	case "policy.put":
		var p consensus.PolicyPut
		_ = json.Unmarshal(c.Data, &p)
		b, _ = json.Marshal(map[string]any{"id": p.ID, "name": p.Name, "source": p.Source, "rename": p.Rename})
	case "node.enroll":
		var p struct{ Node model.Node }
		_ = json.Unmarshal(c.Data, &p)
		b, _ = json.Marshal(map[string]any{"id": p.Node.ID, "name": p.Node.Name, "policyId": model.PolicyID(p.Node.PolicyID)})
	case "cluster.bootstrap":
		return ""
	}
	if len(b) > 4000 {
		return string(b[:4000]) + "…"
	}
	return string(b)
}

func errText(e error) string {
	if e == nil {
		return ""
	}
	return e.Error()
}

func hostOf(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return h
}
func portOf(addr string, def int) int {
	_, p, err := net.SplitHostPort(addr)
	if n, e := strconv.Atoi(p); err == nil && e == nil {
		return n
	}
	return def
}
