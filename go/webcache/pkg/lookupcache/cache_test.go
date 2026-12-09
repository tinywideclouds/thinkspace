package lookupcache_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tinywideclouds.com/webcache/pkg/lookupcache"
)

func TestCache_FreshHitConditional304AndStaleFallback(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var calls atomic.Int32
	mode := "ok"

	cache, err := lookupcache.New[string](lookupcache.Options{
		Dir:               t.TempDir(),
		FreshTTL:          time.Hour,
		MaxConcurrent:     2,
		AllowStaleOnError: true,
		Now:               clock,
	}, func(_ context.Context, key string, val lookupcache.Validators) (lookupcache.FetchResult[string], error) {
		calls.Add(1)
		switch mode {
		case "304":
			if val.ETag != `"rev-1"` {
				t.Errorf("expected validator ETag \"rev-1\", got %q", val.ETag)
			}
			return lookupcache.FetchResult[string]{NotModified: true, ETag: `"rev-1"`}, nil
		case "err":
			return lookupcache.FetchResult[string]{}, errors.New("upstream 503")
		default:
			return lookupcache.FetchResult[string]{
				Value: "payload-for-" + key,
				ETag:  `"rev-1"`,
			}, nil
		}
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	ctx := context.Background()

	// 1. Cold miss populates disk
	got1, err := cache.Get(ctx, "en:Shuruppak")
	if err != nil || got1.Value != "payload-for-en:Shuruppak" || calls.Load() != 1 {
		t.Fatalf("unexpected cold miss result: %+v (calls=%d, err=%v)", got1, calls.Load(), err)
	}

	// 2. Fresh hit within TTL avoids fetcher completely
	advance(30 * time.Minute)
	got2, err := cache.Get(ctx, "en:Shuruppak")
	if err != nil || got2.Value != got1.Value || calls.Load() != 1 {
		t.Fatalf("expected fresh disk hit without upstream call, calls=%d err=%v", calls.Load(), err)
	}

	// 3. Expired TTL triggers conditional revalidation; 304 refreshes FetchedAt
	advance(45 * time.Minute)
	mode = "304"
	got3, err := cache.Get(ctx, "en:Shuruppak")
	if err != nil || got3.Value != got1.Value || calls.Load() != 2 {
		t.Fatalf("expected 304 revalidation, calls=%d err=%v", calls.Load(), err)
	}

	// 4. Expired TTL + upstream error serves stale cached payload
	advance(2 * time.Hour)
	mode = "err"
	got4, err := cache.Get(ctx, "en:Shuruppak")
	if err != nil || got4.Value != got1.Value || calls.Load() != 3 {
		t.Fatalf("expected stale-on-error fallback, got=%+v calls=%d err=%v", got4, calls.Load(), err)
	}
}

func TestCache_SingleflightSurvivesOneCallerCancelling(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	cache, err := lookupcache.New[string](lookupcache.Options{
		Dir:      t.TempDir(),
		FreshTTL: time.Hour,
	}, func(_ context.Context, _ string, _ lookupcache.Validators) (lookupcache.FetchResult[string], error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return lookupcache.FetchResult[string]{Value: "coalesced-article"}, nil
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	ctxCancel, cancel := context.WithCancel(context.Background())
	errCh1 := make(chan error, 1)
	go func() {
		_, e := cache.Get(ctxCancel, "en:Gilgamesh")
		errCh1 <- e
	}()

	<-started

	// Second concurrent caller joins the same singleflight
	resCh2 := make(chan lookupcache.Entry[string], 1)
	errCh2 := make(chan error, 1)
	go func() {
		v, e := cache.Get(context.Background(), "en:Gilgamesh")
		if e != nil {
			errCh2 <- e
			return
		}
		resCh2 <- v
	}()

	// Cancel caller 1 while upstream is still in flight; caller 2 must still succeed!
	cancel()
	if err1 := <-errCh1; !errors.Is(err1, context.Canceled) {
		t.Fatalf("expected caller 1 to unblock with context.Canceled, got %v", err1)
	}

	close(release)
	select {
	case err2 := <-errCh2:
		t.Fatalf("caller 2 failed after caller 1 cancelled: %v", err2)
	case got2 := <-resCh2:
		if got2.Value != "coalesced-article" || calls.Load() != 1 {
			t.Fatalf("expected 1 upstream call and coalesced value, got %+v (calls=%d)", got2, calls.Load())
		}
	}
}
