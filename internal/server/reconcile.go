package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/consensus"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/resolver"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/secret"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

const resolverSection = "resolver"

// mark remembers what this node last saw and wanted for a section. Comparing it
// with the current value separates our own changes from edits made directly in
// AdGuard Home, which is what prevents synchronization loops.
type mark struct {
	Seen string `json:"seen"` // hash of the value on the node after our last action
	Want string `json:"want"` // hash of the value the cluster asked for then
}

type SyncState struct {
	PolicyID string            `json:"policyId,omitempty"`
	Revision uint64            `json:"revision"` // newest revision fully applied
	Target   uint64            `json:"target"`
	Status   string            `json:"status"` // synced, applying, held, failed, partial, unreachable
	Error    string            `json:"error,omitempty"`
	At       int64             `json:"at"`
	Sections map[string]string `json:"sections"` // per-section state
	Retry    int64             `json:"retryAt,omitempty"`
}

type reconciler struct {
	a        *App
	wake     chan struct{}
	mu       sync.Mutex // one reconciliation at a time
	stMu     sync.RWMutex
	st       SyncState
	marks    map[string]mark
	fails    int
	lastAck  model.ApplyStatus
	policyID string
}

func newReconciler(a *App) *reconciler {
	r := &reconciler{a: a, wake: make(chan struct{}, 1), marks: map[string]mark{}, st: SyncState{Status: "waiting", Sections: map[string]string{}}}
	a.DB.Get("marks", &r.marks)
	a.DB.Get("marksPolicy", &r.policyID)
	return r
}

func (r *reconciler) kick() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}
func (r *reconciler) state() SyncState { r.stMu.RLock(); defer r.stMu.RUnlock(); return r.st }
func (r *reconciler) reset() {
	r.mu.Lock()
	r.marks = map[string]mark{}
	r.lastAck = model.ApplyStatus{}
	r.policyID = ""
	r.publish(SyncState{Status: "waiting", Sections: map[string]string{}})
	_ = r.a.DB.Set("marksPolicy", r.policyID)
	_ = r.a.DB.Set("marks", r.marks)
	r.mu.Unlock()
}

func (r *reconciler) run(ctx context.Context) {
	delay := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
			time.Sleep(150 * time.Millisecond) // let a burst of changes settle
		case <-time.After(delay):
		}
		err := r.once(ctx)
		delay = time.Duration(max(5, r.a.settings().ReconcileSeconds)) * time.Second
		if err != nil {
			r.fails++
			delay = min(5*time.Minute, 5*time.Second<<min(r.fails-1, 6))
			r.stMu.Lock()
			r.st.Retry = time.Now().Add(delay).UnixMilli()
			r.stMu.Unlock()
		} else {
			r.fails = 0
		}
	}
}

func hash(b json.RawMessage) string { return secret.Hash(string(b)) }

type action struct {
	key       string
	cur, want json.RawMessage
	kind      string
}

// Decision is the outcome for one section.
type Decision string

const (
	InSync   Decision = "in sync"
	Apply    Decision = "apply"
	Restore  Decision = "restore"
	Import   Decision = "import"
	Drift    Decision = "drift"
	Conflict Decision = "conflict"
)

// Decide is the complete drift policy as a pure function.
func Decide(m mark, known bool, cur, want, policy string, p *model.Pending) Decision {
	if cur == want {
		return InSync
	}
	if !known || cur == m.Seen { // nobody touched this node since we last did
		return Apply
	}
	if p != nil && p.Status == "rejected" && p.LocalHash == cur {
		return Restore
	}
	switch {
	case policy == model.PolicyRestore:
		return Restore
	case want != m.Want: // the cluster and the node both changed
		return Conflict
	case policy == model.PolicyImport:
		return Import
	}
	return Drift
}

