package catalog

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tinywideclouds.com/webcache/pkg/politehttp"
)

const DefaultFeedURL = "https://www.gutenberg.org/cache/epub/feeds/pg_catalog.csv.gz"

type SyncConfig struct {
	FeedURL         string
	UserAgent       string
	MinSyncInterval time.Duration // Skip network completely if last sync was within this window (0 = always check)
	HTTPClient      *http.Client
	Now             func() time.Time
}

type SyncResult struct {
	NotModified bool
	Skipped     bool // True when MinSyncInterval short-circuited without hitting the network
	RecordCount int
	Meta        SourceMeta
}

// SyncFeed conditionally downloads pg_catalog.csv(.gz) and streams it into store.
// Returns Skipped=true when within MinSyncInterval, or NotModified=true on HTTP 304.
func SyncFeed(ctx context.Context, store Store, cfg SyncConfig) (SyncResult, error) {
	if store == nil {
		return SyncResult{}, errors.New("catalog: store is nil")
	}
	ua, err := politehttp.ValidateUserAgent(cfg.UserAgent)
	if err != nil {
		return SyncResult{}, fmt.Errorf("catalog: %w", err)
	}
	feedURL := strings.TrimSpace(cfg.FeedURL)
	if feedURL == "" {
		feedURL = DefaultFeedURL
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	prevMeta, hasPrev, err := store.LoadMeta(ctx)
	if err != nil {
		return SyncResult{}, fmt.Errorf("catalog: loading feed meta: %w", err)
	}

	if hasPrev && cfg.MinSyncInterval > 0 && prevMeta.SourceURL == feedURL && !prevMeta.ImportedAt.IsZero() {
		if nowFn().Sub(prevMeta.ImportedAt) < cfg.MinSyncInterval {
			return SyncResult{
				NotModified: true,
				Skipped:     true,
				RecordCount: prevMeta.RecordCount,
				Meta:        prevMeta,
			}, nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return SyncResult{}, err
	}
	req.Header.Set("User-Agent", ua)
	if hasPrev && prevMeta.SourceURL == feedURL {
		if prevMeta.ETag != "" {
			req.Header.Set("If-None-Match", prevMeta.ETag)
		}
		if prevMeta.LastModified != "" {
			req.Header.Set("If-Modified-Since", prevMeta.LastModified)
		}
	}

	resp, err := hc.Do(req)
	if err != nil {
		return SyncResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified && hasPrev {
		prevMeta.ImportedAt = nowFn().UTC()
		_ = store.SaveMeta(ctx, prevMeta)
		return SyncResult{
			NotModified: true,
			RecordCount: prevMeta.RecordCount,
			Meta:        prevMeta,
		}, nil
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return SyncResult{}, fmt.Errorf("catalog: feed HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	hasher := sha256.New()
	bodyReader := io.TeeReader(resp.Body, hasher)

	var csvReader io.Reader = bodyReader
	if strings.HasSuffix(strings.ToLower(feedURL), ".gz") ||
		strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "gzip") {
		gz, gzErr := gzip.NewReader(bodyReader)
		if gzErr != nil {
			return SyncResult{}, fmt.Errorf("catalog: opening gzip feed: %w", gzErr)
		}
		defer func() { _ = gz.Close() }()
		csvReader = gz
	}

	count, err := IngestCSV(ctx, csvReader, store)
	if err != nil {
		return SyncResult{}, err
	}

	meta := SourceMeta{
		SourceURL:    feedURL,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		ContentHash:  hex.EncodeToString(hasher.Sum(nil)),
		RecordCount:  count,
		ImportedAt:   nowFn().UTC(),
	}
	if err := store.SaveMeta(ctx, meta); err != nil {
		return SyncResult{}, fmt.Errorf("catalog: saving feed meta: %w", err)
	}

	return SyncResult{
		NotModified: false,
		RecordCount: count,
		Meta:        meta,
	}, nil
}