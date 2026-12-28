package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/platform"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/resolver"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/syncguard"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/vip"
)

func pemOf(i *consensus.Identity) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.Cert.Certificate[0]})
}

// SetupRequest describes a complete installation, interactive or unattended.
type SetupRequest struct {
	Mode           string `json:"mode"` // create or join
	ConfirmCreate  bool   `json:"confirmCreate"`
	JoinReview     string `json:"joinReview"`
	AGH            string `json:"agh"` // fresh or adopt
	NodeName       string `json:"nodeName"`
	Address        string `json:"address"` // address other nodes use
	ClusterName    string `json:"clusterName"`
	AdminUser      string `json:"adminUser"`
	AdminPassword  string `json:"adminPassword"`
	Token          string `json:"token"`
	JoinAddress    string `json:"joinAddress"` // overrides the addresses inside the token
	AcceptReplace  bool   `json:"acceptReplace"`
	AGHDir         string `json:"aghDir"`
	AGHURL         string `json:"aghUrl"`
	AGHUser        string `json:"aghUser"`
	AGHPassword    string `json:"aghPassword"`
	AGHWebHost     string `json:"aghWebHost"`
	AGHWebPort     int    `json:"aghWebPort"`
	DNSHost        string `json:"dnsHost"`
	DNSPort        int    `json:"dnsPort"`
	Resolver       bool   `json:"resolver"`    // install the local recursive resolver
	UseResolver    bool   `json:"useResolver"` // make it the only upstream
	Failover       bool   `json:"failover"`    // install Keepalived
	FixStub        bool   `json:"fixStub"`     // free port 53 from systemd-resolved
	RootHints      string `json:"rootHints"`
	TrustAnchor    string `json:"trustAnchor"`
	StartBlocklist bool   `json:"startBlocklist"`
}

type SetupStep struct {
	Name   string `json:"name"`
	Status string `json:"status"` // running, done, failed, undone
	Detail string `json:"detail,omitempty"`
}

type setupState struct {
	a     *App
	mu    sync.Mutex
	code  string
	busy  bool
	Steps []SetupStep
	Error string
	Done  bool
	log   *os.File
}

func newSetupState(a *App) *setupState { return &setupState{a: a} }

// announce creates the one-time code that proves access to this machine.
func (s *setupState) announce() {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.a.file("setup-code")
	if b, err := os.ReadFile(p); err == nil && len(b) >= 8 {
		s.code = strings.TrimSpace(string(b))
	} else {
		const al = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
		r := secret.Random(12)
		for i, x := range r {
			if i > 0 && i%4 == 0 {
				s.code += "-"
			}
			s.code += string(al[int(x)%len(al)])
		}
		_ = secret.WriteFile(p, []byte(s.code+"\n"), 0o600)
	}
	s.a.Log.Info("setup is waiting", "open", "https://"+net.JoinHostPort(platform.PrimaryIP(), fmt.Sprint(portOf(s.a.Cfg.MgmtListen, brand.DefaultMgmtPort))), "code file", p)
}

func (s *setupState) check(code string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.code != "" && secret.Equal(strings.ToUpper(strings.TrimSpace(code)), s.code)
}

func (s *setupState) step(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.Steps); n > 0 && s.Steps[n-1].Status == "running" {
		s.Steps[n-1].Status = "done"
	}
	s.Steps = append(s.Steps, SetupStep{Name: name, Status: "running"})
	s.write(name)
}
func (s *setupState) note(d string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.Steps); n > 0 {
		s.Steps[n-1].Detail = secret.RedactText(d)
	}
	s.write("  " + d)
}
func (s *setupState) write(l string) {
	if s.log != nil {
		fmt.Fprintf(s.log, "%s %s\n", time.Now().Format(time.RFC3339), secret.RedactText(l))
	}
}

// Inspection is everything the wizard needs to know about this machine.
type Inspection struct {
	OS         string               `json:"os"`
	Distro     string               `json:"distro"`
	Arch       string               `json:"arch"`
	Hostname   string               `json:"hostname"`
	Privileged bool                 `json:"privileged"`
	Services   bool                 `json:"services"`
	Memory     uint64               `json:"memory"`
	DiskFree   uint64               `json:"diskFree"`
	Addresses  []platform.IfaceAddr `json:"addresses"`
	Primary    string               `json:"primary"`
	AGH        agh.Found            `json:"agh"`
	Port53     string               `json:"port53"` // current owner, empty when free
	StubFix    bool                 `json:"stubFix"`
	WebPort    string               `json:"webPort"`
	Resolver   string               `json:"resolver"` // installed Unbound version
	VIP        bool                 `json:"vipPossible"`
	VIPReason  string               `json:"vipReason"`
	Warnings   []string             `json:"warnings"`
	Blockers   []string             `json:"blockers"`
}

