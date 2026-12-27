// Package store keeps node-local telemetry and history in SQLite.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	w, r      *sql.DB
	Path      string
	Recovered string // set when a damaged database was moved aside
}

var migrations = []string{`
CREATE TABLE meta(k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE queries(id INTEGER PRIMARY KEY, ts INTEGER NOT NULL, dedup INTEGER NOT NULL, client TEXT, client_name TEXT, domain TEXT, qtype TEXT,
  rcode TEXT, decision TEXT, reason TEXT, rule TEXT, list TEXT, us INTEGER, upstream TEXT, cached INTEGER, dnssec INTEGER, category TEXT, proto TEXT);
CREATE UNIQUE INDEX q_dedup ON queries(ts,dedup);
CREATE INDEX q_client ON queries(client,ts);
CREATE INDEX q_decision ON queries(decision,ts);
CREATE TABLE metrics(ts INTEGER PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE events(id TEXT PRIMARY KEY, ts INTEGER NOT NULL, kind TEXT NOT NULL, class TEXT NOT NULL, severity TEXT NOT NULL, title TEXT NOT NULL, detail TEXT, subject TEXT);
CREATE INDEX e_ts ON events(ts); CREATE INDEX e_class ON events(class,ts);
CREATE TABLE audit(idx INTEGER PRIMARY KEY, ts INTEGER NOT NULL, actor TEXT, node TEXT, ip TEXT, op TEXT NOT NULL, detail TEXT, error TEXT);
CREATE INDEX a_ts ON audit(ts);
CREATE TABLE sync_tx(id TEXT PRIMARY KEY, revision INTEGER, origin TEXT, node TEXT, kind TEXT, started INTEGER, ended INTEGER, status TEXT, attempt INTEGER, error TEXT, sections TEXT, stages TEXT, message TEXT, actor TEXT);
CREATE INDEX s_started ON sync_tx(started);
CREATE TABLE sync_op(id INTEGER PRIMARY KEY, tx TEXT NOT NULL REFERENCES sync_tx(id) ON DELETE CASCADE, seq INTEGER, section TEXT, method TEXT, path TEXT, request TEXT, status INTEGER, response TEXT, us INTEGER, error TEXT, at INTEGER);
CREATE INDEX so_tx ON sync_op(tx,seq);
CREATE TABLE sync_diff(tx TEXT NOT NULL REFERENCES sync_tx(id) ON DELETE CASCADE, section TEXT, before TEXT, after TEXT, verified TEXT, result TEXT, error TEXT, PRIMARY KEY(tx,section));
CREATE TABLE sessions(id TEXT PRIMARY KEY, user TEXT, created INTEGER, seen INTEGER, expires INTEGER, ip TEXT, agent TEXT, epoch INTEGER, csrf TEXT);
CREATE TABLE vip_events(id INTEGER PRIMARY KEY, ts INTEGER, vip TEXT, state TEXT, prev TEXT, ms INTEGER, dedup TEXT UNIQUE);
`}

func dsn(path string, extra string) string {
	return "file:" + strings.ReplaceAll(filepath.ToSlash(path), "?", "%3f") + "?_pragma=busy_timeout(8000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-4000)&_pragma=temp_store(MEMORY)" + extra
}

func Open(path string) (*DB, error) {
	d, err := open(path)
	if err == nil {
		return d, nil
	}
	if _, e := os.Stat(path); e != nil || !damaged(err) {
		return nil, err
	}
	// Telemetry is local and replaceable, so a damaged file must never stop the service.
	aside := fmt.Sprintf("%s.damaged-%d", path, time.Now().Unix())
	if e := os.Rename(path, aside); e != nil {
		return nil, err
	}
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	if d, err = open(path); err != nil {
		return nil, err
	}
	d.Recovered = aside
	return d, nil
}

func damaged(err error) bool {
	s := err.Error()
	return strings.Contains(s, "malformed") || strings.Contains(s, "not a database") || strings.Contains(s, "integrity") || strings.Contains(s, "corrupt")
}

