package politehttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMaxBytes        = 16 * 1024 * 1024 // 16 MiB default body cap
	DefaultCooldown        = 2 * time.Minute
	DefaultMaxInlineRetry  = 10 * time.Second
)

// ErrHostCoolingDown indicates the target host recently returned 429/5xx or failed transport
// and is temporarily in cooldown so callers (such as mirror pools) can fail over immediately.
var ErrHostCoolingDown = errors.New("politehttp: host is in cooldown")

// HTTPStatusError represents a non-200/304 upstream HTTP status.
type HTTPStatusError struct {
	StatusCode int
	URL        string
	Body       string
}

func (e *HTTPStatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("HTTP %d from %s: %s", e.StatusCode, e.URL, e.Body)
	}
	return fmt.Sprintf("HTTP %d from %s", e.StatusCode, e.URL)
}

type Config struct {
	UserAgent       string
	MaxBytes        int64
	MaxConcurrent   int           // 0 = unlimited
	DefaultCooldown time.Duration // Cooldown applied to host on 429/502/503/504 or network error (default: 2m)
	MaxInlineRetry  time.Duration // If Retry-After <= MaxInlineRetry and RetryOnceOn429 is true, sleeps and retries once
	RetryOnceOn429  bool
	HTTPClient      *http.Client
	Now             func() time.Time
}

type Request struct {
	URL          string
	Accept       string
	ETag         string
	LastModified string
	MaxBytes     int64 // Optional per-request override; 0 uses Client default
}

type Response struct {
	FinalURL     *url.URL
	StatusCode   int
	Header       http.Header
	Body         []byte
	ETag         string
	LastModified string
	NotModified  bool
}

type Client struct {
	userAgent       string
	maxBytes        int64
	defaultCooldown time.Duration
	maxInlineRetry  time.Duration
	retryOnceOn429  bool
	httpClient      *http.Client
	now             func() time.Time
	sem             chan struct{}

	mu            sync.Mutex
	cooldownUntil map[string]time.Time
}

func ValidateUserAgent(ua string) (string, error) {
	clean := strings.TrimSpace(ua)
	if clean == "" || strings.HasPrefix(strings.ToLower(clean), "go-http-client") {
		return "", errors.New("politehttp: compliant User-Agent is required (e.g. 'ThinkSpace/0.1 (contact@domain.com)')")
	}
	return clean, nil
}

func NewClient(cfg Config) (*Client, error) {
	ua, err := ValidateUserAgent(cfg.UserAgent)
	if err != nil {
		return nil, err
	}
	maxBytes := cfg.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	cooldown := cfg.DefaultCooldown
	if cooldown <= 0 {
		cooldown = DefaultCooldown
	}
	maxInline := cfg.MaxInlineRetry
	if maxInline <= 0 {
		maxInline = DefaultMaxInlineRetry
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var sem chan struct{}
	if cfg.MaxConcurrent > 0 {
		sem = make(chan struct{}, cfg.MaxConcurrent)
	}

	return &Client{
		userAgent:       ua,
		maxBytes:        maxBytes,
		defaultCooldown: cooldown,
		maxInlineRetry:  maxInline,
		retryOnceOn429:  cfg.RetryOnceOn429,
		httpClient:      hc,
		now:             nowFn,
		sem:             sem,
		cooldownUntil:   make(map[string]time.Time),
	}, nil
}

func (c *Client) IsHostCoolingDown(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Host)
	c.mu.Lock()
	defer c.mu.Unlock()
	until, ok := c.cooldownUntil[host]
	return ok && c.now().Before(until)
}

func (c *Client) markHostCooldown(host string, d time.Duration) {
	if host == "" {
		return
	}
	if d <= 0 {
		d = c.defaultCooldown
	}
	c.mu.Lock()
	c.cooldownUntil[strings.ToLower(host)] = c.now().Add(d)
	c.mu.Unlock()
}

func (c *Client) Get(ctx context.Context, reqSpec Request) (Response, error) {
	parsedURL, err := url.Parse(strings.TrimSpace(reqSpec.URL))
	if err != nil {
		return Response{}, fmt.Errorf("politehttp: invalid URL %q: %w", reqSpec.URL, err)
	}
	hostKey := strings.ToLower(parsedURL.Host)
	if c.IsHostCoolingDown(reqSpec.URL) {
		return Response{}, fmt.Errorf("%w: %s", ErrHostCoolingDown, hostKey)
	}

	if c.sem != nil {
		select {
		case c.sem <- struct{}{}:
			defer func() { <-c.sem }()
		case <-ctx.Done():
			return Response{}, ctx.Err()
		}
	}

	limitBytes := reqSpec.MaxBytes
	if limitBytes <= 0 {
		limitBytes = c.maxBytes
	}

	maxAttempts := 1
	if c.retryOnceOn429 {
		maxAttempts = 2
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, reqSpec.URL, nil)
		if reqErr != nil {
			return Response{}, reqErr
		}
		req.Header.Set("User-Agent", c.userAgent)
		if reqSpec.Accept != "" {
			req.Header.Set("Accept", reqSpec.Accept)
		}
		if reqSpec.ETag != "" {
			req.Header.Set("If-None-Match", reqSpec.ETag)
		}
		if reqSpec.LastModified != "" {
			req.Header.Set("If-Modified-Since", reqSpec.LastModified)
		}

		resp, doErr := c.httpClient.Do(req)
		if doErr != nil {
			if ctx.Err() == nil {
				c.markHostCooldown(hostKey, c.defaultCooldown)
			}
			return Response{}, doErr
		}

		if resp.StatusCode == http.StatusNotModified {
			_ = resp.Body.Close()
			return Response{
				FinalURL:     resp.Request.URL,
				StatusCode:   resp.StatusCode,
				Header:       resp.Header,
				ETag:         resp.Header.Get("ETag"),
				LastModified: resp.Header.Get("Last-Modified"),
				NotModified:  true,
			}, nil
		}

		if isThrottleOrTransientStatus(resp.StatusCode) {
			wait := ParseRetryAfter(resp.Header.Get("Retry-After"), c.defaultCooldown)
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			_ = resp.Body.Close()

			if attempt == 0 && c.retryOnceOn429 && wait <= c.maxInlineRetry {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					return Response{}, ctx.Err()
				case <-timer.C:
					continue
				}
			}

			c.markHostCooldown(hostKey, wait)
			return Response{}, &HTTPStatusError{
				StatusCode: resp.StatusCode,
				URL:        reqSpec.URL,
				Body:       strings.TrimSpace(string(snippet)),
			}
		}

		if resp.StatusCode != http.StatusOK {
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			return Response{}, &HTTPStatusError{
				StatusCode: resp.StatusCode,
				URL:        reqSpec.URL,
				Body:       strings.TrimSpace(string(snippet)),
			}
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, limitBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() == nil {
				c.markHostCooldown(hostKey, c.defaultCooldown)
			}
			return Response{}, readErr
		}

		return Response{
			FinalURL:     resp.Request.URL,
			StatusCode:   resp.StatusCode,
			Header:       resp.Header,
			Body:         body,
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
		}, nil
	}

	return Response{}, fmt.Errorf("politehttp: exhausted retries for %s", reqSpec.URL)
}

func isThrottleOrTransientStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func ParseRetryAfter(header string, fallback time.Duration) time.Duration {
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