func (a *App) inspect(ctx context.Context) Inspection {
	i := Inspection{OS: runtime.GOOS, Distro: platform.OSRelease().Name, Arch: platform.Arch(), Hostname: a.Cfg.NodeName, Privileged: platform.Privileged(), Services: platform.HasServices(),
		Memory: totalMem(), Addresses: platform.Addresses(), Primary: platform.PrimaryIP(), AGH: agh.Detect(ctx), Warnings: []string{}, Blockers: []string{}}
	if err := syncguard.Check(ctx); err != nil {
		i.Blockers = append(i.Blockers, err.Error())
	}
	i.DiskFree = freeDisk(a.Paths.Data)
	if busy, by := platform.PortBusy("0.0.0.0", 53); busy {
		if by == "" {
			by = "another program"
		}
		i.Port53 = by
		i.StubFix = strings.Contains(by, "systemd-resolve")
	}
	if busy, by := platform.PortBusy("0.0.0.0", brand.DefaultAGHPort); busy {
		i.WebPort = by + " "
	}
	if b := findUnbound(); b != "" {
		i.Resolver = (&resolver.Manager{Cfg: cfgWithBinary(b), Paths: a.Paths}).Version(ctx)
	}
	i.VIP = runtime.GOOS == "linux" && platform.HasServices()
	if !i.VIP {
		_, i.VIPReason = a.vip.Supported()
	}
	if !i.Privileged {
		i.Blockers = append(i.Blockers, "The service does not have administrative rights, so it cannot install or manage DNS components.")
	}
	if !i.Services {
		i.Blockers = append(i.Blockers, "This system has no supported service manager. systemd or Windows services are required.")
	}
	if i.DiskFree > 0 && i.DiskFree < 600<<20 {
		i.Blockers = append(i.Blockers, "At least 600 MB of free disk space is needed.")
	}
	if i.Memory < 400<<20 {
		i.Warnings = append(i.Warnings, "This machine has little memory. Use small filter lists.")
	}
	if i.Port53 != "" && !i.StubFix && !(i.AGH.Running && strings.Contains(strings.ToLower(i.Port53), "adguard")) {
		i.Warnings = append(i.Warnings, "Port 53 is used by "+i.Port53+". Stop that service before installing AdGuard Home.")
	}
	return i
}

type tokenBody struct {
	Addrs []string `json:"a"`
	CA    string   `json:"f"`
	ID    string   `json:"i"`
	Key   string   `json:"s"`
}

func encodeToken(t tokenBody) string {
	b, _ := json.Marshal(t)
	return brand.TokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}
func decodeToken(s string) (t tokenBody, err error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, brand.TokenPrefix) {
		return t, errors.New("that is not an enrollment token")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, brand.TokenPrefix))
	if err == nil {
		err = json.Unmarshal(b, &t)
	}
	if err != nil || t.CA == "" || t.ID == "" || t.Key == "" {
		return t, errors.New("the enrollment token is incomplete; copy it again")
	}
	return t, nil
}

type (
	enrollAsk struct {
		Seed               map[string]json.RawMessage `json:"seed,omitempty"`
		PreviewRevision    uint64                     `json:"previewRevision,omitempty"`
		ExpectedPolicyID   string                     `json:"expectedPolicyId,omitempty"`
		ExpectedPolicyName string                     `json:"expectedPolicyName,omitempty"`
		ExpectedNewPolicy  bool                       `json:"expectedNewPolicy,omitempty"`
		ExpectedClusterID  string                     `json:"expectedClusterId,omitempty"`
		ID                 string                     `json:"id"`
		Key                string                     `json:"key"`
		Node               *model.Node                `json:"node,omitempty"`
		CSR                string                     `json:"csr,omitempty"`
		Hosts              []string                   `json:"hosts,omitempty"`
		Version            string                     `json:"version"`
	}
	enrollPreview struct {
		NewPolicy   bool                       `json:"newPolicy"`
		PolicyID    string                     `json:"policyId"`
		PolicyName  string                     `json:"policyName"`
		ClusterID   string                     `json:"clusterId"`
		ClusterName string                     `json:"clusterName"`
		Nodes       []string                   `json:"nodes"`
		Revision    uint64                     `json:"revision"`
		Sections    map[string]json.RawMessage `json:"sections"`
		Version     string                     `json:"version"`
	}
	enrollReply struct {
		ClusterID  string            `json:"clusterId"`
		CA         string            `json:"ca"`
		Cert       string            `json:"cert"`
		ClusterKey []byte            `json:"clusterKey"`
		Members    map[string]string `json:"members"`
	}
)