func open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	w, err := sql.Open("sqlite", dsn(path, "&_pragma=auto_vacuum(INCREMENTAL)&_pragma=journal_mode(WAL)&_txlock=immediate"))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	fail := func(e error) (*DB, error) { w.Close(); return nil, e }
	var res string
	if err = w.QueryRow("PRAGMA quick_check(1)").Scan(&res); err != nil {
		return fail(err)
	}
	if res != "ok" {
		return fail(errors.New("database integrity check failed: " + res))
	}
	_ = os.Chmod(path, 0o600)
	var v int
	if err = w.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return fail(err)
	}
	if v > len(migrations) {
		return fail(fmt.Errorf("the local database was written by a newer version (schema %d)", v))
	}
	for ; v < len(migrations); v++ {
		tx, err := w.Begin()
		if err != nil {
			return fail(err)
		}
		if _, err = tx.Exec(migrations[v]); err == nil {
			_, err = tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", v+1))
		}
		if err != nil {
			tx.Rollback()
			return fail(err)
		}
		if err = tx.Commit(); err != nil {
			return fail(err)
		}
	}
	// Additive table: legacy versions can still read and write sync_tx.
	if _, err = w.Exec("CREATE TABLE IF NOT EXISTS sync_policy(tx TEXT PRIMARY KEY REFERENCES sync_tx(id) ON DELETE CASCADE, policy_id TEXT NOT NULL)"); err != nil {
		return fail(err)
	}
	r, err := sql.Open("sqlite", dsn(path, "&_pragma=query_only(1)"))
	if err != nil {
		return fail(err)
	}
	r.SetMaxOpenConns(3)
	return &DB{w: w, r: r, Path: path}, nil
}

func (d *DB) Close() { d.r.Close(); d.w.Close() }

