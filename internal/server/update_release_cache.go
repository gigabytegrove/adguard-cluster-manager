package server

import (
	"context"
	"sync"
	"time"
)

const (
	releaseCacheTTL       = 60 * time.Second
	releaseRefreshMinimum = 10 * time.Second
	releaseFailureTTL     = 10 * time.Second
)

type releaseTargetCache struct {
	mu       sync.Mutex
	targets  inventoryTargets
	checked  time.Time
	inflight chan struct{}
}

func unknownReleaseTargets(err error) inventoryTargets {
	target := releaseTarget{Error: err.Error()}
	return inventoryTargets{
		Manager: target,
		AdGuard: target,
	}
}

func releaseTargetsComplete(targets inventoryTargets) bool {
	return targets.Manager.Error == "" &&
		targets.Manager.Version != "" &&
		targets.AdGuard.Error == "" &&
		targets.AdGuard.Version != ""
}

func (c *releaseTargetCache) get(
	ctx context.Context,
	refresh bool,
	discover func(context.Context) inventoryTargets,
) inventoryTargets {
	for {
		if err := ctx.Err(); err != nil {
			return unknownReleaseTargets(err)
		}

		c.mu.Lock()

		if pending := c.inflight; pending != nil {
			c.mu.Unlock()

			select {
			case <-pending:
				refresh = false
				continue
			case <-ctx.Done():
				return unknownReleaseTargets(ctx.Err())
			}
		}

		ttl := releaseCacheTTL

		if !releaseTargetsComplete(c.targets) {
			ttl = releaseFailureTTL
		} else if refresh {
			ttl = releaseRefreshMinimum
		}

		if !c.checked.IsZero() &&
			time.Since(c.checked) < ttl {
			targets := c.targets
			c.mu.Unlock()
			return targets
		}

		pending := make(chan struct{})
		c.inflight = pending
		c.mu.Unlock()

		// One discovery serves all concurrent callers.
		// The caller's cancellation and timeout remain effective.
		targets := discover(ctx)

		c.mu.Lock()

		// Failed sources replace old values. Never silently
		// advertise an old release as freshly verified.
		c.targets = targets
		c.checked = time.Now()
		c.inflight = nil
		close(pending)

		c.mu.Unlock()

		return targets
	}
}
