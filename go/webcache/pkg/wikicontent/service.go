package wikicontent

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tinywideclouds.com/webcache/internal/mediawiki"
	"github.com/tinywideclouds.com/webcache/internal/parsoid"
	"github.com/tinywideclouds.com/webcache/pkg/content"
	"github.com/tinywideclouds.com/webcache/pkg/lookupcache"
)

// Compile-time check that *Service implements content.Source.
var _ content.Source = (*Service)(nil)

type Config struct {
	CacheDir          string
	UserAgent         string
	FreshTTL          time.Duration // Default: 72h
	MaxConcurrentHTTP int           // Default: 3
	DefaultFormat     content.DeliveryFormat
	KeepInfoboxes     bool
	KeepLinks         bool
	BaseURLPattern    string
	HTTPClient        *http.Client
}

type Service struct {
	cfg    Config
	mw     *mediawiki.Client
	pruner *parsoid.Pruner
	cache  *lookupcache.Cache[Article]
}

func NewService(cfg Config) (*Service, error) {
	if cfg.FreshTTL <= 0 {
		cfg.FreshTTL = 72 * time.Hour
	}
	if cfg.MaxConcurrentHTTP <= 0 {
		cfg.MaxConcurrentHTTP = 3
	}
	if cfg.DefaultFormat == "" {
		cfg.DefaultFormat = content.FormatMarkdown
	} else if _, err := content.ParseFormat(string(cfg.DefaultFormat)); err != nil {
		return nil, err
	}

	mwClient, err := mediawiki.NewClient(mediawiki.ClientConfig{
		UserAgent:      cfg.UserAgent,
		BaseURLPattern: cfg.BaseURLPattern,
		HTTPClient:     cfg.HTTPClient,
	})
	if err != nil {
		return nil, err
	}

	svc := &Service{
		cfg:    cfg,
		mw:     mwClient,
		pruner: parsoid.NewPruner(),
	}

	cache, err := lookupcache.New[Article](lookupcache.Options{
		Dir:               cfg.CacheDir,
		FreshTTL:          cfg.FreshTTL,
		MaxConcurrent:     cfg.MaxConcurrentHTTP,
		AllowStaleOnError: true,
	}, svc.fetchAndPrune)
	if err != nil {
		return nil, err
	}
	svc.cache = cache

	return svc, nil
}

func (s *Service) Scheme() string {
	return "wiki"
}

func (s *Service) Match(rawURI string) (string, bool) {
	coord, err := ParseCoordinate(rawURI)
	if err != nil {
		return "", false
	}
	fmtPref := coord.Format
	if fmtPref == "" && s != nil {
		fmtPref = s.cfg.DefaultFormat
	}
	return coord.URI(fmtPref), true
}

func (s *Service) Fetch(ctx context.Context, rawURI string, opts content.FetchOptions) (content.Document, error) {
	coord, err := ParseCoordinate(rawURI)
	if err != nil {
		return content.Document{}, err
	}

	entry, err := s.cache.Get(ctx, coord.CacheKey())
	if err != nil {
		return content.Document{}, err
	}

	if opts.Format == "" && coord.Format == "" {
		opts.Format = s.cfg.DefaultFormat
	}

	return Deliver(coord, entry.Value, opts)
}

func (s *Service) GetArticle(ctx context.Context, rawURI string) (Article, error) {
	coord, err := ParseCoordinate(rawURI)
	if err != nil {
		return Article{}, err
	}
	entry, err := s.cache.Get(ctx, coord.CacheKey())
	if err != nil {
		return Article{}, err
	}
	return entry.Value, nil
}

func (s *Service) fetchAndPrune(ctx context.Context, key string, val lookupcache.Validators) (lookupcache.FetchResult[Article], error) {
	lang, slug, ok := strings.Cut(key, ":")
	if !ok || lang == "" || slug == "" {
		return lookupcache.FetchResult[Article]{}, fmt.Errorf("wikicontent: invalid cache key %q", key)
	}

	resp, err := s.mw.FetchPageHTML(ctx, lang, slug, val.ETag, val.LastModified)
	if err != nil {
		return lookupcache.FetchResult[Article]{}, err
	}
	if resp.NotModified {
		return lookupcache.FetchResult[Article]{
			ETag:         resp.ETag,
			LastModified: resp.LastModified,
			NotModified:  true,
		}, nil
	}

	prunedSections, err := s.pruner.Prune(resp.HTML, parsoid.PruneOptions{
		KeepInfoboxes: s.cfg.KeepInfoboxes,
		KeepLinks:     s.cfg.KeepLinks,
	})
	if err != nil {
		return lookupcache.FetchResult[Article]{}, fmt.Errorf("wikicontent: pruning parsoid HTML: %w", err)
	}

	sections := make([]CachedSection, 0, len(prunedSections))
	totalBytes := 0
	for _, ps := range prunedSections {
		sections = append(sections, CachedSection{
			ID:        ps.ID,
			Heading:   ps.Heading,
			Level:     ps.Level,
			CleanHTML: ps.CleanHTML,
			Bytes:     ps.Bytes,
		})
		totalBytes += ps.Bytes
	}

	return lookupcache.FetchResult[Article]{
		Value: Article{
			Lang:         lang,
			Title:        resp.FinalTitle,
			CanonicalURL: resp.CanonicalURL,
			RevisionID:   resp.RevisionID,
			Sections:     sections,
			TotalBytes:   totalBytes,
		},
		ETag:         resp.ETag,
		LastModified: resp.LastModified,
	}, nil
}
