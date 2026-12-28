package index

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tinywideclouds.com/fileindex/internal/db"
	"github.com/tinywideclouds.com/fileindex/internal/fuzzy"
)

const (
	SchemeFS        = "fs"
	DefaultMaxBytes = 2 * 1024 * 1024 // Skip indexing files larger than 2 MiB
	DefaultLimit    = 8
	MaxLimit        = 25
)

// Suggestion represents a single ranked workbench file match returned to autocomplete clients.
type Suggestion struct {
	ID           string   `json:"id"`
	Scope        string   `json:"scope"`
	Path         string   `json:"path"`
	URI          string   `json:"uri"`
	CanonicalURI string   `json:"canonicalUri,omitempty"`
	Title        string   `json:"title"`
	Description  string   `json:"description,omitempty"`
	Tokens       int      `json:"tokens,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Headings     []string `json:"headings,omitempty"`
	Score        float64  `json:"score"`
}

// Observer is the minimal write-through mutation hook that a workspace/workbench service
// can import to keep the index synchronized in O(1) on internal file writes and removals.
type Observer interface {
	UpsertFile(scope string, relPath string, content []byte)
	RemoveFile(scope string, relPath string)
	RemovePrefix(scope string, relPrefix string)
}

// Catalog extends Observer with scope registration, fast external-change reconciliation, fuzzy lookup, and AST graph neighbors.
type Catalog interface {
	Observer
	RegisterScope(scope string, root fs.FS) error
	SyncScope(ctx context.Context, scope string) (db.SyncStats, error)
	EnsureSynced(ctx context.Context, scope string) (db.SyncStats, error)
	RefreshScope(ctx context.Context, scope string) error
	Search(ctx context.Context, scope string, query string, limit int) ([]Suggestion, error)
	Related(ctx context.Context, scope string, target string, limit int) ([]RelatedFile, error)
	Close() error
}

// Options configures a Service catalog and optional persistent Store (e.g. badgerstore.Store).
type Options struct {
	Store           db.Store
	MaxFileBytes    int64
	MinSyncInterval time.Duration // Debounces repeated EnsureSynced walks on rapid queries/switches (default: 2s)
	Now             func() time.Time
	IgnoreDir       func(relDir string, baseName string) bool
}

type indexedDoc struct {
	record      db.StoredRecord
	uri         string
	normCanon   string
	normParent  string
	normLinks   map[string]struct{}
	description string
	fields      []fuzzy.WeightedField
}

type scopeIndex struct {
	syncMu       sync.Mutex
	root         fs.FS
	lastSyncedAt time.Time
	docs         map[string]indexedDoc
}

// Service is a concurrency-safe, multi-scope fuzzy file catalog backed by an optional persistent Store.
type Service struct {
	mu              sync.RWMutex
	store           db.Store
	maxFileBytes    int64
	minSyncInterval time.Duration
	now             func() time.Time
	ignoreDir       func(relDir string, baseName string) bool
	scopes          map[string]*scopeIndex
}

var _ Catalog = (*Service)(nil)

func NewService(opts Options) *Service {
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	minInterval := opts.MinSyncInterval
	if minInterval <= 0 {
		minInterval = 2 * time.Second
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	ignoreFn := opts.IgnoreDir
	if ignoreFn == nil {
		ignoreFn = DefaultIgnoreDir
	}
	return &Service{
		store:           opts.Store,
		maxFileBytes:    maxBytes,
		minSyncInterval: minInterval,
		now:             nowFn,
		ignoreDir:       ignoreFn,
		scopes:          make(map[string]*scopeIndex),
	}
}

func (s *Service) Close() error {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.Close()
}

// DefaultIgnoreDir skips VCS, dependency, build, temp, and ThinkSpace chat-ledger directories.
func DefaultIgnoreDir(relDir string, baseName string) bool {
	if strings.HasPrefix(baseName, ".") {
		return true
	}
	switch baseName {
	case "node_modules", "vendor", "dist", "coverage", "chats":
		return true
	}
	if relDir == "chats" || strings.HasSuffix(relDir, "/chats") {
		return true
	}
	return false
}

// FormatURI formats a canonical fs://<relPath> workbench URI (e.g. "fs://main/docs/intro.md").
func FormatURI(relPath string) string {
	cleanPath := normalizeRelPath(relPath)
	return fmt.Sprintf("%s://%s", SchemeFS, cleanPath)
}

// ParseURI parses a canonical fs://<relPath> URI back into its normalized relative path.
func ParseURI(rawURI string) (relPath string, ok bool) {
	trimmed := strings.TrimSpace(rawURI)
	prefix := SchemeFS + "://"
	if !strings.HasPrefix(strings.ToLower(trimmed), prefix) {
		return "", false
	}
	cleanPath := normalizeRelPath(trimmed[len(prefix):])
	if cleanPath == "" {
		return "", false
	}
	return cleanPath, true
}

func normalizeRelPath(p string) string {
	slashed := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	slashed = strings.TrimPrefix(slashed, "./")
	slashed = strings.TrimPrefix(slashed, "/")
	if slashed == "" {
		return ""
	}
	cleaned := path.Clean(slashed)
	if cleaned == "." || cleaned == "/" || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return ""
	}
	return cleaned
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func compileIndexedDoc(rec db.StoredRecord) indexedDoc {
	cleanScope := strings.TrimSpace(rec.Scope)
	cleanPath := normalizeRelPath(rec.Path)
	rec.Scope = cleanScope
	rec.Path = cleanPath
	if strings.TrimSpace(rec.Title) == "" {
		rec.Title = humanizeBaseFilename(cleanPath)
	}
	if rec.Tokens <= 0 && rec.Size > 0 {
		rec.Tokens = max(1, int((rec.Size+3)/4))
	}

	baseNoExt := strings.TrimSuffix(path.Base(cleanPath), path.Ext(cleanPath))
	dirTokens := path.Dir(cleanPath)
	if dirTokens == "." {
		dirTokens = ""
	}

	fields := []fuzzy.WeightedField{
		{Field: fuzzy.PrepareField(rec.Title), Weight: 3.0},
		{Field: fuzzy.PrepareField(baseNoExt), Weight: 2.6},
	}
	if len(rec.Tags) > 0 {
		fields = append(fields, fuzzy.WeightedField{
			Field:  fuzzy.PrepareField(strings.Join(rec.Tags, " ")),
			Weight: 2.2,
		})
	}
	if len(rec.Headings) > 0 {
		fields = append(fields, fuzzy.WeightedField{
			Field:  fuzzy.PrepareField(strings.Join(rec.Headings, " ")),
			Weight: 1.8,
		})
	}
	if dirTokens != "" {
		fields = append(fields, fuzzy.WeightedField{
			Field:  fuzzy.PrepareField(dirTokens),
			Weight: 1.5,
		})
	}
	if rec.Overview != "" {
		fields = append(fields, fuzzy.WeightedField{
			Field:  fuzzy.PrepareField(rec.Overview),
			Weight: 1.1,
		})
	}

	desc := rec.Overview
	if desc == "" {
		desc = cleanPath
	} else if !strings.Contains(desc, cleanPath) {
		desc = cleanPath + " — " + desc
	}

	normLinks := make(map[string]struct{}, len(rec.Links))
	for _, l := range rec.Links {
		if nl := normalizeGraphRef(l); nl != "" {
			normLinks[nl] = struct{}{}
			if baseOnly, _, hasFrag := strings.Cut(nl, "#"); hasFrag && baseOnly != "" {
				normLinks[baseOnly] = struct{}{}
			}
		}
	}

	return indexedDoc{
		record:      rec,
		uri:         FormatURI(cleanPath),
		normCanon:   normalizeGraphRef(rec.CanonicalURI),
		normParent:  normalizeGraphRef(rec.ParentURI),
		normLinks:   normLinks,
		description: desc,
		fields:      fields,
	}
}

func extractRecordFromBytes(
	scope string,
	relPath string,
	size int64,
	modTimeNano int64,
	contentHash string,
	raw []byte,
) (db.StoredRecord, bool) {
	meta := ExtractMetadata(relPath, raw)
	if meta.IsBinary {
		return db.StoredRecord{}, false
	}
	if contentHash == "" {
		contentHash = sha256Hex(raw)
	}
	return db.StoredRecord{
		Scope:        scope,
		Path:         relPath,
		Size:         size,
		ModTimeNano:  modTimeNano,
		ContentHash:  contentHash,
		Title:        meta.Title,
		Overview:     meta.Overview,
		Tags:         meta.Tags,
		Headings:     meta.Headings,
		CanonicalURI: meta.CanonicalURI,
		ParentURI:    meta.ParentURI,
		SourceURL:    meta.SourceURL,
		Tokens:       meta.Tokens,
		Links:        meta.Links,
	}, true
}

func (s *Service) getOrCreateScope(cleanScope string) *scopeIndex {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc, ok := s.scopes[cleanScope]
	if !ok {
		sc = &scopeIndex{docs: make(map[string]indexedDoc)}
		s.scopes[cleanScope] = sc
	}
	return sc
}

// RegisterScope binds an fs.FS root to scope, hydrates any persisted Store records immediately,
// and performs a fast incremental SyncScope delta check against the filesystem.
func (s *Service) RegisterScope(scope string, root fs.FS) error {
	cleanScope := strings.TrimSpace(scope)
	if cleanScope == "" {
		return errors.New("fileindex: scope is required")
	}
	if root == nil {
		return errors.New("fileindex: root fs.FS is nil")
	}

	sc := s.getOrCreateScope(cleanScope)
	sc.syncMu.Lock()

	initialDocs := make(map[string]indexedDoc)
	if s.store != nil {
		persisted, err := s.store.LoadScope(context.Background(), cleanScope)
		if err != nil {
			sc.syncMu.Unlock()
			return err
		}
		for relPath, rec := range persisted {
			normPath := normalizeRelPath(relPath)
			if normPath == "" {
				continue
			}
			rec.Scope = cleanScope
			rec.Path = normPath
			initialDocs[normPath] = compileIndexedDoc(rec)
		}
	}

	s.mu.Lock()
	sc.root = root
	if len(sc.docs) == 0 && len(initialDocs) > 0 {
		sc.docs = initialDocs
	}
	s.mu.Unlock()
	sc.syncMu.Unlock()

	_, err := s.SyncScope(context.Background(), cleanScope)
	return err
}

// EnsureSynced runs SyncScope only if scope has not been synced within Options.MinSyncInterval.
func (s *Service) EnsureSynced(ctx context.Context, scope string) (db.SyncStats, error) {
	cleanScope := strings.TrimSpace(scope)
	if cleanScope == "" {
		return db.SyncStats{}, nil
	}

	s.mu.RLock()
	sc, exists := s.scopes[cleanScope]
	var root fs.FS
	var lastSync time.Time
	if exists {
		root = sc.root
		lastSync = sc.lastSyncedAt
	}
	s.mu.RUnlock()

	if !exists || root == nil {
		return db.SyncStats{Scope: cleanScope}, nil
	}
	if !lastSync.IsZero() && s.now().Sub(lastSync) < s.minSyncInterval {
		return db.SyncStats{Scope: cleanScope}, nil
	}
	return s.SyncScope(ctx, cleanScope)
}

// RefreshScope is an alias for SyncScope that satisfies callers expecting a simple error return.
func (s *Service) RefreshScope(ctx context.Context, scope string) error {
	_, err := s.SyncScope(ctx, scope)
	return err
}

// SyncScope performs a fast metadata-first delta scan against scope's registered fs.FS.
func (s *Service) SyncScope(ctx context.Context, scope string) (db.SyncStats, error) {
	cleanScope := strings.TrimSpace(scope)
	stats := db.SyncStats{Scope: cleanScope}
	if cleanScope == "" {
		return stats, errors.New("fileindex: scope is required")
	}

	s.mu.RLock()
	sc, ok := s.scopes[cleanScope]
	var root fs.FS
	if ok {
		root = sc.root
	}
	s.mu.RUnlock()

	if !ok || root == nil {
		return stats, fmt.Errorf("fileindex: scope %q has no registered fs.FS", cleanScope)
	}

	sc.syncMu.Lock()
	defer sc.syncMu.Unlock()

	s.mu.RLock()
	root = sc.root
	prevDocs := make(map[string]indexedDoc, len(sc.docs))
	for k, v := range sc.docs {
		prevDocs[k] = v
	}
	s.mu.RUnlock()

	nextDocs := make(map[string]indexedDoc, len(prevDocs))
	seenOnDisk := make(map[string]bool, len(prevDocs))
	var batchUpserts []db.StoredRecord

	walkErr := fs.WalkDir(root, ".", func(curPath string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if curPath == "." {
			return nil
		}

		normPath := normalizeRelPath(curPath)
		if normPath == "" {
			return nil
		}

		if d.IsDir() {
			if s.ignoreDir != nil && s.ignoreDir(normPath, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}

		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || !info.Mode().IsRegular() || info.Size() > s.maxFileBytes {
			return nil
		}

		size := info.Size()
		var modNano int64
		if !info.ModTime().IsZero() {
			modNano = info.ModTime().UTC().UnixNano()
		}

		seenOnDisk[normPath] = true

		if prev, existed := prevDocs[normPath]; existed {
			if prev.record.Size == size && modNano != 0 && prev.record.ModTimeNano == modNano {
				nextDocs[normPath] = prev
				stats.Unchanged++
				return nil
			}
		}

		f, openErr := root.Open(curPath)
		if openErr != nil {
			return nil
		}
		raw, readErr := io.ReadAll(io.LimitReader(f, s.maxFileBytes))
		_ = f.Close()
		if readErr != nil {
			return nil
		}

		hash := sha256Hex(raw)

		if prev, existed := prevDocs[normPath]; existed && prev.record.ContentHash != "" && prev.record.ContentHash == hash {
			updatedDoc := prev
			if updatedDoc.record.ModTimeNano != modNano || updatedDoc.record.Size != size {
				updatedDoc.record.ModTimeNano = modNano
				updatedDoc.record.Size = size
				batchUpserts = append(batchUpserts, updatedDoc.record)
			}
			nextDocs[normPath] = updatedDoc
			stats.Unchanged++
			return nil
		}

		rec, validText := extractRecordFromBytes(cleanScope, normPath, size, modNano, hash, raw)
		if !validText {
			delete(seenOnDisk, normPath)
			return nil
		}

		nextDocs[normPath] = compileIndexedDoc(rec)
		batchUpserts = append(batchUpserts, rec)
		if _, existed := prevDocs[normPath]; existed {
			stats.Updated++
		} else {
			stats.Added++
		}
		return nil
	})
	if walkErr != nil {
		return stats, walkErr
	}

	var batchDeletes []string
	for prevPath := range prevDocs {
		if !seenOnDisk[prevPath] {
			batchDeletes = append(batchDeletes, prevPath)
			stats.Removed++
		}
	}
	slices.Sort(batchDeletes)

	if s.store != nil && (len(batchUpserts) > 0 || len(batchDeletes) > 0) {
		if err := s.store.ApplyBatch(ctx, cleanScope, batchUpserts, batchDeletes); err != nil {
			return stats, err
		}
	}

	syncTime := s.now()
	s.mu.Lock()
	sc.docs = nextDocs
	sc.lastSyncedAt = syncTime
	s.mu.Unlock()

	return stats, nil
}

// UpsertFile updates or inserts a single file in O(1) in both memory and the backing Store.
func (s *Service) UpsertFile(scope string, relPath string, content []byte) {
	cleanScope := strings.TrimSpace(scope)
	cleanPath := normalizeRelPath(relPath)
	if cleanScope == "" || cleanPath == "" || int64(len(content)) > s.maxFileBytes {
		return
	}

	hash := sha256Hex(content)
	nowNano := s.now().UTC().UnixNano()
	rec, ok := extractRecordFromBytes(cleanScope, cleanPath, int64(len(content)), nowNano, hash, content)

	sc := s.getOrCreateScope(cleanScope)

	s.mu.Lock()
	if !ok {
		delete(sc.docs, cleanPath)
		s.mu.Unlock()
		if s.store != nil {
			_ = s.store.ApplyBatch(context.Background(), cleanScope, nil, []string{cleanPath})
		}
		return
	}
	sc.docs[cleanPath] = compileIndexedDoc(rec)
	s.mu.Unlock()

	if s.store != nil {
		_ = s.store.ApplyBatch(context.Background(), cleanScope, []db.StoredRecord{rec}, nil)
	}
}

// RemoveFile deletes a single file entry from scope in O(1) in both memory and the backing Store.
func (s *Service) RemoveFile(scope string, relPath string) {
	cleanScope := strings.TrimSpace(scope)
	cleanPath := normalizeRelPath(relPath)
	if cleanScope == "" || cleanPath == "" {
		return
	}

	s.mu.Lock()
	if sc, ok := s.scopes[cleanScope]; ok {
		delete(sc.docs, cleanPath)
	}
	s.mu.Unlock()

	if s.store != nil {
		_ = s.store.ApplyBatch(context.Background(), cleanScope, nil, []string{cleanPath})
	}
}

// RemovePrefix deletes a file or an entire directory subtree from scope in both memory and the backing Store.
func (s *Service) RemovePrefix(scope string, relPrefix string) {
	cleanScope := strings.TrimSpace(scope)
	cleanPrefix := normalizeRelPath(relPrefix)
	if cleanScope == "" || cleanPrefix == "" {
		return
	}
	dirPrefix := cleanPrefix + "/"

	var removed []string
	s.mu.Lock()
	if sc, ok := s.scopes[cleanScope]; ok {
		for k := range sc.docs {
			if k == cleanPrefix || strings.HasPrefix(k, dirPrefix) {
				delete(sc.docs, k)
				removed = append(removed, k)
			}
		}
	}
	s.mu.Unlock()

	if s.store != nil && len(removed) > 0 {
		_ = s.store.ApplyBatch(context.Background(), cleanScope, nil, removed)
	}
}

// Search ranks indexed files in scope (or across all scopes when scope is empty) against query.
func (s *Service) Search(ctx context.Context, scope string, query string, limit int) ([]Suggestion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = DefaultLimit
	} else if limit > MaxLimit {
		limit = MaxLimit
	}

	cleanScope := strings.TrimSpace(scope)
	trimmedQuery := strings.TrimSpace(query)

	s.mu.RLock()
	var snapshot []indexedDoc
	if cleanScope != "" {
		if sc, ok := s.scopes[cleanScope]; ok {
			snapshot = make([]indexedDoc, 0, len(sc.docs))
			for _, doc := range sc.docs {
				snapshot = append(snapshot, doc)
			}
		}
	} else {
		for _, sc := range s.scopes {
			for _, doc := range sc.docs {
				snapshot = append(snapshot, doc)
			}
		}
	}
	s.mu.RUnlock()

	if len(snapshot) == 0 {
		return []Suggestion{}, nil
	}

	if trimmedQuery == "" {
		sort.Slice(snapshot, func(i, j int) bool {
			if snapshot[i].record.Scope != snapshot[j].record.Scope {
				return snapshot[i].record.Scope < snapshot[j].record.Scope
			}
			return snapshot[i].record.Path < snapshot[j].record.Path
		})
		if len(snapshot) > limit {
			snapshot = snapshot[:limit]
		}
		out := make([]Suggestion, 0, len(snapshot))
		for _, doc := range snapshot {
			out = append(out, toSuggestion(doc, 1.0))
		}
		return out, nil
	}

	matches := make([]Suggestion, 0)
	for _, doc := range snapshot {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		score := fuzzy.ScoreQuery(trimmedQuery, doc.fields)
		if score <= 0 {
			continue
		}
		matches = append(matches, toSuggestion(doc, score))
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		return matches[i].Path < matches[j].Path
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, nil
}

func toSuggestion(doc indexedDoc, score float64) Suggestion {
	return Suggestion{
		ID:           doc.record.Scope + ":" + doc.record.Path,
		Scope:        doc.record.Scope,
		Path:         doc.record.Path,
		URI:          doc.uri,
		CanonicalURI: doc.record.CanonicalURI,
		Title:        doc.record.Title,
		Description:  doc.description,
		Tokens:       doc.record.Tokens,
		Tags:         append([]string(nil), doc.record.Tags...),
		Headings:     append([]string(nil), doc.record.Headings...),
		Score:        score,
	}
}