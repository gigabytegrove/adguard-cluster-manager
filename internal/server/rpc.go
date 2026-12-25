package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
)

type peerKey struct{}
type rpcFn func(ctx context.Context, peer string, in json.RawMessage) (any, error)

var errUnreachable = errors.New("the node cannot be reached")

type rpcError struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

func quiet() *log.Logger { return log.New(io.Discard, "", 0) }

func (a *App) dialPeer(ctx context.Context, _, addr string) (net.Conn, error) {
	id := hostOf(addr)
	to := ""
	a.read(func(s *model.State) {
		if n := s.Nodes[id]; n != nil {
			to = n.ClusterAddr
		}
	})
	if to == "" {
		return nil, errors.New("unknown node")
	}
	return a.mux.Dial(ctx, to, id, consensus.ProtoRPC)
}

func handle[I any](fn func(ctx context.Context, peer string, in I) (any, error)) rpcFn {
	return func(ctx context.Context, peer string, raw json.RawMessage) (any, error) {
		var in I
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
		}
		return fn(ctx, peer, in)
	}
}

// call runs a method on a node, locally when the node is this one.
func (a *App) call(ctx context.Context, node, method string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	if node == a.Cfg.NodeID {
		fn := a.methods[method]
		if fn == nil {
			return errors.New("unknown method")
		}
		r, err := fn(ctx, node, b)
		if err != nil || out == nil {
			return err
		}
		b, _ = json.Marshal(r)
		return json.Unmarshal(b, out)
	}
	if _, ok := ctx.Deadline(); !ok {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		ctx = c
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+node+"/rpc/"+method, bytes.NewReader(b))
	if err != nil {
		return err
	}
	res, err := a.rpcc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, errors.Unwrap(err))
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var e rpcError
		if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&e) != nil || e.Error == "" {
			return fmt.Errorf("the node answered %s", res.Status)
		}
		switch e.Code {
		case "noleader":
			return consensus.ErrNoLeader
		case "conflict":
			return fmt.Errorf("%w%s", consensus.ErrConflict, "")
		case "notfound":
			return consensus.ErrNotFound
		}
		return errors.New(e.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 256<<20)).Decode(out)
}

func (a *App) rpcHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /rpc/{method}", func(w http.ResponseWriter, r *http.Request) {
		peer, _ := r.Context().Value(peerKey{}).(string)
		fn := a.methods[r.PathValue("method")]
		w.Header().Set("Content-Type", "application/json")
		if peer == "" || fn == nil {
			w.WriteHeader(404)
			_ = json.NewEncoder(w).Encode(rpcError{Error: "this node does not support that request; update it"})
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		var out any
		if err == nil {
			out, err = fn(r.Context(), peer, b)
		}
		if err != nil {
			e := rpcError{Error: err.Error()}
			switch {
			case errors.Is(err, consensus.ErrNoLeader):
				e.Code = "noleader"
			case errors.Is(err, consensus.ErrConflict):
				e.Code = "conflict"
			case errors.Is(err, consensus.ErrNotFound):
				e.Code = "notfound"
			}
			w.WriteHeader(422)
			_ = json.NewEncoder(w).Encode(e)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	m.HandleFunc("GET /rpc-stream/queries", func(w http.ResponseWriter, r *http.Request) {
		f, ok := w.(http.Flusher)
		if !ok {
			return
		}
		ch, stop := a.hub.queries()
		defer stop()
		a.uiSeen.Store(time.Now().UnixMilli())
		w.WriteHeader(200)
		f.Flush()
		enc := json.NewEncoder(w)
		for t := time.NewTicker(10 * time.Second); ; {
			select {
			case <-r.Context().Done():
				t.Stop()
				return
			case <-a.ctx.Done():
				return
			case q := <-ch:
				if enc.Encode(q) != nil {
					return
				}
			case <-t.C:
				a.uiSeen.Store(time.Now().UnixMilli())
				if _, err := io.WriteString(w, "\n"); err != nil {
					return
				}
			}
			f.Flush()
		}
	})
	return m
}

// Reply is one node's answer to a cluster-wide question. A failed node is always
// reported, so missing data is never mistaken for zero activity.
type Reply[T any] struct {
	Node  string `json:"node"`
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Data  T      `json:"data"`
}

func (a *App) nodeIDs() []string {
	ids := []string{}
	a.read(func(s *model.State) {
		for k := range s.Nodes {
			ids = append(ids, k)
		}
	})
	sort.Strings(ids)
	return ids
}

func fan[T any](a *App, ctx context.Context, only []string, method string, in any) []Reply[T] {
	ids := a.nodeIDs()
	if len(only) > 0 {
		keep := ids[:0:0]
		for _, i := range ids {
			for _, o := range only {
				if i == o {
					keep = append(keep, i)
				}
			}
		}
		ids = keep
	}
	out := make([]Reply[T], len(ids))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, id := range ids {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			r := Reply[T]{Node: id, Name: a.nodeName(id)}
			wait := 12 * time.Second
			if a.knownDown(id) { // a dead node must not slow every page down
				wait = 1500 * time.Millisecond
			}
			c, cancel := context.WithTimeout(ctx, wait)
			defer cancel()
			if err := a.call(c, id, method, in, &r.Data); err != nil {
				r.Error = err.Error()
			} else {
				r.OK = true
			}
			out[i] = r
		})
	}
	wg.Wait()
	return out
}

