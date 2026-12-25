// Package telemetry collects node-local system metrics and DNS query records.
package telemetry

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/agh"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/brand"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/security"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	psnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

type System struct {
	TS        int64   `json:"ts"`
	CPU       float64 `json:"cpu"`
	Load1     float64 `json:"load1"`
	MemUsed   uint64  `json:"memUsed"`
	MemTotal  uint64  `json:"memTotal"`
	DiskUsed  uint64  `json:"diskUsed"`
	DiskTotal uint64  `json:"diskTotal"`
	RxBytes   uint64  `json:"rxBytes"`
	TxBytes   uint64  `json:"txBytes"`
	Uptime    uint64  `json:"uptime"`
	SelfRSS   uint64  `json:"selfRss"`
	CPUs      int     `json:"cpus"`
}

func ReadSystem(ctx context.Context, dataDir string) System {
	s := System{TS: time.Now().UnixMilli(), CPUs: runtime.NumCPU()}
	if c, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(c) > 0 {
		s.CPU = c[0]
	}
	if l, err := load.AvgWithContext(ctx); err == nil {
		s.Load1 = l.Load1
	}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		s.MemUsed, s.MemTotal = m.Total-m.Available, m.Total
	}
	if d, err := disk.UsageWithContext(ctx, dataDir); err == nil {
		s.DiskUsed, s.DiskTotal = d.Used, d.Total
	}
	if n, err := psnet.IOCountersWithContext(ctx, true); err == nil {
		for _, i := range n {
			if i.Name != "lo" && !strings.HasPrefix(i.Name, "Loopback") {
				s.RxBytes += i.BytesRecv
				s.TxBytes += i.BytesSent
			}
		}
	}
	s.Uptime, _ = host.UptimeWithContext(ctx)
	if p, err := process.NewProcess(int32(processID())); err == nil {
		if m, err := p.MemoryInfo(); err == nil && m != nil {
			s.SelfRSS = m.RSS
		}
	}
	return s
}

func TotalMemory() uint64 {
	if m, err := mem.VirtualMemory(); err == nil {
		return m.Total
	}
	return 512 << 20
}