func (d *DB) Exec(q string, a ...any) error { _, err := d.w.Exec(q, a...); return err }
func (d *DB) Tx(fn func(*sql.Tx) error) error {
	tx, err := d.w.Begin()
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (d *DB) Get(k string, v any) bool {
	var s string
	return d.r.QueryRow("SELECT v FROM meta WHERE k=?", k).Scan(&s) == nil && json.Unmarshal([]byte(s), v) == nil
}
func (d *DB) Set(k string, v any) error {
	b, _ := json.Marshal(v)
	return d.Exec("INSERT INTO meta VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v", k, string(b))
}

// Rows runs a query and scans each row through fn.
func (d *DB) Rows(ctx context.Context, q string, args []any, fn func(*sql.Rows) error) error {
	rows, err := d.r.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err = fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

type Query struct {
	ID         int64  `json:"id"`
	TS         int64  `json:"ts"` // Unix milliseconds
	Dedup      int64  `json:"-"`
	Node       string `json:"node"`
	Client     string `json:"client"`
	ClientName string `json:"clientName,omitempty"`
	Domain     string `json:"domain"`
	Type       string `json:"type"`
	RCode      string `json:"rcode"`
	Decision   string `json:"decision"` // allowed, blocked, rewritten
	Reason     string `json:"reason"`
	Rule       string `json:"rule,omitempty"`
	List       string `json:"list,omitempty"`
	Micros     int64  `json:"us"`
	Upstream   string `json:"upstream,omitempty"`
	Cached     bool   `json:"cached"`
	DNSSEC     bool   `json:"dnssec"`
	Category   string `json:"category,omitempty"`
	Proto      string `json:"proto,omitempty"`
}

// AddQueries inserts a batch and returns only rows that were new.
func (d *DB) AddQueries(qs []Query) (fresh []Query, err error) {
	err = d.Tx(func(tx *sql.Tx) error {
		st, err := tx.Prepare(`INSERT OR IGNORE INTO queries(ts,dedup,client,client_name,domain,qtype,rcode,decision,reason,rule,list,us,upstream,cached,dnssec,category,proto) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, q := range qs {
			r, err := st.Exec(q.TS, q.Dedup, q.Client, q.ClientName, q.Domain, q.Type, q.RCode, q.Decision, q.Reason, q.Rule, q.List, q.Micros, q.Upstream, q.Cached, q.DNSSEC, q.Category, q.Proto)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n > 0 {
				q.ID, _ = r.LastInsertId()
				fresh = append(fresh, q)
			}
		}
		return nil
	})
	return
}

type QueryFilter struct {
	Client   string   `json:"client,omitempty"`
	Domain   string   `json:"domain,omitempty"`
	Type     string   `json:"type,omitempty"`
	Decision string   `json:"decision,omitempty"`
	RCode    string   `json:"rcode,omitempty"`
	Category string   `json:"category,omitempty"`
	From     int64    `json:"from,omitempty"`
	To       int64    `json:"to,omitempty"`
	Before   int64    `json:"before,omitempty"` // cursor: strictly older than this time
	Limit    int      `json:"limit,omitempty"`
	Nodes    []string `json:"nodes,omitempty"`
}

func like(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

func (d *DB) Queries(ctx context.Context, f QueryFilter) ([]Query, error) {
	where, args := []string{"1=1"}, []any{}
	add := func(c string, a ...any) { where = append(where, c); args = append(args, a...) }
	if f.Client != "" {
		add(`(client LIKE ? ESCAPE '\' OR client_name LIKE ? ESCAPE '\')`, like(f.Client), like(f.Client))
	}
	if f.Domain != "" {
		add(`domain LIKE ? ESCAPE '\'`, like(strings.ToLower(f.Domain)))
	}
	if f.Type != "" {
		add("qtype=?", strings.ToUpper(f.Type))
	}
	if f.Decision != "" {
		add("decision=?", f.Decision)
	}
	if f.RCode != "" {
		add("rcode=?", strings.ToUpper(f.RCode))
	}
	if f.Category != "" {
		add("category=?", f.Category)
	}
	if f.From > 0 {
		add("ts>=?", f.From)
	}
	if f.To > 0 {
		add("ts<=?", f.To)
	}
	if f.Before > 0 {
		add("ts<?", f.Before)
	}
	if f.Limit <= 0 || f.Limit > 5000 {
		f.Limit = 200
	}
	args = append(args, f.Limit)
	out := []Query{}
	err := d.Rows(ctx, `SELECT id,ts,client,client_name,domain,qtype,rcode,decision,reason,rule,list,us,upstream,cached,dnssec,category,proto FROM queries WHERE `+strings.Join(where, " AND ")+` ORDER BY ts DESC,id DESC LIMIT ?`, args, func(r *sql.Rows) error {
		var q Query
		if err := r.Scan(&q.ID, &q.TS, &q.Client, &q.ClientName, &q.Domain, &q.Type, &q.RCode, &q.Decision, &q.Reason, &q.Rule, &q.List, &q.Micros, &q.Upstream, &q.Cached, &q.DNSSEC, &q.Category, &q.Proto); err != nil {
			return err
		}
		out = append(out, q)
		return nil
	})
	return out, err
}

type Event struct {
	ID       string `json:"id"`
	TS       int64  `json:"ts"`
	Node     string `json:"node"`
	Kind     string `json:"kind"`
	Class    string `json:"class"` // cluster, dns, security, sync, vip, update, backup, system
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Subject  string `json:"subject,omitempty"`
}

func (d *DB) AddEvent(e Event) error {
	return d.Exec("INSERT OR IGNORE INTO events VALUES(?,?,?,?,?,?,?,?)", e.ID, e.TS, e.Kind, e.Class, e.Severity, e.Title, e.Detail, e.Subject)
}

func (d *DB) Events(ctx context.Context, class string, before int64, limit int) ([]Event, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	if before <= 0 {
		before = 1 << 62
	}
	out := []Event{}
	err := d.Rows(ctx, "SELECT id,ts,kind,class,severity,title,detail,subject FROM events WHERE ts<? AND (?='' OR class=?) ORDER BY ts DESC LIMIT ?", []any{before, class, class, limit}, func(r *sql.Rows) error {
		var e Event
		if err := r.Scan(&e.ID, &e.TS, &e.Kind, &e.Class, &e.Severity, &e.Title, &e.Detail, &e.Subject); err != nil {
			return err
		}
		out = append(out, e)
		return nil
	})
	return out, err
}

type Audit struct {
	Index  int64  `json:"index"` // log entry, or negative for actions on this node only
	TS     int64  `json:"ts"`
	Actor  string `json:"actor"`
	Node   string `json:"node"`
	IP     string `json:"ip"`
	Op     string `json:"op"`
	Detail string `json:"detail"`
	Error  string `json:"error,omitempty"`
}

func (d *DB) AddAudit(a Audit) error {
	return d.Exec("INSERT OR IGNORE INTO audit VALUES(?,?,?,?,?,?,?,?)", a.Index, a.TS, a.Actor, a.Node, a.IP, a.Op, a.Detail, a.Error)
}
func (d *DB) Audits(ctx context.Context, before int64, limit int) ([]Audit, error) {
	if before <= 0 {
		before = 1 << 62
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	out := []Audit{}
	err := d.Rows(ctx, "SELECT idx,ts,actor,node,ip,op,detail,error FROM audit WHERE ts<? ORDER BY ts DESC LIMIT ?", []any{before, limit}, func(r *sql.Rows) error {
		var a Audit
		if err := r.Scan(&a.Index, &a.TS, &a.Actor, &a.Node, &a.IP, &a.Op, &a.Detail, &a.Error); err != nil {
			return err
		}
		out = append(out, a)
		return nil
	})
	return out, err
}

// Sync transactions.
type Stage struct {
	Name string `json:"name"`
	At   int64  `json:"at"`
}
type SyncOp struct {
	Seq      int    `json:"seq"`
	Section  string `json:"section"`
	Method   string `json:"method"`
	Path     string `json:"path"`
	Request  string `json:"request"`
	Status   int    `json:"status"`
	Response string `json:"response"`
	Micros   int64  `json:"us"`
	Error    string `json:"error,omitempty"`
	At       int64  `json:"at"`
}
type SyncDiff struct {
	Section  string `json:"section"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Verified string `json:"verified"`
	Result   string `json:"result"` // applied, failed, rolledback, held, unchanged
	Error    string `json:"error,omitempty"`
}
type SyncTx struct {
	PolicyID string     `json:"policyId,omitempty"`
	ID       string     `json:"id"`
	Revision uint64     `json:"revision"`
	Origin   string     `json:"origin"`
	Node     string     `json:"node"`
	Kind     string     `json:"kind"` // apply, import, restore, rollback, verify
	Started  int64      `json:"started"`
	Ended    int64      `json:"ended"`
	Status   string     `json:"status"`
	Attempt  int        `json:"attempt"`
	Error    string     `json:"error,omitempty"`
	Sections []string   `json:"sections"`
	Stages   []Stage    `json:"stages"`
	Message  string     `json:"message"`
	Actor    string     `json:"actor"`
	Ops      []SyncOp   `json:"ops,omitempty"`
	Diffs    []SyncDiff `json:"diffs,omitempty"`
}

// SaveSync stores a transaction. Payloads must already be redacted.
func (d *DB) SaveSync(t *SyncTx) error {
	sec, _ := json.Marshal(t.Sections)
	stg, _ := json.Marshal(t.Stages)
	return d.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM sync_tx WHERE id=?", t.ID); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO sync_tx VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)", t.ID, t.Revision, t.Origin, t.Node, t.Kind, t.Started, t.Ended, t.Status, t.Attempt, t.Error, string(sec), string(stg), t.Message, t.Actor); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO sync_policy(tx,policy_id) VALUES(?,?)", t.ID, t.PolicyID); err != nil {
			return err
		}
		for i, o := range t.Ops {
			if _, err := tx.Exec("INSERT INTO sync_op(tx,seq,section,method,path,request,status,response,us,error,at) VALUES(?,?,?,?,?,?,?,?,?,?,?)", t.ID, i+1, o.Section, o.Method, o.Path, o.Request, o.Status, o.Response, o.Micros, o.Error, o.At); err != nil {
				return err
			}
		}
		for _, x := range t.Diffs {
			if _, err := tx.Exec("INSERT OR REPLACE INTO sync_diff VALUES(?,?,?,?,?,?,?)", t.ID, x.Section, x.Before, x.After, x.Verified, x.Result, x.Error); err != nil {
				return err
			}
		}
		return nil
	})
}

const syncCols = "id,revision,origin,node,kind,started,ended,status,attempt,error,sections,stages,message,actor,COALESCE((SELECT policy_id FROM sync_policy WHERE tx=sync_tx.id),'default')"

func scanTx(r interface{ Scan(...any) error }) (t SyncTx, err error) {
	var a, b string
	err = r.Scan(&t.ID, &t.Revision, &t.Origin, &t.Node, &t.Kind, &t.Started, &t.Ended, &t.Status, &t.Attempt, &t.Error, &a, &b, &t.Message, &t.Actor, &t.PolicyID)
	_ = json.Unmarshal([]byte(a), &t.Sections)
	_ = json.Unmarshal([]byte(b), &t.Stages)
	return
}

func (d *DB) SyncList(ctx context.Context, before int64, limit int) ([]SyncTx, error) {
	if before <= 0 {
		before = 1 << 62
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	out := []SyncTx{}
	err := d.Rows(ctx, "SELECT "+syncCols+" FROM sync_tx WHERE started<? ORDER BY started DESC LIMIT ?", []any{before, limit}, func(r *sql.Rows) error {
		t, err := scanTx(r)
		out = append(out, t)
		return err
	})
	return out, err
}

func (d *DB) SyncGet(ctx context.Context, id string) (*SyncTx, error) {
	t, err := scanTx(d.r.QueryRowContext(ctx, "SELECT "+syncCols+" FROM sync_tx WHERE id=?", id))
	if err != nil {
		return nil, errors.New("transaction not found on this node")
	}
	err = d.Rows(ctx, "SELECT seq,section,method,path,request,status,response,us,error,at FROM sync_op WHERE tx=? ORDER BY seq", []any{id}, func(r *sql.Rows) error {
		var o SyncOp
		e := r.Scan(&o.Seq, &o.Section, &o.Method, &o.Path, &o.Request, &o.Status, &o.Response, &o.Micros, &o.Error, &o.At)
		t.Ops = append(t.Ops, o)
		return e
	})
	if err == nil {
		err = d.Rows(ctx, "SELECT section,before,after,verified,result,error FROM sync_diff WHERE tx=? ORDER BY section", []any{id}, func(r *sql.Rows) error {
			var x SyncDiff
			e := r.Scan(&x.Section, &x.Before, &x.After, &x.Verified, &x.Result, &x.Error)
			t.Diffs = append(t.Diffs, x)
			return e
		})
	}
	return &t, err
}

func (d *DB) AddMetric(ts int64, v any) error {
	b, _ := json.Marshal(v)
	return d.Exec("INSERT OR REPLACE INTO metrics VALUES(?,?)", ts, string(b))
}
func (d *DB) Metrics(ctx context.Context, from int64, points int) ([]json.RawMessage, error) {
	var all []string
	err := d.Rows(ctx, "SELECT data FROM metrics WHERE ts>=? ORDER BY ts", []any{from}, func(r *sql.Rows) error {
		var s string
		e := r.Scan(&s)
		all = append(all, s)
		return e
	})
	step := 1
	if points > 0 && len(all) > points {
		step = (len(all) + points - 1) / points
	}
	out := []json.RawMessage{}
	for i := 0; i < len(all); i += step {
		out = append(out, json.RawMessage(all[i]))
	}
	return out, err
}

type VIPEvent struct {
	TS       int64  `json:"ts"`
	Node     string `json:"node"`
	VIP      string `json:"vip"`
	State    string `json:"state"`
	Prev     string `json:"prev"`
	Duration int64  `json:"ms"` // measured takeover time, 0 when unknown
}

func (d *DB) AddVIPEvent(e VIPEvent) error {
	return d.Exec("INSERT OR IGNORE INTO vip_events(ts,vip,state,prev,ms,dedup) VALUES(?,?,?,?,?,?)", e.TS, e.VIP, e.State, e.Prev, e.Duration, fmt.Sprintf("%d/%s/%s", e.TS, e.VIP, e.State))
}
func (d *DB) VIPEvents(ctx context.Context, limit int) ([]VIPEvent, error) {
	out := []VIPEvent{}
	err := d.Rows(ctx, "SELECT ts,vip,state,prev,ms FROM vip_events ORDER BY ts DESC LIMIT ?", []any{limit}, func(r *sql.Rows) error {
		var e VIPEvent
		x := r.Scan(&e.TS, &e.VIP, &e.State, &e.Prev, &e.Duration)
		out = append(out, e)
		return x
	})
	return out, err
}

type Retention struct{ QueryDays, QueryRows, MetricDays, EventDays, SyncDays int }

// Maintain enforces retention limits and returns freed pages to the disk.
func (d *DB) Maintain(r Retention) error {
	now := time.Now()
	cut := func(days int) int64 { return now.AddDate(0, 0, -max(1, days)).UnixMilli() }
	del := func(q string, a ...any) error { // small batches keep writes responsive on slow storage
		for i := 0; i < 500; i++ {
			res, err := d.w.Exec(q, a...)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n < 5000 {
				return nil
			}
		}
		return nil
	}
	if err := del("DELETE FROM queries WHERE id IN (SELECT id FROM queries WHERE ts<? LIMIT 5000)", cut(r.QueryDays)); err != nil {
		return err
	}
	if err := del("DELETE FROM queries WHERE id IN (SELECT id FROM queries WHERE id<=(SELECT max(id) FROM queries)-? LIMIT 5000)", max(1000, r.QueryRows)); err != nil {
		return err
	}
	for q, c := range map[string]int64{"DELETE FROM metrics WHERE ts<?": cut(r.MetricDays), "DELETE FROM events WHERE ts<?": cut(r.EventDays), "DELETE FROM audit WHERE ts<?": cut(365),
		"DELETE FROM sync_tx WHERE started<?": cut(r.SyncDays), "DELETE FROM vip_events WHERE ts<?": cut(r.EventDays), "DELETE FROM sessions WHERE expires<?": now.UnixMilli()} {
		if err := d.Exec(q, c); err != nil {
			return err
		}
	}
	if err := d.Exec("PRAGMA incremental_vacuum(2000)"); err != nil {
		return err
	}
	return d.Exec("PRAGMA optimize")
}

func (d *DB) Integrity(ctx context.Context) string {
	var s string
	if err := d.r.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&s); err != nil {
		return err.Error()
	}
	return s
}

func (d *DB) Size() (n int64) {
	for _, s := range []string{"", "-wal"} {
		if f, err := os.Stat(d.Path + s); err == nil {
			n += f.Size()
		}
	}
	return
}

// BackupTo writes a consistent copy; a live database file is never copied directly.
func (d *DB) BackupTo(path string) error {
	os.Remove(path)
	if err := d.Exec("VACUUM INTO ?", path); err != nil {
		return err
	}
	c, err := sql.Open("sqlite", dsn(path, ""))
	if err != nil {
		return err
	}
	defer c.Close()
	var s string
	if err = c.QueryRow("PRAGMA integrity_check(1)").Scan(&s); err != nil || s != "ok" {
		return fmt.Errorf("backup verification failed: %s %v", s, err)
	}
	return nil
}

// CountQueries returns total and blocked queries in a period.
func (d *DB) CountQueries(ctx context.Context, from, to int64) (total, blocked int64, err error) {
	err = d.r.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(decision='blocked'),0) FROM queries WHERE ts>=? AND ts<?", from, to).Scan(&total, &blocked)
	return
}

// UpstreamHour summarizes actual uncached AdGuard requests, not the
// resolver's internal recursive or forwarding timing.
type UpstreamHour struct {
	TS        int64   `json:"ts"`
	Upstream  string  `json:"upstream"`
	Count     int64   `json:"count"`
	Errors    int64   `json:"errors"`
	AverageUS float64 `json:"averageUs"`
	MaxUS     int64   `json:"maxUs"`
}

func (d *DB) UpstreamHours(ctx context.Context, from int64) ([]UpstreamHour, error) {
	out := []UpstreamHour{}
	err := d.Rows(ctx, `SELECT (ts/3600000)*3600000, upstream, COUNT(*),
		SUM(CASE WHEN rcode IN ('NOERROR','NXDOMAIN') THEN 0 ELSE 1 END),
		AVG(us), MAX(us)
		FROM queries WHERE ts>=? AND cached=0 AND upstream IS NOT NULL AND upstream<>'' AND us>=0
		GROUP BY (ts/3600000), upstream ORDER BY 1 DESC, 2 LIMIT 4096`,
		[]any{from}, func(r *sql.Rows) error {
			var h UpstreamHour
			if err := r.Scan(&h.TS, &h.Upstream, &h.Count, &h.Errors, &h.AverageUS, &h.MaxUS); err != nil {
				return err
			}
			out = append(out, h)
			return nil
		})
	return out, err
}
