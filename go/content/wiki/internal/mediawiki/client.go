package mediawiki

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tinywideclouds.com/webcache/pkg/politehttp"
)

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
	baseURLPattern string
	http           *politehttp.Client
}

func NewClient(cfg ClientConfig) (*Client, error) {
	pattern := strings.TrimSpace(cfg.BaseURLPattern)
	if pattern == "" {
		pattern = "https://%s.wikipedia.org/w/rest.php/v1/page/%s/html"
	}
	ph, err := politehttp.NewClient(politehttp.Config{
		UserAgent:      cfg.UserAgent,
		MaxBytes:       cfg.MaxBytes,
		RetryOnceOn429: true,
		MaxInlineRetry: 5 * time.Second,
		HTTPClient:     cfg.HTTPClient,
	})
	if err != nil {
		return nil, fmt.Errorf("mediawiki: %w", err)
	}
	return &Client{
		baseURLPattern: pattern,
		http:           ph,
	}, nil
}

func (c *Client) FetchPageHTML(ctx context.Context, lang, slug, etag, lastModified string) (HTMLResponse, error) {
	endpoint := fmt.Sprintf(c.baseURLPattern, lang, url.PathEscape(slug))

	resp, err := c.http.Get(ctx, politehttp.Request{
		URL:          endpoint,
		Accept:       "text/html; charset=utf-8",
		ETag:         etag,
		LastModified: lastModified,
	})
	if err != nil {
		return HTMLResponse{}, fmt.Errorf("mediawiki %s:%s: %w", lang, slug, err)
	}
	if resp.NotModified {
		return HTMLResponse{
			ETag:         resp.ETag,
			LastModified: resp.LastModified,
			NotModified:  true,
		}, nil
	}

	finalSlug := extractFinalSlug(resp.FinalURL, slug)
	return HTMLResponse{
		FinalTitle:   strings.ReplaceAll(finalSlug, "_", " "),
		CanonicalURL: fmt.Sprintf("https://%s.wikipedia.org/wiki/%s", lang, url.PathEscape(finalSlug)),
		RevisionID:   parseRevisionFromETag(resp.ETag),
		ETag:         resp.ETag,
		LastModified: resp.LastModified,
		HTML:         resp.Body,
	}, nil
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