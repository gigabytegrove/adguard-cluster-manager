package server

import (
	"sync"
	"time"

	"github.com/gigabytegrove/adguard-cluster-manager/internal/store"
)

// hub fans out live updates. Slow readers lose messages instead of blocking.
type hub struct {
	mu   sync.Mutex
	subs map[chan Msg]struct{}
	qs   map[chan store.Query]struct{}
	wake chan struct{} // someone started watching, so collect at once
}
type Msg struct {
	Topic string `json:"topic"`
	Data  any    `json:"data,omitempty"`
}

func newHub() *hub {
	return &hub{subs: map[chan Msg]struct{}{}, qs: map[chan store.Query]struct{}{}, wake: make(chan struct{}, 1)}
}

func (h *hub) send(topic string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- Msg{topic, data}:
		default:
		}
	}
}
func (h *hub) subscribe() (chan Msg, func()) {
	c := make(chan Msg, 64)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() { h.mu.Lock(); delete(h.subs, c); h.mu.Unlock() }
}
func (h *hub) queries() (chan store.Query, func()) {
	c := make(chan store.Query, 1024)
	h.mu.Lock()
	h.qs[c] = struct{}{}
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
	return c, func() { h.mu.Lock(); delete(h.qs, c); h.mu.Unlock() }
}
func (h *hub) sendQueries(l []store.Query) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.qs {
		for i := len(l) - 1; i >= 0; i-- { // oldest first
			select {
			case c <- l[i]:
			default:
			}
		}
	}
}

// limiter is a bounded token bucket keyed by client and purpose.
type limiter struct {
	mu sync.Mutex
	m  map[string]*bucket
}
type bucket struct {
	n float64
	t time.Time
}

func newLimiter() *limiter { return &limiter{m: map[string]*bucket{}} }

// allow consumes one of burst tokens, which refill over the given period.
func (l *limiter) allow(key string, burst int, per time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.m) > 10000 {
		for k, b := range l.m {
			if now.Sub(b.t) > per {
				delete(l.m, k)
			}
		}
	}
	b := l.m[key]
	if b == nil {
		if len(l.m) > 20000 {
			return false
		}
		b = &bucket{float64(burst), now}
		l.m[key] = b
	}
	b.n = min(float64(burst), b.n+float64(burst)*float64(now.Sub(b.t))/float64(per))
	b.t = now
	if b.n < 1 {
		return false
	}
	b.n--
	return true
}
func (l *limiter) reset(key string) { l.mu.Lock(); delete(l.m, key); l.mu.Unlock() }
