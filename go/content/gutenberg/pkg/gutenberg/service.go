package gutenberg

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tinywideclouds.com/content/gutenberg/internal/catalog"
	"github.com/tinywideclouds.com/content/gutenberg/internal/mirror"
	"github.com/tinywideclouds.com/content/gutenberg/internal/store/badger"
	"github.com/tinywideclouds.com/content/gutenberg/internal/text"
	"github.com/tinywideclouds.com/webcache/pkg/content"
	"github.com/tinywideclouds.com/webcache/pkg/lookupcache"
)

var (
	_ content.Source   = (*Service)(nil)
	_ content.Outliner = (*Service)(nil)
)

type Book = catalog.BookRecord
type SearchQuery = catalog.SearchQuery
type SearchHit = catalog.SearchHit
type FeedMeta = catalog.SourceMeta
type SyncResult = catalog.SyncResult
type Mirror = mirror.Mirror

// SectionInfo summarizes a single navigable section in a Gutenberg text.
type SectionInfo struct {
	ID      string `json:"id"`
	Heading string `json:"heading"`
	Bytes   int    `json:"bytes"`
}

func NewFlatCacheMirror(name, baseURL string) Mirror {
	return mirror.NewFlatCacheMirror(name, baseURL)
}

func NewShardedMirror(name, baseURL string) Mirror {
	return mirror.NewShardedMirror(name, baseURL)
}

type Config struct {
	DBDir             string        // Persistent BadgerDB directory for catalog metadata
	InMemoryDB        bool          // Ephemeral BadgerDB for tests
	CacheDir          string        // Disk directory for lookupcache normalized book texts (defaults to <DBDir>/textcache)
	FeedURL           string        // Optional override; defaults to Project Gutenberg pg_catalog.csv.gz
	MinSyncInterval   time.Duration // Minimum interval between network catalog checks (e.g. 24h)
	FreshTTL          time.Duration // TTL for cached book texts in lookupcache (default: 30 days)
	MaxConcurrentHTTP int           // Max concurrent mirror downloads (default: 2)
	DefaultFormat     content.DeliveryFormat
	Mirrors           []Mirror // Ordered mirror list; defaults to Project Gutenberg flat cache + sharded files
	UserAgent         string   // Required compliant User-Agent
	HTTPClient        *http.Client
	Now               func() time.Time
}

type Service struct {
	cfg       Config
	store     catalog.Store
	pool      *mirror.Pool
	textCache *lookupcache.Cache[CachedBook]

	researchMu   sync.RWMutex
	researchMode bool
	memIndex     *catalog.Index
}

func NewService(cfg Config) (*Service, error) {
	if cfg.FreshTTL <= 0 {
		cfg.FreshTTL = 30 * 24 * time.Hour
	}
	if cfg.MaxConcurrentHTTP <= 0 {
		cfg.MaxConcurrentHTTP = 2
	}
	if cfg.DefaultFormat == "" {
		cfg.DefaultFormat = content.FormatMarkdown
	} else if _, err := content.ParseFormat(string(cfg.DefaultFormat)); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.UserAgent) == "" {
		cfg.UserAgent = "ThinkSpace/0.1 (https://tinywideclouds.com; dev@tinywideclouds.com)"
	}

	var store catalog.Store
	var err error
	if cfg.InMemoryDB {
		store, err = badger.OpenInMemory()
	} else {
		store, err = badger.Open(cfg.DBDir)
	}
	if err != nil {
		return nil, err
	}

	pool, err := mirror.NewPool(mirror.PoolConfig{
		Mirrors:    cfg.Mirrors,
		UserAgent:  cfg.UserAgent,
		HTTPClient: cfg.HTTPClient,
		Now:        cfg.Now,
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}

	cacheDir := strings.TrimSpace(cfg.CacheDir)
	if cacheDir == "" && strings.TrimSpace(cfg.DBDir) != "" {
		cacheDir = filepath.Join(cfg.DBDir, "textcache")
	}

	svc := &Service{
		cfg:      cfg,
		store:    store,
		pool:     pool,
		memIndex: catalog.NewIndex(),
	}

	if cacheDir != "" {
		tc, cacheErr := lookupcache.New[CachedBook](lookupcache.Options{
			Dir:               cacheDir,
			FreshTTL:          cfg.FreshTTL,
			MaxConcurrent:     cfg.MaxConcurrentHTTP,
			AllowStaleOnError: true,
			Now:               cfg.Now,
		}, svc.fetchAndNormalizeBook)
		if cacheErr != nil {
			_ = store.Close()
			return nil, cacheErr
		}
		svc.textCache = tc
	}

	return svc, nil
}

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	if s.memIndex != nil {
		s.memIndex.Unload()
	}
	if s.store == nil {
		return nil
	}
	return s.store.Close()
}