func (r *reconciler) once(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.a
	if a.Cfg.AGH.URL == "" {
		return nil
	}
	var (
		want     = map[string]json.RawMessage{}
		over     = map[string]bool{}
		secRev   = map[string]uint64{}
		pend     = map[string]*model.Pending{}
		local    []string
		target   uint64
		rev      model.Revision
		policy   string
		me       = a.Cfg.NodeID
		present  bool
		policyID string
	)
	a.read(func(s *model.State) {
		n := s.Nodes[me]
		if n == nil {
			return
		}
		pol := s.NodePolicy(me)
		if pol == nil {
			return
		}
		policyID = pol.ID
		present, target, policy = true, pol.Revision, s.Settings.DriftPolicy
		local = slices.Clone(n.LocalSections)
		for k := range pol.Sections {
			v, o, _ := s.Desired(me, k)
			want[k], over[k], secRev[k] = v, o, pol.Sections[k].Revision
		}
		for _, p := range s.Pending {
			if p.Node == me {
				x := *p
				pend[p.Section] = &x
			}
		}
		if len(pol.History) > 0 {
			rev = pol.History[len(pol.History)-1]
		}
	})
	if !present || target == 0 {
		return nil
	}
	if model.PolicyID(r.policyID) != policyID {
		r.marks = map[string]mark{}
		r.lastAck = model.ApplyStatus{}
		_ = a.DB.Set("marks", r.marks)
	}
	r.policyID = policyID
	_ = a.DB.Set("marksPolicy", policyID)
	// Pre-1.0.1 clusters may have stored private PTR enabled without an
	// explicit upstream. Apply the same portable policy used for new saves,
	// including per-node overrides, instead of inheriting the OS resolver.
	if raw := want["upstreams"]; raw != nil {
		var u agh.Upstreams
		if json.Unmarshal(raw, &u) == nil && u.PrivatePTR {
			if v, err := normalizeSection("upstreams", raw); err == nil {
				want["upstreams"] = v
			}
		}
	}
	c := a.client()
	cur, err := agh.ReadAll(ctx, c)
	if err != nil {
		r.publish(SyncState{Revision: r.state().Revision, Target: target, Status: "unreachable", Error: err.Error(), Sections: r.state().Sections})
		return err
	}
	if a.Cfg.Resolver.Managed && want[resolverSection] != nil {
		var p resolver.Policy
		_ = json.Unmarshal(want[resolverSection], &p)
		cur[resolverSection] = json.RawMessage(`"changed outside the cluster manager"`)
		if a.res.InSync(p) {
			cur[resolverSection] = want[resolverSection]
		} else if m, ok := r.marks[resolverSection]; ok && m.Want == hash(want[resolverSection]) {
			m.Seen = hash(cur[resolverSection]) // the resolver file always follows the cluster
			r.marks[resolverSection] = m
		} else {
			delete(r.marks, resolverSection)
		}
	}
	states := map[string]string{}
	var todo []action
	var held []string
	var failure error
	imported := false
	keys := []string{resolverSection}
	for _, s := range agh.Sections {
		keys = append(keys, s.Key)
	}
	for _, k := range keys {
		w, okW := want[k]
		v, okC := cur[k]
		if !okW || !okC {
			continue
		}
		if slices.Contains(local, k) {
			states[k] = "managed locally"
			r.marks[k] = mark{hash(v), hash(w)}
			continue
		}
		m, known := r.marks[k]
		p := pend[k]
		ch, wh := hash(v), hash(w)
		switch d := Decide(m, known, ch, wh, policy, p); d {
		case InSync:
			states[k] = "in sync"
			if over[k] {
				states[k] = "node override"
			}
			r.marks[k] = mark{ch, wh}
			if p != nil && p.Status == "open" { // someone restored the value by hand
				_, _ = a.propose(ctx, "pending.clear", system, consensus.Key{ID: p.ID})
			}
		case Apply:
			todo = append(todo, action{k, v, w, "apply"})
		case Restore:
			todo = append(todo, action{k, v, w, "restore"})
		case Import:
			if err := r.importLocal(ctx, k, v, over[k], secRev[k]); err != nil {
				if !errors.Is(err, consensus.ErrConflict) {
					failure = err
				}
				states[k] = "waiting to import"
				held = append(held, k)
				continue
			}
			states[k] = "imported"
			r.marks[k] = mark{ch, ch}
			imported = true // a newer revision now exists; the next round acknowledges it
		case Drift, Conflict:
			kind := map[Decision]string{Drift: "drift", Conflict: "conflict"}[d]
			states[k] = map[Decision]string{Drift: "changed locally, waiting for review", Conflict: "conflict, waiting for review"}[d]
			held = append(held, k)
			if p == nil || p.Status != "open" || p.LocalHash != ch || p.ClusterRev != secRev[k] {
				_, err := a.propose(ctx, "pending.put", system, model.Pending{PolicyID: policyID, ID: secret.ID("chg"), Node: me, Section: k, Kind: kind, DetectedAt: time.Now().UTC(), LocalValue: v, LocalHash: ch, ClusterValue: w, ClusterRev: secRev[k]})
				if err != nil {
					failure = err
				} else {
					a.event("config."+kind, "sync", "warning", a.Cfg.NodeName+": "+title(k)+" was changed directly in AdGuard Home", map[string]string{"drift": "Review the change on the Synchronization page.", "conflict": "The cluster value also changed, so nothing was overwritten. Choose which value to keep on the Synchronization page."}[kind], k)
				}
			}
		}
	}
	_ = a.DB.Set("marks", r.marks)
	if len(todo) == 0 {
		if imported {
			r.kick()
			return failure
		}
		status := "synced"
		if len(held) > 0 {
			status = "held"
		}
		st := SyncState{Revision: target, Target: target, Status: status, Sections: states}
		if failure != nil {
			st.Error = failure.Error()
		}
		r.publish(st)
		r.ack(ctx, st, "", 0)
		return failure
	}
	return r.apply(ctx, c, todo, states, len(held) > 0, target, rev)
}

