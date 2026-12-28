package politehttp_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tinywideclouds.com/webcache/pkg/politehttp"
)

func TestClient_UserAgentValidationInline429Retry304AndCooldown(t *testing.T) {
	if _, err := politehttp.NewClient(politehttp.Config{}); err == nil {
		t.Fatalf("expected error for missing User-Agent")
	}
	if _, err := politehttp.NewClient(politehttp.Config{UserAgent: "Go-http-client/2.0"}); err == nil {
		t.Fatalf("expected error for default Go-http-client User-Agent")
	}

	var hits atomic.Int32
	mode := "retry-once"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if mode == "retry-once" && n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if mode == "cooldown" {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.Header().Set("ETag", `"v1"`)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte("ok-body"))
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC)
	cli, err := politehttp.NewClient(politehttp.Config{
		UserAgent:      "ThinkSpace/0.1 (dev@tinywideclouds.com)",
		RetryOnceOn429: true,
		MaxInlineRetry: 2 * time.Second,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	ctx := context.Background()

	// 1. Short Retry-After (1s) retries inline and succeeds
	res, err := cli.Get(ctx, politehttp.Request{URL: srv.URL + "/doc"})
	if err != nil || string(res.Body) != "ok-body" || res.ETag != `"v1"` {
		t.Fatalf("Get failed: res=%+v err=%v", res, err)
	}

	// 2. Conditional ETag returns NotModified=true
	res304, err := cli.Get(ctx, politehttp.Request{URL: srv.URL + "/doc", ETag: `"v1"`})
	if err != nil || !res304.NotModified {
		t.Fatalf("expected 304 NotModified, got %+v (err=%v)", res304, err)
	}

	// 3. Long Retry-After (120s) enters host cooldown and blocks immediate subsequent hits
	mode = "cooldown"
	if _, err := cli.Get(ctx, politehttp.Request{URL: srv.URL + "/doc"}); err == nil {
		t.Fatalf("expected 503 error")
	}
	hitsAfter503 := hits.Load()
	_, err = cli.Get(ctx, politehttp.Request{URL: srv.URL + "/other"})
	if !errors.Is(err, politehttp.ErrHostCoolingDown) || hits.Load() != hitsAfter503 {
		t.Fatalf("expected ErrHostCoolingDown with zero extra upstream hits, err=%v hits=%d", err, hits.Load())
	}
}