package lookupcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sync/singleflight"
)

// Validators holds HTTP conditional request validators from a cached entry.
type Validators struct {
	ETag         string
	LastModified string
}

// FetchResult wraps the upstream value or signals a 304 Not Modified hit.
type FetchResult[V any] struct {
	Value        V
	ETag         string
	LastModified string
	NotModified  bool
}

// Fetcher fetches and transforms a key from upstream.
type Fetcher[V any] func(ctx context.Context, key string, validators Validators) (FetchResult[V], error)

// Entry is the persisted envelope written to disk.
type Entry[V any] struct {
	Key          string    `json:"key"`
	Value        V         `json:"value"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
	FetchedAt    time.Time `json:"fetchedAt"`
}

type Options struct {
	Dir               string
	FreshTTL          time.Duration
	FetchTimeout      time.Duration // Bounds shared singleflight upstream calls (default: 45s)
	MaxConcurrent     int           // 0 = unlimited; e.g. 3 for Wikimedia etiquette
	AllowStaleOnError bool
	Now               func() time.Time
}

type Cache[V any] struct {
	opts    Options
	fetcher Fetcher[V]
	sf      singleflight.Group
	sem     chan struct{}
}

func New[V any](opts Options, fetcher Fetcher[V]) (*Cache[V], error) {
	if opts.Dir == "" {
		return nil, errors.New("lookupcache: Dir is required")
	}
	if fetcher == nil {
		return nil, errors.New("lookupcache: fetcher is required")
	}
	if opts.FreshTTL <= 0 {
		opts.FreshTTL = 24 * time.Hour
	}
	if opts.FetchTimeout <= 0 {
		opts.FetchTimeout = 45 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("lookupcache: mkdir %s: %w", opts.Dir, err)
	}

	var sem chan struct{}
	if opts.MaxConcurrent > 0 {
		sem = make(chan struct{}, opts.MaxConcurrent)
	}
	return &Cache[V]{
		opts:    opts,
		fetcher: fetcher,
		sem:     sem,
	}, nil
}

func (c *Cache[V]) Get(ctx context.Context, key string) (Entry[V], error) {
	if err := ctx.Err(); err != nil {
		return Entry[V]{}, err
	}

	now := c.opts.Now()
	cached, hasCached, _ := c.readDisk(key)
	if hasCached && now.Sub(cached.FetchedAt) < c.opts.FreshTTL {
		return cached, nil
	}

	resCh := c.sf.DoChan(key, func() (any, error) {
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.opts.FetchTimeout)
		defer cancel()

		return c.resolveMiss(flightCtx, key)
	})

	select {
	case <-ctx.Done():
		return Entry[V]{}, ctx.Err()
	case res := <-resCh:
		if res.Err != nil {
			return Entry[V]{}, res.Err
		}
		return res.Val.(Entry[V]), nil
	}
}

func (c *Cache[V]) resolveMiss(ctx context.Context, key string) (Entry[V], error) {
	cached, hasCached, _ := c.readDisk(key)
	if hasCached && c.opts.Now().Sub(cached.FetchedAt) < c.opts.FreshTTL {
		return cached, nil
	}

	if c.sem != nil {
		select {
		case c.sem <- struct{}{}:
			defer func() { <-c.sem }()
		case <-ctx.Done():
			return Entry[V]{}, ctx.Err()
		}
	}

	var val Validators
	if hasCached {
		val = Validators{ETag: cached.ETag, LastModified: cached.LastModified}
	}

	fetched, err := c.fetcher(ctx, key, val)
	if err != nil {
		if hasCached && c.opts.AllowStaleOnError {
			return cached, nil
		}
		return Entry[V]{}, err
	}

	nowUTC := c.opts.Now().UTC()
	var updated Entry[V]
	if fetched.NotModified && hasCached {
		updated = cached
		updated.FetchedAt = nowUTC
		if fetched.ETag != "" {
			updated.ETag = fetched.ETag
		}
		if fetched.LastModified != "" {
			updated.LastModified = fetched.LastModified
		}
	} else {
		updated = Entry[V]{
			Key:          key,
			Value:        fetched.Value,
			ETag:         fetched.ETag,
			LastModified: fetched.LastModified,
			FetchedAt:    nowUTC,
		}
	}

	_ = c.writeDiskAtomic(key, updated)
	return updated, nil
}

func (c *Cache[V]) entryPath(key string) string {
	sum := sha256.Sum256([]byte(key))
	hexKey := hex.EncodeToString(sum[:])
	return filepath.Join(c.opts.Dir, hexKey[:2], hexKey+".json")
}

func (c *Cache[V]) readDisk(key string) (Entry[V], bool, error) {
	raw, err := os.ReadFile(c.entryPath(key))
	if err != nil {
		return Entry[V]{}, false, err
	}
	var entry Entry[V]
	if err := json.Unmarshal(raw, &entry); err != nil {
		return Entry[V]{}, false, err
	}
	return entry, true, nil
}

func (c *Cache[V]) writeDiskAtomic(key string, entry Entry[V]) error {
	target := c.entryPath(key)
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, target)
}
