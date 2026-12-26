package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/dnsprobe"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/model"
	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

const resolverHistoryKey = "resolver.performance.v1"
const resolverHistoryLimit = 7 * 24 * 12 * 2

type resolverSample struct {
	TS int64 `json:"ts"`
	Path string `json:"path"`
	Policy string `json:"policy"`
	Answers int `json:"answers"`
	Failures int `json:"failures"`
	MedianUS int64 `json:"medianUs"`
	MaxUS int64 `json:"maxUs"`
}

// Sample only configured local DNS paths. Public test names travel through
// the user's existing upstream policy, never directly to an unselected provider.
func (a *App) resolverHistoryLoop(ctx context.Context) {
	for {
		a.sampleResolverHistory(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}

func (a *App) sampleResolverHistory(ctx context.Context) {
	var policy string
	a.read(func(s *model.State) {
		h := sha256.New()
		for _, key := range []string{"upstreams", resolverSection} {
			b, _, _ := s.Desired(a.Cfg.NodeID, key)
			h.Write(b)
			h.Write([]byte{0})
		}
		policy = hex.EncodeToString(h.Sum(nil)[:8])
	})
	if policy == "" || ctx.Err() != nil {
		return
	}
	targets := []string{"adguard"}
	if a.Cfg.Resolver.Managed {
		targets = append(targets, "resolver")
	}
	ts := time.Now().UnixMilli()
	add := make([]resolverSample, 0, len(targets))
	for _, target := range targets {
		s := resolverSample{TS: ts, Path: target, Policy: policy}
		var timings []int64
		for _, name := range []string{"example.com", "iana.org", "wikipedia.org"} {
			if ctx.Err() != nil {
				return
			}
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			r, err := a.lookup(c, LookupRequest{Name: name, Type: "A", Net: "udp", Target: target})
			cancel()
			if err != nil || !r.OK || len(r.Answers) == 0 {
				s.Failures++
				continue
			}
			s.Answers++
			timings = append(timings, r.Micros)
		}
		sort.Slice(timings, func(i, j int) bool { return timings[i] < timings[j] })
		if n := len(timings); n > 0 {
			s.MedianUS = timings[n/2]
			if n%2 == 0 {
				s.MedianUS = (timings[n/2-1] + timings[n/2]) / 2
			}
			s.MaxUS = timings[n-1]
		}
		add = append(add, s)
	}
	var history []resolverSample
	a.DB.Get(resolverHistoryKey, &history)
	cut := time.Now().Add(-7*24*time.Hour).UnixMilli()
	kept := make([]resolverSample, 0, len(history)+len(add))
	for _, s := range history {
		if s.TS >= cut {
			kept = append(kept, s)
		}
	}
	kept = append(kept, add...)
	if len(kept) > resolverHistoryLimit {
		kept = kept[len(kept)-resolverHistoryLimit:]
	}
	if err := a.DB.Set(resolverHistoryKey, kept); err != nil {
		a.Log.Warn("resolver history could not be saved", "error", err)
	}
}

type resolverHistoryReply struct {
	Samples []resolverSample `json:"samples"`
	Upstreams []store.UpstreamHour `json:"upstreams"`
	QueryCollection bool `json:"queryCollection"`
}

func (a *App) resolverHistory(ctx context.Context, hours int) (resolverHistoryReply, error) {
	hours = min(168, max(1, hours))
	from := time.Now().Add(-time.Duration(hours)*time.Hour).UnixMilli()
	out := resolverHistoryReply{Samples: []resolverSample{}, QueryCollection: a.settings().QueryCollection}
	var history []resolverSample
	a.DB.Get(resolverHistoryKey, &history)
	for _, s := range history {
		if s.TS >= from {
			out.Samples = append(out.Samples, s)
		}
	}
	var err error
	out.Upstreams, err = a.DB.UpstreamHours(ctx, from)
	return out, err
}