func title(k string) string {
	if k == resolverSection {
		return "Recursive resolver"
	}
	if s := agh.Find(k); s != nil {
		return s.Title
	}
	return k
}

func (r *reconciler) importLocal(ctx context.Context, k string, v json.RawMessage, override bool, base uint64) error {
	if override {
		_, err := r.a.propose(ctx, "override.put", system, consensus.Override{PolicyID: r.policyID, Node: r.a.Cfg.NodeID, Section: k, Value: v})
		return err
	}
	_, err := r.a.propose(ctx, "config.propose", who{Name: "AdGuard Home on " + r.a.Cfg.NodeName}, consensus.Propose{PolicyID: r.policyID, ExpectedNode: r.a.Cfg.NodeID, Base: map[string]uint64{k: base}, Changes: map[string]json.RawMessage{k: v},
		Message: title(k) + " imported from " + r.a.Cfg.NodeName, Source: "import"})
	if err == nil {
		now := time.Now().UnixMilli()
		_ = r.a.DB.SaveSync(&store.SyncTx{PolicyID: r.policyID, ID: secret.ID("tx"), Origin: r.a.Cfg.NodeID, Node: r.a.Cfg.NodeID, Kind: "import", Started: now, Ended: now, Status: "applied", Attempt: 1, Sections: []string{k}, Message: "Direct change imported into the cluster", Actor: "system",
			Stages: []store.Stage{{Name: "detected", At: now}, {Name: "committed", At: now}}, Diffs: []store.SyncDiff{{Section: k, After: redacted(v), Verified: redacted(v), Result: "imported"}}})
		r.a.event("config.import", "sync", "info", title(k)+" was changed on "+r.a.Cfg.NodeName+" and imported", "", k)
	}
	return err
}

func redacted(v json.RawMessage) string { return string(secret.RedactJSON(v)) }