// --- Research Mode (Optional In-Memory Subject/Topic Graph Discovery) ---

// SetResearchMode toggles the in-memory catalog subject/topic index.
// Turning it off unloads the slice immediately so catalog RAM drops back to ~0 MB.
func (s *Service) SetResearchMode(ctx context.Context, enabled bool) error {
	s.researchMu.Lock()
	defer s.researchMu.Unlock()

	if !enabled {
		s.researchMode = false
		s.memIndex.Unload()
		return nil
	}
	if err := s.memIndex.Reload(ctx, s.store); err != nil {
		return err
	}
	s.researchMode = true
	return nil
}

func (s *Service) ResearchMode() bool {
	s.researchMu.RLock()
	defer s.researchMu.RUnlock()
	return s.researchMode && s.memIndex.Loaded()
}

// DiscoverByTopics finds primary-source Gutenberg texts matching subject/topic phrases when Research Mode is active.
// If Research Mode is off, returns an empty slice without allocating the in-memory catalog.
func (s *Service) DiscoverByTopics(topics []string, excludeIDs map[int]bool, lang string, limit int) []SearchHit {
	if !s.ResearchMode() {
		return []SearchHit{}
	}
	return s.memIndex.DiscoverByTopics(topics, excludeIDs, lang, limit)
}

// --- Catalog Methods ---

func (s *Service) Sync(ctx context.Context) (SyncResult, error) {
	res, err := catalog.SyncFeed(ctx, s.store, catalog.SyncConfig{
		FeedURL:         s.cfg.FeedURL,
		UserAgent:       s.cfg.UserAgent,
		MinSyncInterval: s.cfg.MinSyncInterval,
		HTTPClient:      s.cfg.HTTPClient,
		Now:             s.cfg.Now,
	})
	if err == nil && !res.NotModified && s.ResearchMode() {
		_ = s.memIndex.Reload(ctx, s.store)
	}
	return res, err
}

func (s *Service) ImportCSV(ctx context.Context, r io.Reader) (int, error) {
	n, err := catalog.IngestCSV(ctx, r, s.store)
	if err == nil && n > 0 && s.ResearchMode() {
		_ = s.memIndex.Reload(ctx, s.store)
	}
	return n, err
}

func (s *Service) Get(ctx context.Context, id int) (Book, bool, error) {
	return s.store.Get(ctx, id)
}

func (s *Service) Search(q SearchQuery) []SearchHit {
	return s.SearchContext(context.Background(), q)
}

func (s *Service) SearchContext(ctx context.Context, q SearchQuery) []SearchHit {
	if s.ResearchMode() {
		return s.memIndex.Search(q)
	}
	hits, err := s.store.Search(ctx, q)
	if err != nil {
		return []SearchHit{}
	}
	return hits
}

func (s *Service) Stats(ctx context.Context) (count int, meta FeedMeta, hasMeta bool, err error) {
	count, err = s.store.Count(ctx)
	if err != nil {
		return 0, FeedMeta{}, false, err
	}
	meta, hasMeta, err = s.store.LoadMeta(ctx)
	return count, meta, hasMeta, err
}

// --- content.Source & content.Outliner Implementation ---

func (s *Service) Scheme() string {
	return "gutenberg"
}

