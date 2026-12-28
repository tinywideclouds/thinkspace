package wiki

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tinywideclouds.com/content/wiki/internal/mediawiki"
	"github.com/tinywideclouds.com/content/wiki/internal/parsoid"
	"github.com/tinywideclouds.com/webcache/pkg/content"
	"github.com/tinywideclouds.com/webcache/pkg/lookupcache"
)

var (
	_ content.Source   = (*Service)(nil)
	_ content.Outliner = (*Service)(nil)
)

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

func (s *Service) Outline(ctx context.Context, rawURI string) (content.Outline, error) {
	coord, err := ParseCoordinate(rawURI)
	if err != nil {
		return content.Outline{}, err
	}
	entry, err := s.cache.Get(ctx, coord.CacheKey())
	if err != nil {
		return content.Outline{}, err
	}
	art := entry.Value
	secs := make([]content.SectionMeta, len(art.Sections))
	for i, sec := range art.Sections {
		secs[i] = content.SectionMeta{
			ID:      sec.ID,
			Heading: sec.Heading,
			Level:   sec.Level,
			Bytes:   sec.Bytes,
		}
	}
	var parentURI string
	if coord.Section != "" {
		parentCoord := coord
		parentCoord.Section = ""
		parentURI = parentCoord.URI(s.cfg.DefaultFormat)
	}
	return content.Outline{
		URI:        coord.URI(s.cfg.DefaultFormat),
		ParentURI:  parentURI,
		SourceURL:  art.CanonicalURL,
		RevisionID: art.RevisionID,
		FetchedAt:  entry.FetchedAt,
		License:    LicenseCCBYSA,
		Title:      art.Title,
		Languages:  []string{art.Lang},
		Links:      art.Links,
		Sections:   secs,
		TotalBytes: art.TotalBytes,
	}, nil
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

	return Deliver(coord, entry.Value, entry.FetchedAt, opts)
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
		return lookupcache.FetchResult[Article]{}, fmt.Errorf("wiki: invalid cache key %q", key)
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
		return lookupcache.FetchResult[Article]{}, fmt.Errorf("wiki: pruning parsoid HTML: %w", err)
	}

	selfSlugLower := strings.ToLower(strings.ReplaceAll(resp.FinalTitle, " ", "_"))
	seenArticleLinks := make(map[string]struct{})
	var articleLinks []string

	sections := make([]CachedSection, 0, len(prunedSections))
	totalBytes := 0
	for _, ps := range prunedSections {
		secLinks := make([]string, 0, len(ps.Links))
		for _, targetSlug := range ps.Links {
			if strings.ToLower(targetSlug) == selfSlugLower {
				continue
			}
			linkURI := fmt.Sprintf("wiki://%s/%s", lang, targetSlug)
			secLinks = append(secLinks, linkURI)

			lowerKey := strings.ToLower(linkURI)
			if _, exists := seenArticleLinks[lowerKey]; !exists {
				seenArticleLinks[lowerKey] = struct{}{}
				articleLinks = append(articleLinks, linkURI)
			}
		}

		sections = append(sections, CachedSection{
			ID:        ps.ID,
			Heading:   ps.Heading,
			Level:     ps.Level,
			CleanHTML: ps.CleanHTML,
			Bytes:     ps.Bytes,
			Links:     secLinks,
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
			Links:        articleLinks,
			TotalBytes:   totalBytes,
		},
		ETag:         resp.ETag,
		LastModified: resp.LastModified,
	}, nil
}