package llmcontent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tinywideclouds.com/content/gutenberg/pkg/gutenberg"
	"github.com/tinywideclouds.com/content/wiki/pkg/wiki"
	"github.com/tinywideclouds.com/webcache/pkg/content"
)

const (
	DefaultSoftMaxTokens          = 25000
	DefaultHardMaxTokens          = 120000
	DefaultGutenbergSyncInterval  = 24 * time.Hour
	DefaultUserAgent              = "ThinkSpace/0.1 (https://tinywideclouds.com; dev@tinywideclouds.com)"
)

// TokenEstimator estimates LLM token count for a UTF-8 string.
type TokenEstimator func(text string) int

// DefaultEstimateTokens uses a fast ~4 runes/token heuristic when no external estimator is supplied.
func DefaultEstimateTokens(text string) int {
	n := utf8.RuneCountInString(text)
	if n == 0 {
		return 0
	}
	return max(1, (n+3)/4)
}

func estimateTokensFromBytes(byteCount int) int {
	if byteCount <= 0 {
		return 0
	}
	return max(1, (byteCount+3)/4)
}

type Config struct {
	BaseDir               string // Root directory for provider caches & Gutenberg BadgerDB (e.g. <root>/.webcache)
	InMemoryDB            bool   // Ephemeral Gutenberg DB for tests
	UserAgent             string
	SoftMaxTokens         int           // Threshold above which Inspect flags Oversized=true and un-confirmed reads emit TOC (default: 25,000)
	HardMaxTokens         int           // Hard ceiling even when #full is requested (default: 120,000; 0 = unlimited)
	GutenbergSyncInterval time.Duration // Default: 24h
	GutenbergFeedURL      string        // Optional test override
	GutenbergMirrors      []gutenberg.Mirror
	WikiBaseURLPattern    string // Optional test override
	HTTPClient            *http.Client
	EstimateTokens        TokenEstimator
}

type Suggestion struct {
	Source    string   `json:"source"`
	ID        string   `json:"id"`
	URI       string   `json:"uri"`
	SourceURL string   `json:"sourceUrl"`
	Title     string   `json:"title"`
	Subtitle  string   `json:"subtitle,omitempty"`
	Languages []string `json:"languages,omitempty"`
	Score     float64  `json:"score"`
}

type SectionOption struct {
	ID              string `json:"id"`
	Heading         string `json:"heading"`
	Level           int    `json:"level"`
	Bytes           int    `json:"bytes"`
	EstimatedTokens int    `json:"estimatedTokens"`
	URI             string `json:"uri"`
}

type Inspection struct {
	Source          string          `json:"source"`
	URI             string          `json:"uri"`
	TOCURI          string          `json:"tocUri"`
	FullURI         string          `json:"fullUri"`
	SourceURL       string          `json:"sourceUrl"`
	Title           string          `json:"title"`
	Authors         []string        `json:"authors,omitempty"`
	Languages       []string        `json:"languages,omitempty"`
	License         string          `json:"license,omitempty"`
	TotalBytes      int             `json:"totalBytes"`
	EstimatedTokens int             `json:"estimatedTokens"`
	SoftMaxTokens   int             `json:"softMaxTokens"`
	Oversized       bool            `json:"oversized"`
	Warning         string          `json:"warning,omitempty"`
	Sections        []SectionOption `json:"sections"`
}

type ContextDocument struct {
	URI        string `json:"uri"`
	SourceURL  string `json:"sourceUrl"`
	Title      string `json:"title"`
	License    string `json:"license,omitempty"`
	Content    string `json:"content"`
	TokenCount int    `json:"tokenCount"`
	Truncated  bool   `json:"truncated,omitempty"`
}

type Service struct {
	cfg            Config
	wiki           *wiki.Service
	gutenberg      *gutenberg.Service
	sources        []content.Source
	estimateTokens TokenEstimator
	handler        http.Handler
}

