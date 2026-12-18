package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

const (
	DefaultPageLimit       = 100
	MaxPageLimit           = 500
	DefaultMaxPreviewBytes = 64 * 1024
	DefaultGraphNodeLimit  = 120
	MaxGraphNodeLimit      = 400
	MaxTreeScanKeys        = 50000
)

var (
	ErrStoreNotFound = errors.New("badgerview: store not found")
	ErrKeyNotFound   = errors.New("badgerview: key not found")
)

type Options struct {
	DefaultPageLimit  int
	MaxPreviewBytes   int
	DefaultGraphLimit int
}

type StoreSummary struct {
	Name       string                 `json:"name"`
	Delimiter  string                 `json:"delimiter"`
	Namespaces []schema.NamespaceSpec `json:"namespaces"`
}

type mountedStore struct {
	name      string
	db        *badger.DB
	ownsDB    bool
	delimiter string
	specs     []schema.NamespaceSpec
	browser   *StoreBrowser
	grapher   *GraphBuilder
}

type Registry struct {
	mu         sync.RWMutex
	opts       Options
	stores     map[string]*mountedStore
	storeOrder []string
}

func NewRegistry(opts Options) *Registry {
	if opts.DefaultPageLimit <= 0 {
		opts.DefaultPageLimit = DefaultPageLimit
	}
	if opts.MaxPreviewBytes <= 0 {
		opts.MaxPreviewBytes = DefaultMaxPreviewBytes
	}
	if opts.DefaultGraphLimit <= 0 {
		opts.DefaultGraphLimit = DefaultGraphNodeLimit
	}
	return &Registry{
		opts:   opts,
		stores: make(map[string]*mountedStore),
	}
}

func (r *Registry) Mount(
	name string,
	db *badger.DB,
	ownsDB bool,
	desc schema.Descriptor,
) error {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = strings.TrimSpace(desc.Store)
	}
	if cleanName == "" {
		return errors.New("badgerview: store name is required")
	}
	if db == nil {
		return errors.New("badgerview: badger.DB handle is nil")
	}

	delim := desc.Delimiter
	if delim == "" {
		delim = schema.DefaultDelimiter
	}
	specs := slices.Clone(desc.Namespaces)
	sort.Slice(specs, func(i, j int) bool {
		return len(specs[i].Prefix) > len(specs[j].Prefix)
	})

	extractor := NewEdgeExtractor(delim)
	decoder := NewRecordDecoder(delim, r.opts.MaxPreviewBytes, extractor)
	browser := NewStoreBrowser(cleanName, db, delim, specs, r.opts.DefaultPageLimit, decoder)
	grapher := NewGraphBuilder(cleanName, db, delim, specs, r.opts.DefaultGraphLimit, decoder)

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.stores[cleanName]; !exists {
		r.storeOrder = append(r.storeOrder, cleanName)
	}
	r.stores[cleanName] = &mountedStore{
		name:      cleanName,
		db:        db,
		ownsDB:    ownsDB,
		delimiter: delim,
		specs:     specs,
		browser:   browser,
		grapher:   grapher,
	}
	return nil
}

func (r *Registry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var errs []error
	for _, st := range r.stores {
		if st.ownsDB && st.db != nil {
			if err := st.db.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (r *Registry) ListStores() []StoreSummary {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]StoreSummary, 0, len(r.storeOrder))
	for _, name := range r.storeOrder {
		st := r.stores[name]
		specsCopy := slices.Clone(st.specs)
		sort.Slice(specsCopy, func(i, j int) bool {
			return specsCopy[i].Prefix < specsCopy[j].Prefix
		})
		if specsCopy == nil {
			specsCopy = []schema.NamespaceSpec{}
		}
		out = append(out, StoreSummary{
			Name:       st.name,
			Delimiter:  st.delimiter,
			Namespaces: specsCopy,
		})
	}
	return out
}

func (r *Registry) ExploreTree(
	ctx context.Context,
	storeName string,
	prefix string,
	delimiter string,
) (TreeResult, error) {
	st, err := r.getStore(storeName)
	if err != nil {
		return TreeResult{}, err
	}
	return st.browser.ExploreTree(ctx, prefix, delimiter)
}

func (r *Registry) ListEntries(
	ctx context.Context,
	storeName string,
	prefix string,
	filter string,
	cursor string,
	limit int,
	reverse bool,
	includeValues bool,
) (EntriesPage, error) {
	st, err := r.getStore(storeName)
	if err != nil {
		return EntriesPage{}, err
	}
	return st.browser.ListEntries(ctx, prefix, filter, cursor, limit, reverse, includeValues)
}

func (r *Registry) GetEntry(
	ctx context.Context,
	storeName string,
	key string,
) (EntryRecord, error) {
	st, err := r.getStore(storeName)
	if err != nil {
		return EntryRecord{}, err
	}
	return st.browser.GetEntry(ctx, key)
}

func (r *Registry) BuildGraph(
	ctx context.Context,
	storeName string,
	q GraphQuery,
) (GraphSnapshot, error) {
	st, err := r.getStore(storeName)
	if err != nil {
		return GraphSnapshot{}, err
	}
	return st.grapher.Build(ctx, q)
}

func (r *Registry) getStore(name string) (*mountedStore, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	trimmed := strings.TrimSpace(name)
	if trimmed == "" && len(r.storeOrder) == 1 {
		return r.stores[r.storeOrder[0]], nil
	}
	st, ok := r.stores[trimmed]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrStoreNotFound, name)
	}
	return st, nil
}

func matchNamespace(specs []schema.NamespaceSpec, key string) (*schema.NamespaceSpec, string) {
	for i := range specs {
		sp := &specs[i]
		delim := sp.Delimiter
		if delim == "" {
			delim = schema.DefaultDelimiter
		}
		if key == sp.Prefix {
			return sp, ""
		}
		if strings.HasPrefix(key, sp.Prefix+delim) {
			return sp, key[len(sp.Prefix)+len(delim):]
		}
	}
	return nil, key
}

func isExplicitNamespaceMatch(prefix string, sp *schema.NamespaceSpec, defaultDelim string) bool {
	if prefix == "" || sp == nil {
		return false
	}
	delim := sp.Delimiter
	if delim == "" {
		delim = defaultDelim
	}
	trimmed := strings.TrimSuffix(prefix, delim)
	return trimmed == sp.Prefix || strings.HasPrefix(prefix, sp.Prefix+delim)
}