func (r *reconciler) apply(ctx context.Context, c *agh.Client, todo []action, states map[string]string, held bool, target uint64, rev model.Revision) error {
	a := r.a
	r.publish(SyncState{Revision: r.state().Revision, Target: target, Status: "applying", Sections: states})
	now := time.Now()
	tx := &store.SyncTx{PolicyID: r.policyID, ID: secret.ID("tx"), Revision: rev.Revision, Origin: rev.Origin, Node: a.Cfg.NodeID, Kind: "apply", Started: now.UnixMilli(), Attempt: r.fails + 1, Message: rev.Message, Actor: rev.By}
	if v, ok := a.revSeen.Load(fmt.Sprintf("%s:%d", r.policyID, rev.Revision)); ok {
		tx.Stages = append(tx.Stages, store.Stage{Name: "proposed", At: rev.Proposed.UnixMilli()}, store.Stage{Name: "validated", At: rev.Proposed.UnixMilli()}, store.Stage{Name: "committed", At: rev.At.UnixMilli()}, store.Stage{Name: "received", At: v.(time.Time).UnixMilli()})
	}
	stage := func(n string) {
		tx.Stages = append(tx.Stages, store.Stage{Name: n, At: time.Now().UnixMilli()})
		_ = a.DB.SaveSync(tx)
		a.hub.send("sync", nil)
	}
	for _, x := range todo {
		tx.Sections = append(tx.Sections, x.key)
		if x.kind == "restore" {
			tx.Kind = "restore"
		}
	}
	tx.Status = "applying"
	stage("applying")
	rec := func(o store.SyncOp) { tx.Ops = append(tx.Ops, o) }
	var errs []error
	partial := false
	for _, x := range todo {
		d := store.SyncDiff{Section: x.key, Before: redacted(x.cur), After: redacted(x.want), Result: "applied"}
		var err error
		if x.key == resolverSection {
			var p resolver.Policy
			if err = json.Unmarshal(x.want, &p); err == nil {
				err = a.res.Apply(ctx, p, rec)
			}
			if err == nil {
				d.Verified = d.After
				r.marks[x.key] = mark{hash(x.want), hash(x.want)}
			} else {
				d.Result = "failed"
				r.marks[x.key] = mark{hash(x.cur), hash(x.want)}
			}
		} else {
			s := agh.Find(x.key)
			cc := c.With(x.key, rec)
			err = s.Apply(ctx, cc, x.cur, x.want)
			got, rerr := s.Read(ctx, cc)
			g := agh.Canon(got)
			if rerr != nil {
				err = errors.Join(err, rerr)
			} else {
				d.Verified = redacted(g)
				if err == nil && string(g) != string(x.want) {
					err = errors.New("AdGuard Home accepted the change but reports a different value")
				}
			}
			switch {
			case err == nil:
			case rerr == nil && (x.key == "blocklists" || x.key == "allowlists") && string(g) != string(x.cur):
				d.Result, partial = "partial", true // lists that could be downloaded stay active
			case rerr == nil && string(g) != string(x.cur):
				d.Result = "rolled back"
				if e := s.Apply(ctx, cc, g, x.cur); e != nil {
					d.Result = "failed"
				}
				if back, e := s.Read(ctx, cc); e == nil {
					g = agh.Canon(back)
				}
			default:
				d.Result = "failed"
			}
			if rerr == nil {
				r.marks[x.key] = mark{hash(g), hash(x.want)}
			}
		}
		states[x.key] = "in sync"
		if err != nil {
			d.Error = secret.RedactText(err.Error())
			states[x.key] = d.Result + ": " + d.Error
			errs = append(errs, fmt.Errorf("%s: %s", title(x.key), d.Error))
		}
		tx.Diffs = append(tx.Diffs, d)
	}
	_ = a.DB.Set("marks", r.marks)
	stage("verified")
	st := SyncState{Revision: target, Target: target, Status: "synced", Sections: states}
	tx.Status = "applied"
	err := errors.Join(errs...)
	if err != nil {
		st.Revision, st.Error, st.Status, tx.Status = r.state().Revision, strings.ReplaceAll(err.Error(), "\n", "; "), "failed", "failed"
		if partial || len(errs) < len(todo) {
			st.Status, tx.Status = "partial", "partial"
		}
		tx.Error = st.Error
		if r.fails == 0 {
			a.event("sync.failed", "sync", "error", "Synchronization failed on "+a.Cfg.NodeName, st.Error, "")
		}
	} else if held {
		st.Status = "held"
	}
	tx.Ended = time.Now().UnixMilli()
	r.publish(st)
	if r.ack(ctx, st, tx.ID, tx.Attempt) {
		tx.Stages = append(tx.Stages, store.Stage{Name: "acknowledged", At: time.Now().UnixMilli()})
	}
	_ = a.DB.SaveSync(tx)
	a.hub.send("sync", nil)
	return err
}

func (r *reconciler) publish(s SyncState) {
	s.At = time.Now().UnixMilli()
	r.stMu.Lock()
	s.PolicyID = r.policyID
	r.st = s
	r.stMu.Unlock()
}

// ack records the outcome in the cluster. Repeated identical outcomes are not written again.
func (r *reconciler) ack(ctx context.Context, s SyncState, tx string, attempt int) bool {
	x := model.ApplyStatus{PolicyID: r.policyID, Node: r.a.Cfg.NodeID, Revision: s.Revision, Status: map[string]string{"synced": "applied"}[s.Status], Error: s.Error, TxID: tx, Attempt: attempt}
	if x.Status == "" {
		x.Status = s.Status
	}
	l := r.lastAck
	if l.PolicyID == x.PolicyID && l.Revision == x.Revision && l.Status == x.Status && l.Error == x.Error && l.Node != "" {
		return true
	}
	x.At = time.Now().UTC()
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if _, err := r.a.propose(c, "status.ack", system, x); err != nil {
		return false
	}
	r.lastAck = x
	return true
}