func (s *Service) Match(rawURI string) (string, bool) {
	coord, err := ParseCoordinate(rawURI)
	if err != nil {
		return "", false
	}
	trimmed := strings.TrimSpace(rawURI)
	if !strings.Contains(trimmed, "://") {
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
	cb, fetchedAt, err := s.getCachedBook(ctx, coord.ID)
	if err != nil {
		return content.Outline{}, err
	}
	secs := make([]content.SectionMeta, len(cb.Sections))
	for i, sec := range cb.Sections {
		secs[i] = content.SectionMeta{
			ID:      sec.ID,
			Heading: sec.Heading,
			Level:   2,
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
		SourceURL:  cb.CanonicalURL,
		FetchedAt:  fetchedAt,
		License:    LicensePublicDomain,
		Title:      cb.Title,
		Authors:    cb.Authors,
		Languages:  cb.Languages,
		Topics:     cb.Topics(),
		Sections:   secs,
		TotalBytes: cb.TotalBytes,
	}, nil
}

func (s *Service) Fetch(ctx context.Context, rawURI string, opts content.FetchOptions) (content.Document, error) {
	coord, err := ParseCoordinate(rawURI)
	if err != nil {
		return content.Document{}, err
	}

	book, fetchedAt, err := s.getCachedBook(ctx, coord.ID)
	if err != nil {
		return content.Document{}, err
	}

	if opts.Format == "" && coord.Format == "" {
		opts.Format = s.cfg.DefaultFormat
	}
	return Deliver(coord, book, fetchedAt, opts)
}

// GetTOC fetches (or reads from lookupcache) the book's metadata and navigable section list.
func (s *Service) GetTOC(ctx context.Context, id int) (CachedBook, []SectionInfo, error) {
	cb, _, err := s.getCachedBook(ctx, id)
	if err != nil {
		return CachedBook{}, nil, err
	}
	toc := make([]SectionInfo, len(cb.Sections))
	for i, sec := range cb.Sections {
		toc[i] = SectionInfo{
			ID:      sec.ID,
			Heading: sec.Heading,
			Bytes:   sec.Bytes,
		}
	}
	return cb, toc, nil
}

func (s *Service) getCachedBook(ctx context.Context, id int) (CachedBook, time.Time, error) {
	key := strconv.Itoa(id)
	if s.textCache != nil {
		entry, err := s.textCache.Get(ctx, key)
		if err != nil {
			return CachedBook{}, time.Time{}, err
		}
		return entry.Value, entry.FetchedAt, nil
	}
	res, err := s.fetchAndNormalizeBook(ctx, key, lookupcache.Validators{})
	if err != nil {
		return CachedBook{}, time.Time{}, err
	}
	nowFn := s.cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return res.Value, nowFn().UTC(), nil
}

func (s *Service) fetchAndNormalizeBook(
	ctx context.Context,
	key string,
	val lookupcache.Validators,
) (lookupcache.FetchResult[CachedBook], error) {
	id, err := strconv.Atoi(strings.TrimSpace(key))
	if err != nil || id <= 0 {
		return lookupcache.FetchResult[CachedBook]{}, fmt.Errorf("gutenberg: invalid book cache key %q", key)
	}

	resp, err := s.pool.Fetch(ctx, id, val.ETag, val.LastModified)
	if err != nil {
		return lookupcache.FetchResult[CachedBook]{}, err
	}
	if resp.NotModified {
		return lookupcache.FetchResult[CachedBook]{
			ETag:         resp.ETag,
			LastModified: resp.LastModified,
			NotModified:  true,
		}, nil
	}

	cleaned := text.StripBoilerplate(string(resp.Body))
	sections := text.SplitSections(cleaned)
	totalBytes := 0
	for _, sec := range sections {
		totalBytes += sec.Bytes
	}

	cb := CachedBook{
		ID:           id,
		Title:        fmt.Sprintf("Project Gutenberg EBook #%d", id),
		CanonicalURL: fmt.Sprintf("https://www.gutenberg.org/ebooks/%d", id),
		ResolvedURL:  resp.ResolvedURL,
		MirrorName:   resp.MirrorName,
		Sections:     sections,
		TotalBytes:   totalBytes,
	}

	if meta, ok, _ := s.store.Get(ctx, id); ok {
		if meta.Title != "" {
			cb.Title = meta.Title
		}
		cb.Authors = meta.Authors
		cb.Languages = meta.Languages
		cb.Subjects = meta.Subjects
		cb.Bookshelves = meta.Bookshelves
		cb.Issued = meta.Issued
	} else if inferred := inferTitleFromOpening(cleaned); inferred != "" {
		cb.Title = inferred
	}

	return lookupcache.FetchResult[CachedBook]{
		Value:        cb,
		ETag:         resp.ETag,
		LastModified: resp.LastModified,
	}, nil
}

func inferTitleFromOpening(cleanText string) string {
	for line := range strings.SplitSeq(cleanText, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if len(trimmed) <= 120 {
			return trimmed
		}
		break
	}
	return ""
}

func ParseID(raw string) (int, error) {
	return catalog.ParseID(raw)
}

func FormatURI(id int) string {
	return catalog.FormatURI(id)
}

func NormalizeLanguage(lang string) string {
	return strings.ToLower(strings.TrimSpace(lang))
}