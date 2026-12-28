package server

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testReleaseTargets(version string) inventoryTargets {
	return inventoryTargets{
		Manager: releaseTarget{Version: version},
		AdGuard: releaseTarget{Version: "1.0.0"},
	}
}

func TestReleaseCacheReusesAutomaticDiscovery(t *testing.T) {
	var cache releaseTargetCache
	calls := 0

	discover := func(context.Context) inventoryTargets {
		calls++
		return testReleaseTargets("1.1.7")
	}

	for i := 0; i < 12; i++ {
		got := cache.get(context.Background(), false, discover)

		if got.Manager.Version != "1.1.7" {
			t.Fatalf("unexpected release: %+v", got)
		}
	}

	if calls != 1 {
		t.Fatalf("expected one discovery, got %d", calls)
	}
}

func TestReleaseCacheExplicitRefreshIsBounded(t *testing.T) {
	var cache releaseTargetCache
	calls := 0

	discover := func(context.Context) inventoryTargets {
		calls++
		return testReleaseTargets("1.1.7")
	}

	cache.get(context.Background(), false, discover)
	cache.get(context.Background(), true, discover)

	if calls != 1 {
		t.Fatalf("immediate refresh bypassed rate limit")
	}

	cache.mu.Lock()
	cache.checked = time.Now().Add(
		-releaseRefreshMinimum - time.Second,
	)
	cache.mu.Unlock()

	cache.get(context.Background(), true, discover)

	if calls != 2 {
		t.Fatalf("eligible refresh did not discover")
	}
}

func TestReleaseCacheAutomaticExpiry(t *testing.T) {
	var cache releaseTargetCache
	version := "1.1.7"

	discover := func(context.Context) inventoryTargets {
		return testReleaseTargets(version)
	}

	cache.get(context.Background(), false, discover)

	version = "1.1.8"

	cache.mu.Lock()
	cache.checked = time.Now().Add(
		-releaseCacheTTL - time.Second,
	)
	cache.mu.Unlock()

	got := cache.get(context.Background(), false, discover)

	if got.Manager.Version != "1.1.8" {
		t.Fatalf("expired release was reused: %+v", got)
	}
}

func TestReleaseCacheFailureDoesNotReuseStaleRelease(t *testing.T) {
	var cache releaseTargetCache
	calls := 0

	discover := func(context.Context) inventoryTargets {
		calls++

		if calls == 1 {
			return testReleaseTargets("1.1.7")
		}

		if calls == 2 {
			return inventoryTargets{
				Manager: releaseTarget{
					Error: "release source unavailable",
				},
				AdGuard: releaseTarget{Version: "1.0.0"},
			}
		}

		return testReleaseTargets("1.1.8")
	}

	cache.get(context.Background(), false, discover)

	cache.mu.Lock()
	cache.checked = time.Now().Add(
		-releaseCacheTTL - time.Second,
	)
	cache.mu.Unlock()

	got := cache.get(context.Background(), false, discover)

	if got.Manager.Version != "" ||
		got.Manager.Error == "" {
		t.Fatalf("failure was not represented as unknown: %+v", got)
	}

	cache.get(context.Background(), true, discover)

	if calls != 2 {
		t.Fatalf("failure retry was not rate limited")
	}

	cache.mu.Lock()
	cache.checked = time.Now().Add(
		-releaseFailureTTL - time.Second,
	)
	cache.mu.Unlock()

	got = cache.get(context.Background(), false, discover)

	if got.Manager.Version != "1.1.8" {
		t.Fatalf("release source did not recover: %+v", got)
	}
}

func TestReleaseCacheCoalescesConcurrentRequests(t *testing.T) {
	var cache releaseTargetCache
	var calls atomic.Int32
	var wg sync.WaitGroup

	started := make(chan struct{})
	release := make(chan struct{})

	discover := func(context.Context) inventoryTargets {
		if calls.Add(1) == 1 {
			close(started)
		}

		<-release

		return testReleaseTargets("1.1.7")
	}

	for i := 0; i < 24; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			got := cache.get(
				context.Background(),
				true,
				discover,
			)

			if got.Manager.Version != "1.1.7" {
				t.Errorf("unexpected release: %+v", got)
			}
		}()
	}

	<-started
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one discovery, got %d", got)
	}
}

func TestReleaseCacheCancelledWaiter(t *testing.T) {
	var cache releaseTargetCache

	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})

	discover := func(context.Context) inventoryTargets {
		close(started)
		<-release
		return testReleaseTargets("1.1.7")
	}

	go func() {
		defer close(done)
		cache.get(context.Background(), false, discover)
	}()

	<-started

	ctx, cancel := context.WithTimeout(
		context.Background(),
		20*time.Millisecond,
	)
	defer cancel()

	got := cache.get(ctx, false, discover)

	close(release)
	<-done

	if got.Manager.Error == "" ||
		got.Manager.Version != "" {
		t.Fatalf("cancelled waiter returned valid release: %+v", got)
	}
}