// enrollHandler serves joining nodes. The peer is anonymous until its token is verified.
func (a *App) enrollHandler() http.Handler {
	m := http.NewServeMux()
	h := func(final bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			fail := func(code int, e error) {
				w.WriteHeader(code)
				_ = json.NewEncoder(w).Encode(rpcError{Error: e.Error()})
			}
			if !a.limiter.allow("enroll|"+clientIP(r), 10, time.Minute) {
				fail(429, errors.New("too many attempts; wait a minute"))
				return
			}
			var q enrollAsk
			if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&q); err != nil {
				fail(400, errors.New("invalid request"))
				return
			}
			var out any
			var err error
			a.read(func(s *model.State) {
				t := s.EnrollTokens[q.ID]
				if t == nil || !secret.Equal(t.Hash, secret.Hash(q.Key)) || t.UsedBy != "" || time.Now().After(t.ExpiresAt) {
					err = errors.New("the enrollment token is invalid, expired or already used")
					return
				}
				pol := s.Policy(t.PolicyID)
				if t.NewPolicyName != "" {
					pol = &model.DNSPolicy{ID: t.PolicyID, Name: t.NewPolicyName}
				}
				if pol == nil {
					err = errors.New("the token's DNS policy no longer exists")
					return
				}
				if (s.PolicyMode || len(s.Policies) > 0 || pol.ID != model.DefaultPolicyID) && !model.SupportsPolicies(q.Version) {
					err = errors.New("update the joining node to 1.1.0 or newer")
					return
				}
				if agh.AtLeast(q.Version, "1.1.8") {
					for _, n := range s.Nodes {
						if !agh.AtLeast(n.Version, "1.1.8") {
							err = errors.New("upgrade every destination cluster member to 1.1.8 or newer before enrollment")
							return
						}
					}
				}
				if !final {
					p := enrollPreview{ClusterID: s.Cluster.ID, ClusterName: s.Cluster.Name, Revision: pol.Revision, PolicyID: pol.ID, PolicyName: pol.Name, NewPolicy: t.NewPolicyName != "", Sections: map[string]json.RawMessage{}, Version: brand.Version}
					for _, n := range s.Nodes {
						p.Nodes = append(p.Nodes, n.Name)
					}
					slices.Sort(p.Nodes)
					for k, v := range pol.Sections {
						p.Sections[k] = v.Value
					}
					out = p
				}
			})
			if err != nil {
				a.event("security.enroll", "security", "warning", "An enrollment attempt was refused", "It came from "+clientIP(r)+".", clientIP(r))
				fail(403, err)
				return
			}
			if final {
				if out, err = a.enroll(r.Context(), q); err != nil {
					fail(422, err)
					return
				}
			}
			_ = json.NewEncoder(w).Encode(out)
		}
	}
	m.HandleFunc("POST /enroll/preview", h(false))
	m.HandleFunc("POST /enroll/complete", h(true))
	return m
}

func (a *App) enroll(ctx context.Context, q enrollAsk) (*enrollReply, error) {
	if a.retiring.Load() {
		return nil, errors.New("cluster retirement is in progress")
	}
	if agh.AtLeast(q.Version, "1.1.8") && (q.ExpectedClusterID == "" || q.ExpectedPolicyID == "" || q.ExpectedPolicyName == "") {
		return nil, errors.New("reviewed enrollment identity is required")
	}
	if !agh.AtLeast(q.Version, autoVIPVersion) {
		return nil, errors.New("update the joining node to version " + autoVIPVersion + " or newer before enrolling")
	}
	if q.Node == nil || !strings.HasPrefix(q.Node.ID, "node_") || len(q.Node.ID) != 21 {
		return nil, errors.New("the node identifier is missing")
	}
	n := q.Node
	n.Name = strings.TrimSpace(n.Name)
	if n.Name == "" || len(n.Name) > 64 {
		return nil, errors.New("a node name of up to 64 characters is required")
	}
	for _, x := range []string{n.ClusterAddr, n.MgmtAddr} {
		if h, _, err := net.SplitHostPort(x); err != nil || h == "" {
			return nil, errors.New("the node must report an address that other nodes can reach")
		}
	}
	var cl model.Cluster
	r := &enrollReply{Members: map[string]string{}, ClusterKey: a.ckey}
	a.read(func(s *model.State) {
		cl = s.Cluster
		for id, x := range s.Nodes {
			r.Members[id] = x.CertFP
		}
	})
	key, err := secret.Open(a.ckey, "ca", cl.CAKey)
	if err != nil {
		return nil, errors.New("this node cannot issue certificates")
	}
	crt, err := pki.SignCSR([]byte(cl.CACert), key, []byte(q.CSR), cl.ID, n.ID, q.Hosts)
	if err != nil {
		return nil, err
	}
	c, err := pki.ParseCert(crt)
	if err != nil {
		return nil, err
	}
	x := model.Node{ID: n.ID, Name: n.Name, ClusterAddr: n.ClusterAddr, MgmtAddr: n.MgmtAddr, OS: n.OS, Arch: n.Arch, Version: n.Version, VIPCapable: n.VIPCapable, VIPReason: n.VIPReason,
		CertFP: pki.Fingerprint(c), CertExpires: c.NotAfter, JoinedAt: time.Now().UTC(), LocalSections: []string{}}
	if len(q.Seed) > 0 {
		for _, section := range agh.Sections {
			if q.Seed[section.Key] == nil {
				return nil, fmt.Errorf("missing adopted section %s", section.Key)
			}
		}
		if q.Seed[resolverSection] == nil {
			return nil, errors.New("missing resolver policy")
		}
		for k, v := range q.Seed {
			n, e := normalizeSection(k, v)
			if e != nil {
				return nil, e
			}
			q.Seed[k] = n
		}
	}
	if _, err = a.propose(ctx, "node.enroll", who{Name: "enrollment", IP: hostOf(n.ClusterAddr)}, consensus.Enroll{TokenID: q.ID, Hash: secret.Hash(q.Key), Node: x, Seed: q.Seed, PreviewRevision: q.PreviewRevision, ExpectedPolicyID: q.ExpectedPolicyID, ExpectedPolicyName: q.ExpectedPolicyName, ExpectedNewPolicy: q.ExpectedNewPolicy, ExpectedClusterID: q.ExpectedClusterID}); err != nil {
		return nil, err
	}
	r.ClusterID, r.CA, r.Cert = cl.ID, cl.CACert, string(crt)
	return r, nil
}