// peerTable caches the last status received from each node.
type peerTable struct {
	mu  sync.RWMutex
	m   map[string]PeerState
	fsm *consensus.FSM
}

type PeerState struct {
	Live   *Live  `json:"live"`
	At     int64  `json:"at"` // when the status was received
	Error  string `json:"error,omitempty"`
	RTT    int64  `json:"rttUs"`
	SkewMs int64  `json:"skewMs"`
	Fails  int    `json:"-"`
}

const staleAfter = 20 * time.Second

func (a *App) peerState(id string) (PeerState, bool) {
	if id == a.Cfg.NodeID {
		if l := a.live.Load(); l != nil {
			return PeerState{Live: l, At: l.TS}, time.Since(time.UnixMilli(l.TS)) < 2*staleAfter
		}
		return PeerState{}, false
	}
	a.peers.mu.RLock()
	defer a.peers.mu.RUnlock()
	p, ok := a.peers.m[id]
	return p, ok && p.Error == "" && time.Since(time.UnixMilli(p.At)) < staleAfter
}

// knownDown reports a node whose latest status request failed.
func (a *App) knownDown(id string) bool {
	a.peers.mu.RLock()
	defer a.peers.mu.RUnlock()
	return id != a.Cfg.NodeID && a.peers.m[id].Error != ""
}

func (a *App) peerHealthy(id string) bool { _, ok := a.peerState(id); return ok }

func (a *App) pollPeers(ctx context.Context) {
	var wg sync.WaitGroup
	ids := a.nodeIDs()
	for _, id := range ids {
		if id == a.Cfg.NodeID {
			continue
		}
		wg.Go(func() {
			c, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			t0 := time.Now()
			var l Live
			err := a.call(c, id, "status", nil, &l)
			rtt := time.Since(t0)
			a.peers.mu.Lock()
			defer a.peers.mu.Unlock()
			if a.peers.m == nil {
				a.peers.m = map[string]PeerState{}
			}
			p := a.peers.m[id]
			if err != nil {
				p.Error = err.Error()
				p.Fails++
			} else {
				p = PeerState{Live: &l, At: time.Now().UnixMilli(), RTT: rtt.Microseconds(), SkewMs: l.Now - t0.Add(rtt/2).UnixMilli()}
			}
			a.peers.m[id] = p
		})
	}
	wg.Wait()
	a.peers.mu.Lock()
	for id := range a.peers.m {
		found := false
		for _, x := range ids {
			found = found || x == id
		}
		if !found {
			delete(a.peers.m, id)
		}
	}
	a.peers.mu.Unlock()
}