func New(cfg Config) (*Service, error) {
	if !cfg.InMemoryDB && strings.TrimSpace(cfg.BaseDir) == "" {
		return nil, errors.New("llmcontent: BaseDir is required unless InMemoryDB is true")
	}
	if strings.TrimSpace(cfg.UserAgent) == "" {
		cfg.UserAgent = DefaultUserAgent
	}
	if cfg.SoftMaxTokens <= 0 {
		cfg.SoftMaxTokens = DefaultSoftMaxTokens
	}
	if cfg.HardMaxTokens <= 0 {
		cfg.HardMaxTokens = DefaultHardMaxTokens
	}
	if cfg.GutenbergSyncInterval <= 0 {
		cfg.GutenbergSyncInterval = DefaultGutenbergSyncInterval
	}
	est := cfg.EstimateTokens
	if est == nil {
		est = DefaultEstimateTokens
	}

	wikiCacheDir := filepath.Join(cfg.BaseDir, "wiki")
	gutenbergDBDir := filepath.Join(cfg.BaseDir, "gutenberg", "catalog")
	gutenbergTextDir := filepath.Join(cfg.BaseDir, "gutenberg", "texts")

	wikiSvc, err := wiki.NewService(wiki.Config{
		CacheDir:       wikiCacheDir,
		UserAgent:      cfg.UserAgent,
		BaseURLPattern: cfg.WikiBaseURLPattern,
		HTTPClient:     cfg.HTTPClient,
	})
	if err != nil {
		return nil, fmt.Errorf("llmcontent: init wiki: %w", err)
	}

	pgSvc, err := gutenberg.NewService(gutenberg.Config{
		DBDir:           gutenbergDBDir,
		InMemoryDB:      cfg.InMemoryDB,
		CacheDir:        gutenbergTextDir,
		FeedURL:         cfg.GutenbergFeedURL,
		MinSyncInterval: cfg.GutenbergSyncInterval,
		Mirrors:         cfg.GutenbergMirrors,
		UserAgent:       cfg.UserAgent,
		HTTPClient:      cfg.HTTPClient,
	})
	if err != nil {
		return nil, fmt.Errorf("llmcontent: init gutenberg: %w", err)
	}

	svc := &Service{
		cfg:            cfg,
		wiki:           wikiSvc,
		gutenberg:      pgSvc,
		sources:        []content.Source{wikiSvc, pgSvc},
		estimateTokens: est,
	}
	svc.handler = newHTTPHandler(svc)
	return svc, nil
}

func (s *Service) Close() error {
	if s == nil || s.gutenberg == nil {
		return nil
	}
	return s.gutenberg.Close()
}

func (s *Service) Handler() http.Handler {
	return s.handler
}

func (s *Service) Wiki() *wiki.Service {
	return s.wiki
}

func (s *Service) Gutenberg() *gutenberg.Service {
	return s.gutenberg
}

func (s *Service) Sources() []content.Source {
	return append([]content.Source(nil), s.sources...)
}

// SyncCatalogs refreshes background catalogs (such as Project Gutenberg's pg_catalog.csv.gz),
// respecting MinSyncInterval so repeated startups do not hit upstream networks unnecessarily.
func (s *Service) SyncCatalogs(ctx context.Context) (gutenberg.SyncResult, error) {
	return s.gutenberg.Sync(ctx)
}

// Match checks whether rawURI belongs to any registered content.Source (wiki or gutenberg).
func (s *Service) Match(rawURI string) (source content.Source, canonicalURI string, ok bool) {
	baseURI, directive := splitSpecialFragment(rawURI)
	for _, src := range s.sources {
		if canonical, matched := src.Match(baseURI); matched {
			if directive != "" {
				canonical = attachFragment(canonical, directive)
			}
			return src, canonical, true
		}
	}
	return nil, "", false
}

