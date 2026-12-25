package consensus

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/pki"
	"github.com/hashicorp/raft"
)

// One TCP port carries three protocols, separated by ALPN.
const (
	ProtoRaft   = "agcm-raft/1"
	ProtoRPC    = "agcm-rpc/1"
	ProtoEnroll = "agcm-enroll/1"
)

// Identity is this node's cluster credential.
type Identity struct {
	NodeID, ClusterID string
	CA                []byte
	Cert              tls.Certificate // leaf followed by the CA certificate
}

type connInfo struct{ id, fp string }

// Mux accepts mutually authenticated connections and dispatches them by ALPN.
type Mux struct {
	ln        net.Listener
	mu        sync.RWMutex
	ident     *Identity
	Authorize func(nodeID, fp string) error // membership check on top of the CA chain
	conns     map[net.Conn]connInfo
	raft, rpc chan net.Conn
	enroll    chan net.Conn
	done      chan struct{}
	once      sync.Once
}

func NewMux(ln net.Listener, authorize func(string, string) error) *Mux {
	m := &Mux{ln: ln, Authorize: authorize, conns: map[net.Conn]connInfo{}, raft: make(chan net.Conn), rpc: make(chan net.Conn), enroll: make(chan net.Conn), done: make(chan struct{})}
	go m.accept()
	return m
}

func (m *Mux) SetIdentity(i *Identity) { m.mu.Lock(); m.ident = i; m.mu.Unlock() }
func (m *Mux) Identity() *Identity     { m.mu.RLock(); defer m.mu.RUnlock(); return m.ident }
func (m *Mux) Close()                  { m.once.Do(func() { close(m.done); m.ln.Close(); m.DropConns(nil) }) }

func (m *Mux) serverConfig(h *tls.ClientHelloInfo) (*tls.Config, error) {
	i := m.Identity()
	if i == nil {
		return nil, errors.New("node does not belong to a cluster")
	}
	c := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{i.Cert}, NextProtos: []string{ProtoRaft, ProtoRPC, ProtoEnroll}, SessionTicketsDisabled: true}
	for _, p := range h.SupportedProtos {
		if p == ProtoEnroll && len(h.SupportedProtos) == 1 { // the joiner has no certificate yet; the token is checked by the handler
			c.NextProtos = []string{ProtoEnroll}
			return c, nil
		}
	}
	c.NextProtos = []string{ProtoRaft, ProtoRPC}
	c.ClientAuth = tls.RequireAnyClientCert
	c.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
		id, fp, err := pki.VerifyPeer(raw, i.CA, i.ClusterID, x509.ExtKeyUsageClientAuth)
		if err != nil {
			return err
		}
		return m.Authorize(id, fp)
	}
	return c, nil
}

func (m *Mux) accept() {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: m.serverConfig,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, errors.New("not ready") }}
	sem := make(chan struct{}, 64) // bounds unauthenticated handshakes
	for {
		c, err := m.ln.Accept()
		if err != nil {
			select {
			case <-m.done:
				return
			case <-time.After(200 * time.Millisecond):
				continue
			}
		}
		select {
		case sem <- struct{}{}:
		default:
			c.Close()
			continue
		}
		go func() {
			t := tls.Server(c, cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := t.HandshakeContext(ctx)
			cancel()
			<-sem
			if err != nil {
				c.Close()
				return
			}
			cs := t.ConnectionState()
			var to chan net.Conn
			switch cs.NegotiatedProtocol {
			case ProtoRaft:
				to = m.raft
			case ProtoRPC:
				to = m.rpc
			case ProtoEnroll:
				to = m.enroll
			default:
				t.Close()
				return
			}
			tc := &tracked{Conn: t, m: m}
			if len(cs.PeerCertificates) > 0 {
				p := cs.PeerCertificates[0]
				tc.Peer = p.Subject.CommonName
				m.mu.Lock()
				m.conns[tc] = connInfo{tc.Peer, pki.Fingerprint(p)}
				m.mu.Unlock()
			}
			select {
			case to <- tc:
			case <-m.done:
				tc.Close()
			}
		}()
	}
}

type tracked struct {
	net.Conn
	m    *Mux
	Peer string
}

func (t *tracked) Close() error {
	t.m.mu.Lock()
	delete(t.m.conns, t)
	t.m.mu.Unlock()
	return t.Conn.Close()
}

// PeerOf returns the authenticated node identifier behind a connection.
func PeerOf(c net.Conn) string {
	if t, ok := c.(*tracked); ok {
		return t.Peer
	}
	return ""
}

// DropConns closes live connections that are no longer authorized (nil closes all).
func (m *Mux) DropConns(ok func(id, fp string) error) {
	m.mu.RLock()
	var kill []net.Conn
	for c, i := range m.conns {
		if ok == nil || ok(i.id, i.fp) != nil {
			kill = append(kill, c)
		}
	}
	m.mu.RUnlock()
	for _, c := range kill {
		c.Close()
	}
}

// Dial opens an authenticated connection. When nodeID is set the peer must be that node.
func (m *Mux) Dial(ctx context.Context, addr, nodeID, proto string) (net.Conn, error) {
	i := m.Identity()
	if i == nil {
		return nil, errors.New("node does not belong to a cluster")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{i.Cert}, NextProtos: []string{proto}, ServerName: nodeID,
		InsecureSkipVerify: true, // replaced by the stricter check below: cluster CA, node identity and membership
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			id, fp, err := pki.VerifyPeer(raw, i.CA, i.ClusterID, x509.ExtKeyUsageServerAuth)
			if err != nil {
				return err
			}
			if nodeID != "" && id != nodeID {
				return errors.New("connected to an unexpected node")
			}
			return m.Authorize(id, fp)
		}}
	d := net.Dialer{Timeout: 5 * time.Second, KeepAlive: 15 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	t := tls.Client(c, cfg)
	hctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err = t.HandshakeContext(hctx); err != nil {
		c.Close()
		return nil, err
	}
	return t, nil
}

type chanListener struct {
	m  *Mux
	ch chan net.Conn
}

func (l chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.m.done:
		return nil, net.ErrClosed
	}
}
func (l chanListener) Close() error   { return nil }
func (l chanListener) Addr() net.Addr { return l.m.ln.Addr() }

func (m *Mux) RPCListener() net.Listener    { return chanListener{m, m.rpc} }
func (m *Mux) EnrollListener() net.Listener { return chanListener{m, m.enroll} }

type raftLayer struct {
	chanListener
	advertise net.Addr
}

func (l raftLayer) Addr() net.Addr { return l.advertise }
func (l raftLayer) Dial(a raft.ServerAddress, to time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), to)
	defer cancel()
	return l.m.Dial(ctx, string(a), "", ProtoRaft)
}

type strAddr string

func (strAddr) Network() string  { return "tcp" }
func (a strAddr) String() string { return string(a) }