type logItem struct {
	Answer     json.RawMessage `json:"answer"`
	Cached     bool            `json:"cached"`
	DNSSEC     bool            `json:"answer_dnssec"`
	Client     string          `json:"client"`
	ClientInfo struct {
		Name string `json:"name"`
	} `json:"client_info"`
	Proto    string `json:"client_proto"`
	Elapsed  string `json:"elapsedMs"`
	Question struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"question"`
	Reason string `json:"reason"`
	Rules  []struct {
		List int64  `json:"filter_list_id"`
		Text string `json:"text"`
	} `json:"rules"`
	Service  string `json:"service_name"`
	Status   string `json:"status"`
	Time     string `json:"time"`
	Upstream string `json:"upstream"`
}

// Collector reads the AdGuard Home query log incrementally.
type Collector struct {
	C      *agh.Client
	DB     *store.DB
	cursor time.Time
	lists  map[int64]agh.List
	listAt time.Time
	primed bool
}

const cursorKey = "query.cursor"

func (c *Collector) refreshLists(ctx context.Context) {
	if time.Since(c.listAt) < 5*time.Minute && c.lists != nil {
		return
	}
	f, err := c.C.Filters(ctx)
	if err != nil {
		return
	}
	c.lists, c.listAt = map[int64]agh.List{}, time.Now()
	for _, l := range f.Filters {
		c.lists[l.ID] = l.List
	}
	for _, l := range f.Whitelist {
		c.lists[l.ID] = l.List
	}
}

// Poll fetches everything newer than the stored cursor, in bounded pages, and
// returns the rows that were not already stored.
func (c *Collector) Poll(ctx context.Context) ([]store.Query, error) {
	if !c.primed {
		c.DB.Get(cursorKey, &c.cursor)
		c.primed = true
	}
	c.refreshLists(ctx)
	var batch []store.Query
	newest, older := c.cursor, ""
	for page := 0; page < 20; page++ { // at most 10,000 rows in one round
		q := url.Values{"limit": {"500"}}
		if older != "" {
			q.Set("older_than", older)
		}
		var r struct {
			Data   []logItem `json:"data"`
			Oldest string    `json:"oldest"`
		}
		if err := c.C.Do(ctx, "GET", "/querylog?"+q.Encode(), nil, &r); err != nil {
			return nil, err
		}
		done := len(r.Data) == 0
		for _, i := range r.Data {
			t, err := time.Parse(time.RFC3339Nano, i.Time)
			if err != nil {
				continue
			}
			// A two-second overlap catches entries written out of order; the unique index removes repeats.
			if !c.cursor.IsZero() && t.Before(c.cursor.Add(-2*time.Second)) {
				done = true
				break
			}
			if t.After(newest) {
				newest = t
			}
			if strings.HasSuffix(strings.TrimSuffix(i.Question.Name, "."), brand.HealthZone) {
				continue
			}
			batch = append(batch, c.convert(i, t))
		}
		if done || r.Oldest == "" || r.Oldest == older || c.cursor.IsZero() && page >= 1 {
			break
		}
		older = r.Oldest
	}
	if len(batch) == 0 {
		if newest.After(c.cursor) {
			c.cursor = newest
		}
		return nil, nil
	}
	fresh, err := c.DB.AddQueries(batch)
	if err == nil {
		c.cursor = newest
		err = c.DB.Set(cursorKey, newest)
	}
	return fresh, err
}

func (c *Collector) convert(i logItem, t time.Time) store.Query {
	h := fnv.New64a()
	h.Write([]byte(i.Time + "|" + i.Client + "|" + i.Question.Name + "|" + i.Question.Type))
	ms, _ := strconv.ParseFloat(i.Elapsed, 64)
	q := store.Query{TS: t.UnixMilli(), Dedup: int64(h.Sum64() >> 1), Client: i.Client, ClientName: i.ClientInfo.Name, Domain: strings.ToLower(strings.TrimSuffix(i.Question.Name, ".")),
		Type: i.Question.Type, RCode: i.Status, Reason: i.Reason, Micros: int64(ms * 1000), Upstream: i.Upstream, Cached: i.Cached, DNSSEC: i.DNSSEC, Proto: i.Proto, Decision: "allowed"}
	var l agh.List
	if len(i.Rules) > 0 {
		q.Rule = i.Rules[0].Text
		l = c.lists[i.Rules[0].List]
		q.List = l.Name
		if i.Rules[0].List == 0 {
			q.List = "Custom rules"
		}
	}
	switch {
	case strings.HasPrefix(i.Reason, "Filtered"):
		q.Decision = "blocked"
		q.Category = security.Category(i.Reason, l.URL, q.List == "Custom rules")
		if i.Service != "" {
			q.Rule = i.Service
		}
	case strings.HasPrefix(i.Reason, "Rewrite"):
		q.Decision = "rewritten"
	}
	return q
}

// Totals is the AdGuard Home statistics summary for its configured period.
type Totals struct {
	TimeUnits    string               `json:"time_units"`
	Queries      int64                `json:"num_dns_queries"`
	Blocked      int64                `json:"num_blocked_filtering"`
	SafeBrowsing int64                `json:"num_replaced_safebrowsing"`
	SafeSearch   int64                `json:"num_replaced_safesearch"`
	Parental     int64                `json:"num_replaced_parental"`
	AvgSeconds   float64              `json:"avg_processing_time"`
	Series       []int64              `json:"dns_queries"`
	BlockedSer   []int64              `json:"blocked_filtering"`
	TopDomains   []map[string]float64 `json:"top_queried_domains"`
	TopBlocked   []map[string]float64 `json:"top_blocked_domains"`
	TopClients   []map[string]float64 `json:"top_clients"`
}

func ReadTotals(ctx context.Context, c *agh.Client) (t Totals, err error) {
	err = c.Do(ctx, "GET", "/stats", nil, &t)
	return
}