// Search queries a searchable catalog provider (currently "gutenberg" / "pg" / "g").
func (s *Service) Search(ctx context.Context, sourceName string, query string, lang string, limit int) ([]Suggestion, error) {
	switch strings.ToLower(strings.TrimSpace(sourceName)) {
	case "", "gutenberg", "pg", "g":
		hits := s.gutenberg.SearchContext(ctx, gutenberg.SearchQuery{
			Text:     query,
			Language: lang,
			Type:     "Text",
			Limit:    limit,
		})
		out := make([]Suggestion, 0, len(hits))
		for _, h := range hits {
			subtitle := strings.Join(h.Book.Authors, "; ")
			out = append(out, Suggestion{
				Source:    "gutenberg",
				ID:        fmt.Sprintf("%d", h.Book.ID),
				URI:       h.Book.URI(),
				SourceURL: h.Book.SourceURL(),
				Title:     h.Book.Title,
				Subtitle:  subtitle,
				Languages: h.Book.Languages,
				Score:     h.Score,
			})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("llmcontent: search is not supported for source %q", sourceName)
	}
}

// Inspect performs asynchronous preflight inspection on a URI (for example right after attaching
// a `!g war and peace` chip), warming lookupcache and returning estimated token counts + navigable sections.
func (s *Service) Inspect(ctx context.Context, rawURI string) (Inspection, error) {
	src, canonical, ok := s.Match(rawURI)
	if !ok {
		return Inspection{}, fmt.Errorf("llmcontent: unrecognized content URI %q", rawURI)
	}
	outliner, hasOutline := src.(content.Outliner)
	if !hasOutline {
		return Inspection{}, fmt.Errorf("llmcontent: source %q does not support outline inspection", src.Scheme())
	}

	baseCanonical := stripFragment(canonical)
	outline, err := outliner.Outline(ctx, baseCanonical)
	if err != nil {
		return Inspection{}, err
	}

	estTotal := estimateTokensFromBytes(outline.TotalBytes)
	oversized := estTotal > s.cfg.SoftMaxTokens

	secOpts := make([]SectionOption, len(outline.Sections))
	for i, sec := range outline.Sections {
		secOpts[i] = SectionOption{
			ID:              sec.ID,
			Heading:         sec.Heading,
			Level:           sec.Level,
			Bytes:           sec.Bytes,
			EstimatedTokens: estimateTokensFromBytes(sec.Bytes),
			URI:             attachFragment(outline.URI, sec.ID),
		}
	}

	var warning string
	if oversized {
		warning = fmt.Sprintf(
			"%q is ~%d tokens (soft limit %d). Choose a section, attach #toc, or confirm #full.",
			outline.Title, estTotal, s.cfg.SoftMaxTokens,
		)
	}

	return Inspection{
		Source:          src.Scheme(),
		URI:             outline.URI,
		TOCURI:          attachFragment(outline.URI, "toc"),
		FullURI:         attachFragment(outline.URI, "full"),
		SourceURL:       outline.SourceURL,
		Title:           outline.Title,
		Authors:         outline.Authors,
		Languages:       outline.Languages,
		License:         outline.License,
		TotalBytes:      outline.TotalBytes,
		EstimatedTokens: estTotal,
		SoftMaxTokens:   s.cfg.SoftMaxTokens,
		Oversized:       oversized,
		Warning:         warning,
		Sections:        secOpts,
	}, nil
}

// ReadForContext resolves a `wiki://` or `gutenberg://` URI into an LLM-ready ContextDocument,
// honoring `#toc`, `#full`, and `#<section>` fragments and protecting prompts from un-confirmed oversized books.
func (s *Service) ReadForContext(ctx context.Context, rawURI string) (ContextDocument, error) {
	src, canonical, ok := s.Match(rawURI)
	if !ok {
		return ContextDocument{}, fmt.Errorf("llmcontent: unrecognized content URI %q", rawURI)
	}

	baseURI, directive := splitSpecialFragment(rawURI)
	frag := extractFragment(canonical)
	if directive != "" {
		frag = directive
	}

	// 1. Explicit #toc request -> render lightweight LLM section directory from Outline
	if strings.EqualFold(frag, "toc") {
		insp, err := s.Inspect(ctx, baseURI)
		if err != nil {
			return ContextDocument{}, err
		}
		body := formatLLMDirectoryMarkdown(insp, false)
		return ContextDocument{
			URI:        insp.TOCURI,
			SourceURL:  insp.SourceURL,
			Title:      insp.Title,
			License:    insp.License,
			Content:    body,
			TokenCount: s.estimateTokens(body),
		}, nil
	}

	// 2. Un-fragmented request -> check Outline first so an un-confirmed 800k-token novel degrades safely to TOC
	explicitFull := strings.EqualFold(frag, "full")
	if frag == "" {
		if outliner, isOutliner := src.(content.Outliner); isOutliner {
			if outline, outErr := outliner.Outline(ctx, stripFragment(canonical)); outErr == nil {
				if estimateTokensFromBytes(outline.TotalBytes) > s.cfg.SoftMaxTokens && len(outline.Sections) > 1 {
					insp, inspErr := s.Inspect(ctx, stripFragment(canonical))
					if inspErr == nil {
						body := formatLLMDirectoryMarkdown(insp, true)
						return ContextDocument{
							URI:        insp.URI,
							SourceURL:  insp.SourceURL,
							Title:      insp.Title,
							License:    insp.License,
							Content:    body,
							TokenCount: s.estimateTokens(body),
							Truncated:  true,
						}, nil
					}
				}
			}
		}
	}

	fetchURI := canonical
	if explicitFull {
		fetchURI = stripFragment(canonical)
	}

	doc, err := src.Fetch(ctx, fetchURI, content.FetchOptions{Format: content.FormatMarkdown})
	if err != nil {
		return ContextDocument{}, err
	}

	body := doc.Body
	tokens := s.estimateTokens(body)
	truncated := false

	if s.cfg.HardMaxTokens > 0 && tokens > s.cfg.HardMaxTokens {
		maxRunes := s.cfg.HardMaxTokens * 4
		runes := []rune(body)
		if len(runes) > maxRunes {
			body = strings.TrimSpace(string(runes[:maxRunes])) +
				fmt.Sprintf("\n\n[LLM Content Notice: Truncated at %d tokens hard ceiling. Attach a specific `#section` URI to inspect later chapters.]\n", s.cfg.HardMaxTokens)
			tokens = s.estimateTokens(body)
			truncated = true
		}
	}

	outURI := doc.URI
	if explicitFull {
		outURI = attachFragment(stripFragment(doc.URI), "full")
	}

	return ContextDocument{
		URI:        outURI,
		SourceURL:  doc.SourceURL,
		Title:      doc.Title,
		License:    doc.License,
		Content:    body,
		TokenCount: tokens,
		Truncated:  truncated,
	}, nil
}

func formatLLMDirectoryMarkdown(insp Inspection, autoFallback bool) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "source: %s\n", insp.SourceURL)
	fmt.Fprintf(&b, "title: %q\n", insp.Title)
	if len(insp.Authors) > 0 {
		fmt.Fprintf(&b, "authors: %q\n", strings.Join(insp.Authors, "; "))
	}
	if insp.License != "" {
		fmt.Fprintf(&b, "license: %s\n", insp.License)
	}
	b.WriteString("view: table_of_contents\n---\n\n")
	fmt.Fprintf(&b, "# %s — Table of Contents\n\n", insp.Title)

	if autoFallback {
		fmt.Fprintf(&b, "> **Context Budget Guard:** Full text is ~%d tokens (soft limit %d tokens), so this Table of Contents was attached instead of the entire work. Attach a specific section URI below (or `%s` if full-text ingestion is genuinely intended).\n\n",
			insp.EstimatedTokens, insp.SoftMaxTokens, insp.FullURI)
	} else {
		fmt.Fprintf(&b, "Full work is ~%d tokens across %d sections.\n\n", insp.EstimatedTokens, len(insp.Sections))
	}

	b.WriteString("## Available Sections\n\n")
	for _, sec := range insp.Sections {
		fmt.Fprintf(&b, "- `%s` — **%s** (~%d tokens)\n", sec.URI, sec.Heading, sec.EstimatedTokens)
	}
	return b.String()
}