// askCluster contacts a cluster that this node does not belong to. The token pins
// the cluster's certificate authority, so an impostor cannot receive the secret.
func askCluster(ctx context.Context, t tokenBody, override, path string, in, out any) (string, error) {
	addrs := t.Addrs
	if override != "" {
		if _, _, err := net.SplitHostPort(override); err != nil {
			override = net.JoinHostPort(override, fmt.Sprint(brand.DefaultClusterPort))
		}
		addrs = []string{override}
	}
	var last error = errors.New("the token contains no address; enter one")
	b, _ := json.Marshal(in)
	for _, ad := range addrs {
		tr := &http.Transport{DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{consensus.ProtoEnroll}, InsecureSkipVerify: true, // the pinned authority is verified instead
				VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error { return pki.VerifyPinned(raw, t.CA) }}}
			return d.DialContext(ctx, "tcp", ad)
		}}
		req, err := http.NewRequestWithContext(ctx, "POST", "https://cluster"+path, strings.NewReader(string(b)))
		if err != nil {
			return "", err
		}
		res, err := (&http.Client{Transport: tr, Timeout: 60 * time.Second}).Do(req)
		if err != nil {
			last = fmt.Errorf("%s: %w", ad, err)
			tr.CloseIdleConnections()
			if path == "/enroll/complete" {
				return ad, last
			}
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		res.Body.Close()
		tr.CloseIdleConnections()
		if res.StatusCode != 200 {
			var e rpcError
			_ = json.Unmarshal(body, &e)
			return ad, errors.New(e.Error)
		}
		return ad, json.Unmarshal(body, out)
	}
	return "", last
}

// Difference compares a local section with the value the cluster would apply.
type Difference struct {
	Section string          `json:"section"`
	Title   string          `json:"title"`
	Local   json.RawMessage `json:"local"`
	Cluster json.RawMessage `json:"cluster"`
}

// SetupJoinReview is returned to the wizard and bound to the final request.
type SetupJoinReview struct {
	ClusterID   string       `json:"clusterId"`
	ClusterName string       `json:"clusterName"`
	PolicyID    string       `json:"policyId"`
	PolicyName  string       `json:"policyName"`
	NewPolicy   bool         `json:"newPolicy"`
	Nodes       []string     `json:"nodes"`
	Revision    uint64       `json:"revision"`
	Address     string       `json:"address"`
	Differences []Difference `json:"differences"`
	Version     string       `json:"version"`
	Review      string       `json:"review"`
}

func validateSetupIntent(q SetupRequest) error {
	switch q.Mode {
	case "create":
		if !q.ConfirmCreate || strings.TrimSpace(q.Token) != "" || q.JoinAddress != "" || q.JoinReview != "" {
			return errors.New("explicitly confirm independent cluster creation without enrollment options")
		}
	case "join":
		if q.ConfirmCreate || strings.TrimSpace(q.Token) == "" || q.JoinReview == "" {
			return errors.New("choose and review an enrollment token before joining")
		}
	default:
		return errors.New("choose whether to create or join a cluster")
	}
	if q.AGH != "fresh" && q.AGH != "adopt" {
		return errors.New("choose a new or existing AdGuard Home")
	}
	return nil
}

