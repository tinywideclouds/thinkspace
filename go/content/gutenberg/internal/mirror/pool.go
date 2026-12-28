package mirror

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tinywideclouds.com/webcache/pkg/politehttp"
)

const DefaultMaxBookBytes = 16 * 1024 * 1024 // 16 MiB cap on raw book text

type FetchResponse struct {
	MirrorName   string
	ResolvedURL  string
	Body         []byte
	ETag         string
	LastModified string
	NotModified  bool
}

type PoolConfig struct {
	Mirrors         []Mirror
	UserAgent       string
	MaxBytes        int64
	DefaultCooldown time.Duration
	HTTPClient      *http.Client
	Now             func() time.Time
}

type Pool struct {
	mirrors []Mirror
	http    *politehttp.Client
}

func NewPool(cfg PoolConfig) (*Pool, error) {
	mirrors := cfg.Mirrors
	if len(mirrors) == 0 {
		mirrors = DefaultMirrors()
	}
	maxBytes := cfg.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBookBytes
	}
	ph, err := politehttp.NewClient(politehttp.Config{
		UserAgent:       cfg.UserAgent,
		MaxBytes:        maxBytes,
		DefaultCooldown: cfg.DefaultCooldown,
		RetryOnceOn429:  false, // Fail over immediately to next mirror instead of blocking
		HTTPClient:      cfg.HTTPClient,
		Now:             cfg.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("mirror: %w", err)
	}
	return &Pool{
		mirrors: mirrors,
		http:    ph,
	}, nil
}

// Fetch tries each healthy mirror in order, failing over immediately if a mirror host is cooling down or 404s.
func (p *Pool) Fetch(ctx context.Context, id int, etag, lastModified string) (FetchResponse, error) {
	var errs []string
	triedAny := false

	for _, m := range p.mirrors {
		if ctx.Err() != nil {
			return FetchResponse{}, ctx.Err()
		}
		urls := m.CandidateURLs(id)
		if len(urls) == 0 || p.http.IsHostCoolingDown(urls[0]) {
			continue
		}
		triedAny = true

		for _, candidateURL := range urls {
			if ctx.Err() != nil {
				return FetchResponse{}, ctx.Err()
			}
			resp, err := p.http.Get(ctx, politehttp.Request{
				URL:          candidateURL,
				Accept:       "text/plain; charset=utf-8, text/plain",
				ETag:         etag,
				LastModified: lastModified,
			})
			if err == nil {
				return FetchResponse{
					MirrorName:   m.Name(),
					ResolvedURL:  candidateURL,
					Body:         resp.Body,
					ETag:         resp.ETag,
					LastModified: resp.LastModified,
					NotModified:  resp.NotModified,
				}, nil
			}
			errs = append(errs, fmt.Sprintf("%s (%s): %v", m.Name(), candidateURL, err))

			// If the host entered cooldown (429/5xx/network error), skip remaining paths on this mirror.
			if errors.Is(err, politehttp.ErrHostCoolingDown) || p.http.IsHostCoolingDown(candidateURL) {
				break
			}
		}
	}

	if !triedAny {
		return FetchResponse{}, fmt.Errorf("mirror: all mirrors are currently in cooldown for book %d", id)
	}
	return FetchResponse{}, fmt.Errorf("mirror: failed fetching book %d across mirrors: %s", id, strings.Join(errs, "; "))
}