func splitSpecialFragment(rawURI string) (base string, special string) {
	idx := strings.IndexByte(rawURI, '#')
	if idx == -1 {
		return rawURI, ""
	}
	frag := strings.TrimSpace(rawURI[idx+1:])
	if strings.EqualFold(frag, "toc") || strings.EqualFold(frag, "full") {
		return rawURI[:idx], strings.ToLower(frag)
	}
	return rawURI, ""
}

func extractFragment(rawURI string) string {
	u, err := url.Parse(rawURI)
	if err == nil && u.Fragment != "" {
		decoded, decErr := url.PathUnescape(u.Fragment)
		if decErr == nil {
			return strings.TrimSpace(decoded)
		}
		return strings.TrimSpace(u.Fragment)
	}
	if _, frag, ok := strings.Cut(rawURI, "#"); ok {
		return strings.TrimSpace(frag)
	}
	return ""
}

func stripFragment(rawURI string) string {
	if idx := strings.IndexByte(rawURI, '#'); idx != -1 {
		return rawURI[:idx]
	}
	return rawURI
}

func attachFragment(baseURI, frag string) string {
	cleanBase := stripFragment(baseURI)
	if strings.TrimSpace(frag) == "" {
		return cleanBase
	}
	return cleanBase + "#" + strings.TrimSpace(frag)
}

// SetResearchMode toggles the optional in-memory Project Gutenberg subject/topic discovery index.
func (s *Service) SetResearchMode(ctx context.Context, enabled bool) error {
	return s.gutenberg.SetResearchMode(ctx, enabled)
}

func (s *Service) ResearchMode() bool {
	return s.gutenberg.ResearchMode()
}

// DiscoverGutenbergByTopics suggests primary-source Gutenberg texts matching topics when Research Mode is active.
func (s *Service) DiscoverGutenbergByTopics(topics []string, excludeIDs map[int]bool, lang string, limit int) []Suggestion {
	hits := s.gutenberg.DiscoverByTopics(topics, excludeIDs, lang, limit)
	out := make([]Suggestion, 0, len(hits))
	for _, h := range hits {
		out = append(out, Suggestion{
			Source:    "gutenberg",
			ID:        fmt.Sprintf("%d", h.Book.ID),
			URI:       h.Book.URI(),
			SourceURL: h.Book.SourceURL(),
			Title:     h.Book.Title,
			Subtitle:  strings.Join(h.Book.Authors, "; "),
			Languages: h.Book.Languages,
			Score:     h.Score,
		})
	}
	return out
}