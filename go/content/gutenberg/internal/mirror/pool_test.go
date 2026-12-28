package mirror_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tinywideclouds.com/content/gutenberg/internal/mirror"
)

func TestShardedPath(t *testing.T) {
	cases := map[int]string{
		7:    "0/7",
		84:   "8/84",
		1342: "1/3/4/1342",
	}
	for id, want := range cases {
		if got := mirror.ShardedPath(id); got != want {
			t.Errorf("ShardedPath(%d) = %q, want %q", id, got, want)
		}
	}
}

func TestPool_FailsOverFromRateLimitedMirrorAndRespectsCooldown(t *testing.T) {
	var m1Hits, m2Hits atomic.Int32

	m1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		m1Hits.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(m1.Close)

	m2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m2Hits.Add(1)
		if r.URL.Path == "/1/3/4/1342/1342-0.txt" {
			w.Header().Set("ETag", `"m2-etag"`)
			_, _ = w.Write([]byte("It is a truth universally acknowledged..."))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(m2.Close)

	now := time.Date(2026, 12, 27, 19, 0, 0, 0, time.UTC)
	pool, err := mirror.NewPool(mirror.PoolConfig{
		Mirrors: []mirror.Mirror{
			mirror.NewFlatCacheMirror("primary", m1.URL),
			mirror.NewShardedMirror("backup-sharded", m2.URL),
		},
		UserAgent: "ThinkSpace/0.1 (dev@tinywideclouds.com)",
		Now:       func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewPool failed: %v", err)
	}

	ctx := context.Background()

	// 1. Primary 429s -> fails over to sharded backup
	res1, err := pool.Fetch(ctx, 1342, "", "")
	if err != nil || res1.MirrorName != "backup-sharded" || string(res1.Body) != "It is a truth universally acknowledged..." {
		t.Fatalf("unexpected failover result: %+v (err=%v)", res1, err)
	}

	// 2. Second fetch while primary is cooling down -> skips primary completely!
	_, err = pool.Fetch(ctx, 1342, "", "")
	if err != nil {
		t.Fatalf("second Fetch failed: %v", err)
	}
	if m1Hits.Load() != 1 || m2Hits.Load() != 2 {
		t.Errorf("expected primary skipped during cooldown (m1=%d, m2=%d)", m1Hits.Load(), m2Hits.Load())
	}
}