func enrollmentReview(t tokenBody, p enrollPreview, diff []Difference) string {
	// Do not put a token secret, password or DNS configuration into the receipt itself.
	b, _ := json.Marshal(struct {
		TokenID, Authority string
		Preview            enrollPreview
		Differences        []Difference
	}{t.ID, t.CA, enrollPreview{ClusterID: p.ClusterID, ClusterName: p.ClusterName, PolicyID: p.PolicyID, PolicyName: p.PolicyName, NewPolicy: p.NewPolicy, Revision: p.Revision, Sections: p.Sections}, diff})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (a *App) previewJoin(ctx context.Context, q SetupRequest) (*SetupJoinReview, error) {
	review, _, _, err := a.reviewJoin(ctx, q)
	return review, err
}

func (a *App) reviewJoin(ctx context.Context, q SetupRequest) (*SetupJoinReview, tokenBody, enrollPreview, error) {
	t, err := decodeToken(q.Token)
	var p enrollPreview
	if err != nil {
		return nil, t, p, err
	}
	ad, err := askCluster(ctx, t, q.JoinAddress, "/enroll/preview", enrollAsk{ID: t.ID, Key: t.Key, Version: brand.Version}, &p)
	if err != nil {
		return nil, t, p, err
	}
	if p.ClusterID == "" || p.PolicyID == "" || p.PolicyName == "" {
		return nil, t, p, errors.New("the destination does not report an exact DNS policy identity; upgrade the destination cluster before enrollment")
	}
	diff := []Difference{}
	if q.AGH == "adopt" {
		if !isLocalURL(q.AGHURL) {
			return nil, t, p, errors.New("enter the local AdGuard Home web address")
		}
		local, err := agh.ReadAll(ctx, agh.New(q.AGHURL, q.AGHUser, q.AGHPassword))
		if err != nil {
			return nil, t, p, err
		}
		if !p.NewPolicy {
			for _, section := range agh.Sections {
				if w, ok := p.Sections[section.Key]; ok && string(w) != string(local[section.Key]) {
					diff = append(diff, Difference{section.Key, section.Title, local[section.Key], w})
				}
			}
		}
	}
	return &SetupJoinReview{ClusterID: p.ClusterID, ClusterName: p.ClusterName, PolicyID: p.PolicyID, PolicyName: p.PolicyName, NewPolicy: p.NewPolicy, Nodes: p.Nodes, Revision: p.Revision, Address: ad, Differences: diff, Version: p.Version, Review: enrollmentReview(t, p, diff)}, t, p, nil
}

func cfgWithBinary(b string) *nodecfgConfig { c := &nodecfgConfig{}; c.Resolver.Binary = b; return c }

// runSetup performs the installation and undoes its changes if any step fails.
func (a *App) reserveSetup() error {
	s := a.setup
	s.mu.Lock()
	if s.busy || s.Done || a.C() != nil || a.Cfg.ClusterID != "" || a.setupRecoveryRequired() || a.residualIdentity() {
		s.mu.Unlock()
		return errors.New("setup is already running or finished")
	}
	s.busy, s.Steps, s.Error = true, nil, ""
	s.log, _ = os.OpenFile(filepath.Join(a.Paths.Log, "setup.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	s.mu.Unlock()
	return nil
}

func (a *App) runSetup(ctx context.Context, q SetupRequest) (err error) {
	s := a.setup
	var undo []func()
	defer func() {
		s.mu.Lock()
		if err != nil {
			s.Error = secret.RedactText(err.Error())
			if n := len(s.Steps); n > 0 {
				s.Steps[n-1].Status = "failed"
			}
			s.write("FAILED: " + err.Error())
		} else {
			if n := len(s.Steps); n > 0 {
				s.Steps[n-1].Status = "done"
			}
			s.Done, s.code = true, ""
			os.Remove(a.file("setup-code"))
			s.write("finished")
		}
		l := s.log
		s.log = nil
		s.mu.Unlock()
		if err != nil && !a.setupRecoveryRequired() {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			s.mu.Lock()
			s.Steps = append(s.Steps, SetupStep{Name: "Changes undone", Status: "undone"})
			s.mu.Unlock()
		}
		if l != nil {
			l.Close()
		}
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()
	old, _ := json.Marshal(a.Cfg)
	undo = append(undo, func() {
		_ = json.Unmarshal(old, a.Cfg)
		_ = a.Cfg.Save()
	})

	s.step("Checking this machine")
	if a.setupRecoveryRequired() {
		return errors.New("an earlier setup reached cluster enrollment; recovery is required before another setup")
	}
	if err = validateSetupIntent(q); err != nil {
		return err
	}
	target, err := a.migrationTarget()
	if err != nil {
		return err
	}
	if target != nil && q.AGH != "adopt" {
		return errors.New("migration preserves the existing AdGuard Home; choose adoption")
	}
	if target != nil && q.Mode != "join" {
		return errors.New("this node is migrating; creating an independent cluster is not permitted")
	}
	in := a.inspect(ctx)
	if len(in.Blockers) > 0 {
		return errors.New(strings.Join(in.Blockers, " "))
	}
	if q.Address == "" {
		q.Address = in.Primary
	}
	if ip := net.ParseIP(q.Address); ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return errors.New("choose an address that other machines can reach")
	}
	if q.NodeName = strings.TrimSpace(q.NodeName); q.NodeName == "" {
		q.NodeName = in.Hostname
	}
	if len(q.NodeName) > 64 {
		return errors.New("the node name is too long")
	}
	var token tokenBody
	var preview enrollPreview
	if q.Mode == "create" {
		if q.ClusterName = strings.TrimSpace(q.ClusterName); q.ClusterName == "" {
			q.ClusterName = "Home DNS"
		}
		if err = validateUserName(q.AdminUser); err != nil {
			return err
		}
		if err = validatePassword(q.AdminPassword); err != nil {
			return err
		}
	} else {
		var review *SetupJoinReview
		review, token, preview, err = a.reviewJoin(ctx, q)
		if err != nil {
			return err
		}
		q.JoinAddress = review.Address
		if target != nil && (target.ClusterID != preview.ClusterID || target.PolicyID != preview.PolicyID || target.NewPolicy != preview.NewPolicy) {
			return errors.New("enrollment token does not match the saved migration target")
		}
		if review.Review != q.JoinReview {
			return errors.New("the destination policy or configuration changed; review the enrollment again")
		}
		if len(review.Differences) > 0 && !q.AcceptReplace {
			return errors.New("the selected policy would replace local DNS settings; review and accept the differences first")
		}
	}
	a.Cfg.NodeName = q.NodeName
	a.Cfg.ClusterAddr = net.JoinHostPort(q.Address, fmt.Sprint(portOf(a.Cfg.ClusterListen, brand.DefaultClusterPort)))
	a.Cfg.MgmtAddr = net.JoinHostPort(q.Address, fmt.Sprint(portOf(a.Cfg.MgmtListen, brand.DefaultMgmtPort)))

	// The resolver comes first, so AdGuard Home has a working upstream when it starts.
	if q.Resolver {
		s.step("Installing the recursive DNS resolver")
		if err = a.provisionResolver(ctx, q, &undo, s.note); err != nil {
			return err
		}
	}

	switch q.AGH {
	case "fresh":
		s.step("Installing AdGuard Home")
		if err = a.provisionAGH(ctx, q, in, &undo, s.note); err != nil {
			return err
		}
	case "adopt":
		s.step("Connecting to the existing AdGuard Home")
		if err = a.adoptAGH(ctx, q, in, s.note); err != nil {
			return err
		}
	default:
		return errors.New("choose a new or existing AdGuard Home")
	}
	c := a.client()
	local, err := agh.ReadAll(ctx, c)
	if err != nil {
		return err
	}
	if q.Failover && runtime.GOOS == "linux" {
		s.step("Installing address failover")
		if ferr := a.provisionVIP(ctx, s.note); ferr != nil { // optional: fixed addresses keep working
			s.note("Virtual addresses are not available on this node: " + ferr.Error())
		}
	}

	if q.Mode == "join" && q.AGH == "adopt" && !preview.NewPolicy && !q.AcceptReplace {
		for k, w := range preview.Sections {
			if v, ok := local[k]; ok && string(v) != string(w) {
				return errors.New("the cluster would replace settings on this node; review and accept the differences first")
			}
		}
	}
	// Persist before any operation that can commit cluster identity.
	if err = a.markSetupPending(q.Mode, preview); err != nil {
		return err
	}
	if q.Mode == "create" {
		s.step("Creating the cluster")
		err = a.createCluster(ctx, q, local)
	} else {
		s.step("Joining " + preview.ClusterName)
		var seed map[string]json.RawMessage
		if preview.NewPolicy {
			seed = local
			pol := resolver.Default()
			pol.LocalRecords = []resolver.Record{}
			seed[resolverSection] = agh.Canon(pol)
			if target != nil && len(target.SeedResolver) > 0 {
				seed[resolverSection] = target.SeedResolver
			} else if raw, e := os.ReadFile(a.file("detached-resolver-policy.json")); e == nil && json.Valid(raw) {
				seed[resolverSection] = json.RawMessage(raw)
			}
		}
		err = a.joinCluster(ctx, q, token, seed, preview)
	}
	if err != nil {
		return err
	}
	// Membership is committed. Preserve it if DNS or subsequent provisioning needs repair.

	s.step("Applying the cluster configuration")
	a.rec.kick()
	end := time.Now().Add(3 * time.Minute)
	for {
		st := a.rec.state()
		if st.Status == "synced" {
			break
		}
		if st.Error != "" {
			s.note(st.Error)
		}
		if st.Status == "partial" || time.Now().After(end) { // for example one list server is offline; retries continue
			return fmt.Errorf("membership established, but DNS configuration is not fully synchronized: %s", st.Error)
		}
		time.Sleep(500 * time.Millisecond)
	}
	s.step("Testing DNS")
	var derr error
	for i := 0; i < 20; i++ {
		if derr = dnsprobe.Health(ctx, a.Cfg.AGH.DNSAddr, a.healthFallback()); derr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if derr != nil {
		if q.Mode == "join" { // the node is enrolled; keep it so that it can be repaired from the interface
			s.note("DNS does not answer yet: " + derr.Error())
			return fmt.Errorf("node enrolled, but DNS does not answer yet; repair DNS before using this node: %w", derr)
		}
		return fmt.Errorf("DNS does not answer after installation: %w", derr)
	}
	s.note("DNS answered on " + a.Cfg.AGH.DNSAddr)
	return a.finishSetupRecovery(ctx)
}

func (a *App) createCluster(ctx context.Context, q SetupRequest, local map[string]json.RawMessage) error {
	id := secret.ID("cluster")
	if err := a.markSetupPending("create", enrollPreview{ClusterID: id, PolicyID: model.DefaultPolicyID}); err != nil {
		return err
	}
	ca, caKey, err := pki.NewCA(id, q.ClusterName)
	if err != nil {
		return err
	}
	csr, key, err := pki.NewCSR(a.Cfg.NodeID)
	if err != nil {
		return err
	}
	crt, err := pki.SignCSR(ca, caKey, csr, id, a.Cfg.NodeID, append(localHosts(), q.NodeName, q.Address))
	if err != nil {
		return err
	}
	ck := secret.Random(32)
	sealed, err := secret.Seal(ck, "ca", caKey)
	if err != nil {
		return err
	}
	if err = errors.Join(a.saveIdentity(ca, crt, key), secret.WriteFile(a.file("cluster.key"), ck, 0o600)); err != nil {
		return err
	}
	a.Cfg.ClusterID, a.Cfg.Removed, a.Cfg.Members = id, false, nil
	if err = a.Cfg.Save(); err != nil {
		return err
	}
	pol := resolver.Default()
	pol.LocalRecords = []resolver.Record{}
	sections := map[string]json.RawMessage{resolverSection: agh.Canon(pol)}
	for k, v := range local {
		if n, err := normalizeSection(k, v); err == nil {
			v = n
		}
		sections[k] = v
	}
	if q.UseResolver && a.Cfg.Resolver.Managed {
		var u agh.Upstreams
		_ = json.Unmarshal(local["upstreams"], &u)
		u.Upstream, u.Bootstrap, u.Fallback = []string{a.Cfg.Resolver.Addr}, []string{a.Cfg.Resolver.Addr}, []string{}
		if v, err := normalizeSection("upstreams", agh.Canon(u)); err == nil {
			sections["upstreams"] = v
		} else {
			return err
		}
	}
	if q.AGH == "fresh" {
		l := []agh.List{}
		if q.StartBlocklist {
			l = append(l, agh.List{Name: "AdGuard DNS filter", URL: "https://adguardteam.github.io/HostlistsRegistry/assets/filter_1.txt", Enabled: true})
		}
		sections["blocklists"] = agh.Canon(l)
	}
	c, _ := pki.ParseCert(crt)
	ok, why := a.vip.Supported()
	a.rec.reset()
	os.Remove(a.stateCache())
	if err = os.RemoveAll(a.Paths.Raft()); err != nil {
		return err
	}
	if err = a.startCluster(true); err != nil {
		return err
	}
	now := time.Now().UTC()
	b := consensus.Bootstrap{Cluster: model.Cluster{ID: id, Name: q.ClusterName, CreatedAt: now, Generation: 1, CACert: string(ca), CAKey: sealed},
		Node:     model.Node{ID: a.Cfg.NodeID, Name: q.NodeName, ClusterAddr: a.Cfg.ClusterAddr, MgmtAddr: a.Cfg.MgmtAddr, CertFP: pki.Fingerprint(c), CertExpires: c.NotAfter, Role: model.RoleVoter, JoinedAt: now, OS: runtime.GOOS, Arch: platform.Arch(), Version: brand.Version, VIPCapable: ok, VIPReason: why, LocalSections: []string{}},
		User:     model.User{Name: q.AdminUser, Role: model.RoleAdmin, PasswordHash: HashPassword(q.AdminPassword), CreatedAt: now},
		Sections: sections}
	for i := 0; ; i++ {
		if _, err = a.propose(ctx, "cluster.bootstrap", who{Name: q.AdminUser}, b); err == nil || i > 10 {
			return err
		}
		time.Sleep(time.Second)
	}
}

func (a *App) joinCluster(ctx context.Context, q SetupRequest, t tokenBody, seed map[string]json.RawMessage, preview enrollPreview) error {
	csr, key, err := pki.NewCSR(a.Cfg.NodeID)
	if err != nil {
		return err
	}
	ok, why := a.vip.Supported()
	n := model.Node{ID: a.Cfg.NodeID, Name: q.NodeName, ClusterAddr: a.Cfg.ClusterAddr, MgmtAddr: a.Cfg.MgmtAddr, OS: runtime.GOOS, Arch: platform.Arch(), Version: brand.Version, VIPCapable: ok, VIPReason: why}
	var r enrollReply
	if _, err = askCluster(ctx, t, q.JoinAddress, "/enroll/complete", enrollAsk{ID: t.ID, Key: t.Key, Node: &n, Seed: seed, PreviewRevision: preview.Revision, ExpectedPolicyID: preview.PolicyID, ExpectedPolicyName: preview.PolicyName, ExpectedNewPolicy: preview.NewPolicy, ExpectedClusterID: preview.ClusterID, CSR: string(csr), Hosts: append(localHosts(), q.NodeName, q.Address), Version: brand.Version}, &r); err != nil {
		return err
	}
	fp, err := pkiFingerprint(r.CA)
	if err != nil || fp != t.CA || r.ClusterID != preview.ClusterID || len(r.ClusterKey) != 32 {
		return errors.New("enrollment reply does not match the reviewed cluster identity")
	}
	if err = errors.Join(a.saveIdentity([]byte(r.CA), []byte(r.Cert), key), secret.WriteFile(a.file("cluster.key"), r.ClusterKey, 0o600)); err != nil {
		return err
	}
	a.Cfg.ClusterID, a.Cfg.Members, a.Cfg.Removed = r.ClusterID, r.Members, false
	if err = a.Cfg.Save(); err != nil {
		return err
	}
	a.rec.reset()
	os.Remove(a.stateCache())
	_ = a.DB.Exec("DELETE FROM audit") // history from an earlier cluster does not belong here
	if err = os.RemoveAll(a.Paths.Raft()); err != nil {
		return err
	}
	if err = a.startCluster(false); err != nil {
		return err
	}
	for i := 0; i < 240; i++ { // wait for the leader to send the replicated state
		ready := false
		mismatch := false
		a.read(func(s *model.State) {
			if s.Cluster.ID == "" || s.Nodes[a.Cfg.NodeID] == nil {
				return
			}
			pol := s.NodePolicy(a.Cfg.NodeID)
			ready = s.Cluster.ID == preview.ClusterID && pol != nil && pol.ID == preview.PolicyID
			mismatch = !ready
		})
		if mismatch {
			return errors.New("replicated membership does not match the reviewed cluster and policy; recovery is required")
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return errors.New("the cluster accepted this node but did not send its configuration; check that TCP port " + fmt.Sprint(portOf(a.Cfg.ClusterListen, brand.DefaultClusterPort)) + " is reachable on " + q.Address)
}

// leaveLocal forgets cluster membership on this machine. DNS keeps its last configuration.
func (a *App) leaveLocal() {
	var resolverSeed json.RawMessage
	a.read(func(s *model.State) {
		if pol := s.NodePolicy(a.Cfg.NodeID); pol != nil {
			resolverSeed = pol.Sections[resolverSection].Value
		}
	})
	if len(resolverSeed) > 0 {
		_ = secret.WriteFile(a.file("detached-resolver-policy.json"), resolverSeed, 0o600)
	}
	a.stopCluster(false)
	a.setFSM(nil)
	a.mux.SetIdentity(nil)
	a.mux.DropConns(nil)
	for _, f := range []string{"ca.pem", "node.pem", "node.key", "cluster.key"} {
		os.Remove(a.file(f))
	}
	_ = os.RemoveAll(a.Paths.Raft())
	os.Remove(a.stateCache())
	_ = a.DB.Exec("DELETE FROM sessions")
	_ = a.vip.Apply(context.Background(), vip.Input{})
	a.rec.reset()
	a.Cfg.ClusterID, a.Cfg.Members = "", nil
	a.Cfg.NodeID = secret.ID("node") // a removed identity is never reused
	_ = a.Cfg.Save()
	_ = a.loadCert()
	a.setup.mu.Lock()
	a.setup.Done = false
	a.setup.mu.Unlock()
	a.setup.announce()
}

func (a *App) rotateCert(ctx context.Context) error {
	csr, key, err := pki.NewCSR(a.Cfg.NodeID)
	if err != nil {
		return err
	}
	var cl model.Cluster
	a.read(func(s *model.State) { cl = s.Cluster })
	ck, err := secret.Open(a.ckey, "ca", cl.CAKey)
	if err != nil {
		return err
	}
	crt, err := pki.SignCSR([]byte(cl.CACert), ck, csr, cl.ID, a.Cfg.NodeID, append(localHosts(), a.Cfg.NodeName, hostOf(a.Cfg.ClusterAddr)))
	if err != nil {
		return err
	}
	c, err := pki.ParseCert(crt)
	if err != nil {
		return err
	}
	fp := pki.Fingerprint(c)
	// Both certificates are valid until every node has learned the new one.
	if _, err = a.propose(ctx, "node.patch", system, consensus.NodePatch{ID: a.Cfg.NodeID, CertFP: &fp, CertExpires: &c.NotAfter}); err != nil {
		return err
	}
	time.Sleep(3 * time.Second)
	if err = a.saveIdentity([]byte(cl.CACert), crt, key); err != nil {
		return err
	}
	i, err := a.identity()
	if err != nil {
		return err
	}
	a.mux.SetIdentity(i)
	_ = a.loadCert()
	a.rpcc.CloseIdleConnections()
	go func() {
		time.Sleep(2 * time.Minute)
		c, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		_, _ = a.propose(c, "node.patch", system, consensus.NodePatch{ID: a.Cfg.NodeID, DropPrevCert: true})
	}()
	return nil
}

// A journal is retained across service restarts whenever cluster creation or
// enrollment might have committed. It contains no token secret or password.
func (a *App) setupRecoveryRequired() bool {
	_, err := os.Stat(a.file("setup-pending.json"))
	return !os.IsNotExist(err)
}

func (a *App) markSetupPending(mode string, p enrollPreview) error {
	b, err := json.Marshal(map[string]string{"mode": mode, "clusterId": p.ClusterID, "policyId": p.PolicyID, "nodeId": a.Cfg.NodeID})
	if err != nil {
		return err
	}
	return secret.WriteFile(a.file("setup-pending.json"), b, 0o600)
}

func (a *App) setupMembershipVerified() (verified bool) {
	if a.C() == nil {
		return false
	}
	identity, err := a.identity()
	if err != nil {
		return false
	}
	ca, err := pki.ParseCert(identity.CA)
	if err != nil {
		return false
	}
	leaf, err := x509.ParseCertificate(identity.Cert.Certificate[0])
	if err != nil {
		return false
	}
	fp := pki.Fingerprint(leaf)
	a.read(func(s *model.State) {
		n := s.Nodes[a.Cfg.NodeID]
		expected, e := pkiFingerprint(s.Cluster.CACert)
		verified = e == nil && expected == pki.Fingerprint(ca) && s.Cluster.ID != "" && s.Cluster.ID == a.Cfg.ClusterID && n != nil && (n.CertFP == fp || n.PrevCertFP == fp) && s.NodePolicy(a.Cfg.NodeID) != nil
	})
	return
}
func (a *App) residualIdentity() bool {
	if a.Cfg.ClusterID != "" {
		return false
	}
	for _, f := range []string{"ca.pem", "node.pem", "node.key", "cluster.key"} {
		if _, err := os.Stat(a.file(f)); !os.IsNotExist(err) {
			return true
		}
	}
	return false
}

func (a *App) finishSetupRecovery(ctx context.Context) error {
	b, err := os.ReadFile(a.file("setup-pending.json"))
	if err != nil {
		return err
	}
	var m map[string]string
	if err = json.Unmarshal(b, &m); err != nil {
		return err
	}
	matched := false
	var revision uint64
	a.read(func(s *model.State) {
		pol := s.NodePolicy(a.Cfg.NodeID)
		matched = m["nodeId"] == a.Cfg.NodeID && m["clusterId"] == s.Cluster.ID && s.Cluster.ID == a.Cfg.ClusterID && pol != nil && pol.ID == m["policyId"]
		if pol != nil {
			revision = pol.Revision
		}
	})
	if !matched || !a.setupMembershipVerified() {
		return errors.New("local membership does not match the saved enrollment intent")
	}
	if st := a.rec.state(); st.Status != "synced" || model.PolicyID(st.PolicyID) != m["policyId"] || st.Revision != revision {
		return errors.New("DNS settings are not synchronized yet")
	}
	if err = dnsprobe.Health(ctx, a.Cfg.AGH.DNSAddr, a.healthFallback()); err != nil {
		return err
	}
	if err = os.Remove(a.file("detached-resolver-policy.json")); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err = os.Remove(a.file("migration-target.json")); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err = os.Remove(a.file("setup-pending.json")); err != nil {
		return err
	}
	return nil
}
