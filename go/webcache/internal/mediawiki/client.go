package mediawiki

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultMaxBytes = 16 * 1024 * 1024 // 16 MiB cap on raw Parsoid HTML

type ClientConfig struct {
	UserAgent      string
	BaseURLPattern string // Default: "https://%s.wikipedia.org/w/rest.php/v1/page/%s/html"
	MaxBytes       int64
	HTTPClient     *http.Client
}

type HTMLResponse struct {
	FinalTitle   string
	CanonicalURL string
	RevisionID   string
	ETag         string
	LastModified string
	HTML         []byte
	NotModified  bool
}

type Client struct {
	userAgent      string
	baseURLPattern string
	maxBytes       int64
	httpClient     *http.Client
}

func NewClient(cfg ClientConfig) (*Client, error) {
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" || strings.HasPrefix(strings.ToLower(ua), "go-http-client") {
		return nil, errors.New("mediawiki: compliant User-Agent is required (e.g. 'ThinkSpace/0.1 (contact@domain.com)')")
	}
	pattern := strings.TrimSpace(cfg.BaseURLPattern)
	if pattern == "" {
		pattern = "https://%s.wikipedia.org/w/rest.php/v1/page/%s/html"
	}
	maxBytes := cfg.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		userAgent:      ua,
		baseURLPattern: pattern,
		maxBytes:       maxBytes,
		httpClient:     hc,
	}, nil
}

func (c *Client) FetchPageHTML(ctx context.Context, lang, slug, etag, lastModified string) (HTMLResponse, error) {
	escapedSlug := url.PathEscape(slug)
	endpoint := fmt.Sprintf(c.baseURLPattern, lang, escapedSlug)

	for attempt := range 2 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return HTMLResponse{}, err
		}
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept", "text/html; charset=utf-8")
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if lastModified != "" {
			req.Header.Set("If-Modified-Since", lastModified)
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return HTMLResponse{}, err
		}

		if resp.StatusCode == http.StatusNotModified {
			_ = resp.Body.Close()
			return HTMLResponse{
				ETag:         resp.Header.Get("ETag"),
				LastModified: resp.Header.Get("Last-Modified"),
				NotModified:  true,
			}, nil
		}

		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt == 0 {
			wait := parseRetryAfter(resp.Header.Get("Retry-After"), 5*time.Second)
			_ = resp.Body.Close()
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return HTMLResponse{}, ctx.Err()
			case <-timer.C:
				continue
			}
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			return HTMLResponse{}, fmt.Errorf("mediawiki HTTP %d for %s:%s: %s", resp.StatusCode, lang, slug, strings.TrimSpace(string(body)))
		}

		rawHTML, readErr := io.ReadAll(io.LimitReader(resp.Body, c.maxBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return HTMLResponse{}, readErr
		}

		finalSlug := extractFinalSlug(resp.Request.URL, slug)
		respETag := resp.Header.Get("ETag")

		return HTMLResponse{
			FinalTitle:   strings.ReplaceAll(finalSlug, "_", " "),
			CanonicalURL: fmt.Sprintf("https://%s.wikipedia.org/wiki/%s", lang, url.PathEscape(finalSlug)),
			RevisionID:   parseRevisionFromETag(respETag),
			ETag:         respETag,
			LastModified: resp.Header.Get("Last-Modified"),
			HTML:         rawHTML,
		}, nil
	}

	return HTMLResponse{}, fmt.Errorf("mediawiki: exhausted retries for %s:%s", lang, slug)
}

func parseRevisionFromETag(etag string) string {
	clean := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	clean = strings.Trim(clean, `"`)
	if rev, _, ok := strings.Cut(clean, "/"); ok && rev != "" {
		return rev
	}
	return clean
}

func extractFinalSlug(finalURL *url.URL, fallback string) string {
	if finalURL == nil {
		return fallback
	}
	rawPath := finalURL.EscapedPath()
	if rawPath == "" {
		rawPath = finalURL.Path
	}
	parts := strings.Split(strings.Trim(rawPath, "/"), "/")
	if len(parts) >= 3 && parts[len(parts)-1] == "html" {
		if decoded, err := url.PathUnescape(parts[len(parts)-2]); err == nil && decoded != "" {
			return decoded
		}
	}
	return fallback
}

func parseRetryAfter(header string, fallback time.Duration) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return fallback
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return fallback
}
