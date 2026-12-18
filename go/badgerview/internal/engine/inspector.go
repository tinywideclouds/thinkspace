package engine

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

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
	binaryCheckWindow      = 4096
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

type PrefixBucket struct {
	Prefix      string `json:"prefix"`
	Segment     string `json:"segment"`
	Label       string `json:"label,omitempty"`
	KeyCount    int    `json:"keyCount"`
	HasChildren bool   `json:"hasChildren"`
	Namespace   string `json:"namespace,omitempty"`
	IsIndex     bool   `json:"isIndex,omitempty"`
}

type TreeResult struct {
	Store     string         `json:"store"`
	Prefix    string         `json:"prefix"`
	Delimiter string         `json:"delimiter"`
	TotalKeys int            `json:"totalKeys"`
	Truncated bool           `json:"truncated,omitempty"`
	Buckets   []PrefixBucket `json:"buckets"`
}

type EdgeRef struct {
	ID        string `json:"id"`
	SourceKey string `json:"sourceKey"`
	TargetKey string `json:"targetKey"`
	Label     string `json:"label"`
	Dashed    bool   `json:"dashed,omitempty"`
}

type EntryRecord struct {
	Key            string            `json:"key"`
	Namespace      string            `json:"namespace,omitempty"`
	Segments       map[string]string `json:"segments,omitempty"`
	SizeBytes      int               `json:"sizeBytes"`
	Version        uint64            `json:"version"`
	ExpiresAt      uint64            `json:"expiresAt,omitempty"`
	UserMeta       byte              `json:"userMeta,omitempty"`
	Encoding       string            `json:"encoding"` // "empty", "deferred", "json", "text", "hex"
	Truncated      bool              `json:"truncated,omitempty"`
	ValuePreview   string            `json:"valuePreview,omitempty"`
	JSONValue      any               `json:"jsonValue,omitempty"`
	ExtractedEdges []EdgeRef         `json:"extractedEdges,omitempty"`
}

type EntriesPage struct {
	Store      string        `json:"store"`
	Prefix     string        `json:"prefix"`
	Entries    []EntryRecord `json:"entries"`
	NextCursor string        `json:"nextCursor,omitempty"`
	HasMore    bool          `json:"hasMore"`
}

type GraphNode struct {
	ID        string            `json:"id"`
	Key       string            `json:"key"`
	Namespace string            `json:"namespace,omitempty"`
	Kind      string            `json:"kind"`
	Title     string            `json:"title"`
	Subtitle  string            `json:"subtitle,omitempty"`
	Accent    string            `json:"accent,omitempty"`
	IsIndex   bool              `json:"isIndex,omitempty"`
	SizeBytes int               `json:"sizeBytes"`
	Tags      []string          `json:"tags,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

type GraphQuery struct {
	Prefix         string
	SeedKey        string
	Hops           int
	Limit          int
	IncludeIndexes bool
}

type GraphSnapshot struct {
	Store     string      `json:"store"`
	Prefix    string      `json:"prefix,omitempty"`
	SeedKey   string      `json:"seedKey,omitempty"`
	Truncated bool        `json:"truncated,omitempty"`
	Nodes     []GraphNode `json:"nodes"`
	Edges     []EdgeRef   `json:"edges"`
}

type mountedStore struct {
	name      string
	db        *badger.DB
	ownsDB    bool
	delimiter string
	specs     []schema.NamespaceSpec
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

// ExploreTree performs a key-only prefix scan and aggregates immediate child buckets.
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
	if delimiter == "" {
		delimiter = st.delimiter
	}

	res := TreeResult{
		Store:     st.name,
		Prefix:    prefix,
		Delimiter: delimiter,
		Buckets:   []PrefixBucket{},
	}

	type bucketAccum struct {
		fullPrefix  string
		segment     string
		label       string
		count       int
		hasChildren bool
	}
	bucketsBySeg := make(map[string]*bucketAccum)
	var order []string

	useSchemaRootGrouping := prefix == "" && len(st.specs) > 0
	prefixBytes := []byte(prefix)

	err = st.db.View(func(txn *badger.Txn) error {
		itOpts := badger.DefaultIteratorOptions
		itOpts.PrefetchValues = false
		it := txn.NewIterator(itOpts)
		defer it.Close()

		for it.Seek(prefixBytes); it.ValidForPrefix(prefixBytes); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if res.TotalKeys >= MaxTreeScanKeys {
				res.Truncated = true
				break
			}
			res.TotalKeys++

			fullKey := string(it.Item().Key())
			var seg, childPrefix, label string
			var hasMore bool

			if useSchemaRootGrouping {
				if sp, remainder := matchNamespace(st.specs, fullKey); sp != nil {
					seg = sp.Prefix
					label = sp.Label
					hasMore = remainder != ""
					if hasMore {
						childPrefix = sp.Prefix + sp.Delimiter
					} else {
						childPrefix = sp.Prefix
					}
				}
			}

			if seg == "" {
				rem := fullKey[len(prefix):]
				if idx := strings.Index(rem, delimiter); idx >= 0 {
					seg = rem[:idx]
					childPrefix = prefix + seg + delimiter
					hasMore = idx+len(delimiter) < len(rem)
				} else {
					seg = rem
					childPrefix = fullKey
					hasMore = false
				}
			}

			acc, exists := bucketsBySeg[seg]
			if !exists {
				acc = &bucketAccum{
					fullPrefix: childPrefix,
					segment:    seg,
					label:      label,
				}
				bucketsBySeg[seg] = acc
				order = append(order, seg)
			}
			acc.count++
			if hasMore {
				acc.hasChildren = true
			}
		}
		return nil
	})
	if err != nil {
		return TreeResult{}, err
	}

	sort.Strings(order)
	for _, seg := range order {
		acc := bucketsBySeg[seg]
		b := PrefixBucket{
			Prefix:      acc.fullPrefix,
			Segment:     acc.segment,
			Label:       acc.label,
			KeyCount:    acc.count,
			HasChildren: acc.hasChildren,
		}
		if sp, _ := matchNamespace(st.specs, strings.TrimSuffix(acc.fullPrefix, delimiter)); sp != nil {
			b.Namespace = sp.Prefix
			b.IsIndex = sp.IsIndex
		}
		res.Buckets = append(res.Buckets, b)
	}
	return res, nil
}

// ListEntries returns a cursor-paginated slice of keys under prefix.
func (r *Registry) ListEntries(
	ctx context.Context,
	storeName string,
	prefix string,
	cursor string,
	limit int,
	reverse bool,
	includeValues bool,
) (EntriesPage, error) {
	st, err := r.getStore(storeName)
	if err != nil {
		return EntriesPage{}, err
	}
	if limit <= 0 {
		limit = r.opts.DefaultPageLimit
	} else if limit > MaxPageLimit {
		limit = MaxPageLimit
	}

	page := EntriesPage{
		Store:   st.name,
		Prefix:  prefix,
		Entries: []EntryRecord{},
	}
	prefixBytes := []byte(prefix)

	err = st.db.View(func(txn *badger.Txn) error {
		itOpts := badger.DefaultIteratorOptions
		itOpts.Reverse = reverse
		itOpts.PrefetchValues = includeValues
		it := txn.NewIterator(itOpts)
		defer it.Close()

		var seekKey []byte
		if cursor != "" {
			seekKey = []byte(cursor)
		} else if reverse {
			seekKey = slices.Concat(prefixBytes, []byte{0xFF})
		} else {
			seekKey = prefixBytes
		}

		count := 0
		for it.Seek(seekKey); it.ValidForPrefix(prefixBytes); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			item := it.Item()
			kStr := string(item.Key())

			if count >= limit {
				page.HasMore = true
				page.NextCursor = kStr
				break
			}

			rec, decErr := r.decodeItem(txn, st, item, includeValues)
			if decErr != nil {
				return decErr
			}
			page.Entries = append(page.Entries, rec)
			count++
		}
		return nil
	})
	if err != nil {
		return EntriesPage{}, err
	}
	return page, nil
}

// GetEntry inspects a single Badger key with value decoding and outbound edge extraction.
func (r *Registry) GetEntry(
	ctx context.Context,
	storeName string,
	key string,
) (EntryRecord, error) {
	if ctx != nil && ctx.Err() != nil {
		return EntryRecord{}, ctx.Err()
	}
	st, err := r.getStore(storeName)
	if err != nil {
		return EntryRecord{}, err
	}

	var out EntryRecord
	err = st.db.View(func(txn *badger.Txn) error {
		item, getErr := txn.Get([]byte(key))
		if errors.Is(getErr, badger.ErrKeyNotFound) {
			return fmt.Errorf("%w: %q", ErrKeyNotFound, key)
		}
		if getErr != nil {
			return getErr
		}
		var decErr error
		out, decErr = r.decodeItem(txn, st, item, true)
		return decErr
	})
	return out, err
}

func (r *Registry) decodeItem(
	txn *badger.Txn,
	st *mountedStore,
	item *badger.Item,
	decodeValue bool,
) (EntryRecord, error) {
	keyStr := string(item.Key())
	sp, remainder := matchNamespace(st.specs, keyStr)

	rec := EntryRecord{
		Key:       keyStr,
		SizeBytes: int(item.ValueSize()),
		Version:   item.Version(),
		ExpiresAt: item.ExpiresAt(),
		UserMeta:  item.UserMeta(),
		Encoding:  "empty",
	}

	var scopeParts []string
	if sp != nil {
		rec.Namespace = sp.Prefix
		delim := sp.Delimiter
		if delim == "" {
			delim = st.delimiter
		}
		if remainder != "" {
			parts := strings.Split(remainder, delim)
			scopeParts = parts
			if len(sp.Segments) > 0 {
				segMap := make(map[string]string, len(sp.Segments))
				for idx, segName := range sp.Segments {
					if idx < len(parts) {
						if idx == len(sp.Segments)-1 && len(parts) > len(sp.Segments) {
							segMap[segName] = strings.Join(parts[idx:], delim)
						} else {
							segMap[segName] = parts[idx]
						}
					}
				}
				rec.Segments = segMap
			}
		}
	} else {
		scopeParts = strings.Split(keyStr, st.delimiter)
	}

	if !decodeValue {
		if rec.SizeBytes > 0 {
			rec.Encoding = "deferred"
		}
		rec.ExtractedEdges = extractKeyOnlyEdges(txn, keyStr, sp, scopeParts)
		return rec, nil
	}

	var parsedMap map[string]any
	err := item.Value(func(val []byte) error {
		rec.SizeBytes = len(val)
		if len(val) == 0 {
			rec.Encoding = "empty"
			return nil
		}

		sample := val
		if len(sample) > r.opts.MaxPreviewBytes {
			sample = sample[:r.opts.MaxPreviewBytes]
			rec.Truncated = true
		}

		if isBinaryBytes(sample) {
			rec.Encoding = "hex"
			hexCap := min(len(sample), 512)
			rec.ValuePreview = hex.EncodeToString(sample[:hexCap])
			if len(val) > hexCap {
				rec.Truncated = true
			}
			return nil
		}

		trimmed := bytes.TrimSpace(val)
		if !rec.Truncated && len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
			var genericJSON any
			if jsonErr := json.Unmarshal(trimmed, &genericJSON); jsonErr == nil {
				rec.Encoding = "json"
				rec.JSONValue = genericJSON
				if m, ok := genericJSON.(map[string]any); ok {
					parsedMap = m
				}
				if pretty, pErr := json.MarshalIndent(genericJSON, "", "  "); pErr == nil {
					if len(pretty) > r.opts.MaxPreviewBytes {
						rec.ValuePreview = string(trimValidUTF8(pretty[:r.opts.MaxPreviewBytes]))
						rec.Truncated = true
					} else {
						rec.ValuePreview = string(pretty)
					}
				}
				return nil
			}
		}

		rec.Encoding = "text"
		rec.ValuePreview = string(trimValidUTF8(sample))
		return nil
	})
	if err != nil {
		return EntryRecord{}, err
	}

	rec.ExtractedEdges = extractAllEdges(txn, st.delimiter, keyStr, sp, scopeParts, parsedMap)
	return rec, nil
}

// BuildGraph projects a prefix scan or multi-hop neighborhood around SeedKey into GraphNodes and EdgeRefs.
func (r *Registry) BuildGraph(
	ctx context.Context,
	storeName string,
	q GraphQuery,
) (GraphSnapshot, error) {
	st, err := r.getStore(storeName)
	if err != nil {
		return GraphSnapshot{}, err
	}

	limit := q.Limit
	if limit <= 0 {
		limit = r.opts.DefaultGraphLimit
	} else if limit > MaxGraphNodeLimit {
		limit = MaxGraphNodeLimit
	}
	hops := q.Hops
	if hops <= 0 {
		hops = 1
	} else if hops > 4 {
		hops = 4
	}

	snap := GraphSnapshot{
		Store:   st.name,
		Prefix:  q.Prefix,
		SeedKey: q.SeedKey,
		Nodes:   []GraphNode{},
		Edges:   []EdgeRef{},
	}

	nodesByKey := make(map[string]GraphNode)
	var nodeOrder []string
	edgesByID := make(map[string]EdgeRef)
	var edgeOrder []string

	err = st.db.View(func(txn *badger.Txn) error {
		queue := make([]string, 0, 32)
		depthByKey := make(map[string]int)

		enqueue := func(k string, depth int) {
			if k == "" {
				return
			}
			if _, seen := depthByKey[k]; seen {
				return
			}
			depthByKey[k] = depth
			queue = append(queue, k)
		}

		if strings.TrimSpace(q.SeedKey) != "" {
			enqueue(strings.TrimSpace(q.SeedKey), 0)
		} else {
			prefixBytes := []byte(q.Prefix)
			itOpts := badger.DefaultIteratorOptions
			itOpts.PrefetchValues = false
			it := txn.NewIterator(itOpts)
			for it.Seek(prefixBytes); it.ValidForPrefix(prefixBytes); it.Next() {
				if ctx != nil && ctx.Err() != nil {
					it.Close()
					return ctx.Err()
				}
				kStr := string(it.Item().Key())
				if !q.IncludeIndexes {
					if sp, _ := matchNamespace(st.specs, kStr); sp != nil && sp.IsIndex {
						continue
					}
				}
				enqueue(kStr, 0)
				if len(queue) >= limit {
					snap.Truncated = true
					break
				}
			}
			it.Close()
		}

		for len(queue) > 0 {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			currKey := queue[0]
			queue = queue[1:]
			currDepth := depthByKey[currKey]

			if _, alreadyBuilt := nodesByKey[currKey]; alreadyBuilt {
				continue
			}
			if len(nodesByKey) >= limit {
				snap.Truncated = true
				break
			}

			item, getErr := txn.Get([]byte(currKey))
			if errors.Is(getErr, badger.ErrKeyNotFound) {
				continue
			}
			if getErr != nil {
				return getErr
			}

			rec, decErr := r.decodeItem(txn, st, item, true)
			if decErr != nil {
				return decErr
			}

			sp, _ := matchNamespace(st.specs, currKey)
			if !q.IncludeIndexes && sp != nil && sp.IsIndex && currKey != q.SeedKey {
				continue
			}

			gNode := projectRecordToGraphNode(rec, sp, st.delimiter)
			nodesByKey[currKey] = gNode
			nodeOrder = append(nodeOrder, currKey)

			for _, edge := range rec.ExtractedEdges {
				if !q.IncludeIndexes {
					if targetSp, _ := matchNamespace(st.specs, edge.TargetKey); targetSp != nil && targetSp.IsIndex {
						continue
					}
				}
				if _, exists := edgesByID[edge.ID]; !exists {
					edgesByID[edge.ID] = edge
					edgeOrder = append(edgeOrder, edge.ID)
				}
				if currDepth < hops && len(nodesByKey)+len(queue) < limit*2 {
					enqueue(edge.TargetKey, currDepth+1)
				}
			}
		}
		return nil
	})
	if err != nil {
		return GraphSnapshot{}, err
	}

	for _, k := range nodeOrder {
		snap.Nodes = append(snap.Nodes, nodesByKey[k])
	}
	for _, eid := range edgeOrder {
		e := edgesByID[eid]
		if _, hasSrc := nodesByKey[e.SourceKey]; !hasSrc {
			continue
		}
		if _, hasDst := nodesByKey[e.TargetKey]; !hasDst {
			continue
		}
		snap.Edges = append(snap.Edges, e)
	}
	return snap, nil
}

func extractKeyOnlyEdges(
	txn *badger.Txn,
	sourceKey string,
	sp *schema.NamespaceSpec,
	scopeParts []string,
) []EdgeRef {
	if sp == nil || len(scopeParts) == 0 {
		return nil
	}
	var out []EdgeRef
	for _, rule := range sp.Edges {
		if rule.SourceKind != schema.EdgeFromTrailingKeySegment {
			continue
		}
		trailingID := scopeParts[len(scopeParts)-1]
		targetKey := resolveTargetKey(txn, sp, scopeParts, rule, trailingID)
		if targetKey != "" && targetKey != sourceKey {
			out = append(out, makeEdgeRef(sourceKey, targetKey, rule.Name, rule.Dashed))
		}
	}
	return out
}

func extractAllEdges(
	txn *badger.Txn,
	defaultDelim string,
	sourceKey string,
	sp *schema.NamespaceSpec,
	scopeParts []string,
	jsonMap map[string]any,
) []EdgeRef {
	edges := extractKeyOnlyEdges(txn, sourceKey, sp, scopeParts)
	seen := make(map[string]bool, len(edges))
	for _, e := range edges {
		seen[e.ID] = true
	}

	addEdge := func(targetKey, label string, dashed bool) {
		if targetKey == "" || targetKey == sourceKey {
			return
		}
		ref := makeEdgeRef(sourceKey, targetKey, label, dashed)
		if !seen[ref.ID] {
			seen[ref.ID] = true
			edges = append(edges, ref)
		}
	}

	if sp != nil && jsonMap != nil {
		for _, rule := range sp.Edges {
			switch rule.SourceKind {
			case schema.EdgeFromJSONMap:
				if rawSub, ok := jsonMap[rule.JSONField].(map[string]any); ok {
					keys := make([]string, 0, len(rawSub))
					for k := range rawSub {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, mapKey := range keys {
						if targetID, isStr := rawSub[mapKey].(string); isStr && strings.TrimSpace(targetID) != "" {
							tk := resolveTargetKey(txn, sp, scopeParts, rule, strings.TrimSpace(targetID))
							lbl := mapKey
							if rule.Name != "" && rule.Name != "edges" {
								lbl = rule.Name + ":" + mapKey
							}
							addEdge(tk, lbl, rule.Dashed)
						}
					}
				}
			case schema.EdgeFromJSONStringSlice:
				if rawList, ok := jsonMap[rule.JSONField].([]any); ok {
					for _, elem := range rawList {
						if targetID, isStr := elem.(string); isStr && strings.TrimSpace(targetID) != "" {
							tk := resolveTargetKey(txn, sp, scopeParts, rule, strings.TrimSpace(targetID))
							addEdge(tk, rule.Name, rule.Dashed)
						}
					}
				}
			case schema.EdgeFromJSONField:
				if targetID, ok := jsonMap[rule.JSONField].(string); ok && strings.TrimSpace(targetID) != "" {
					tk := resolveTargetKey(txn, sp, scopeParts, rule, strings.TrimSpace(targetID))
					addEdge(tk, rule.Name, rule.Dashed)
				}
			}
		}
		return edges
	}

	// Generic heuristic fallback when no YAML descriptor is configured for this prefix.
	if sp == nil && jsonMap != nil && len(scopeParts) >= 2 {
		if defaultDelim == "" {
			defaultDelim = schema.DefaultDelimiter
		}
		parentPrefix := strings.Join(scopeParts[:len(scopeParts)-1], defaultDelim)
		if rawEdges, ok := jsonMap["edges"].(map[string]any); ok {
			keys := make([]string, 0, len(rawEdges))
			for k := range rawEdges {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if tid, isStr := rawEdges[k].(string); isStr && tid != "" {
					candKey := parentPrefix + defaultDelim + tid
					if keyExists(txn, candKey) {
						addEdge(candKey, k, false)
					} else if keyExists(txn, tid) {
						addEdge(tid, k, false)
					}
				}
			}
		}
	}

	return edges
}

func resolveTargetKey(
	txn *badger.Txn,
	sp *schema.NamespaceSpec,
	scopeParts []string,
	rule schema.EdgeRule,
	targetID string,
) string {
	delim := schema.DefaultDelimiter
	if sp != nil && sp.Delimiter != "" {
		delim = sp.Delimiter
	}

	if strings.Contains(targetID, delim) && keyExists(txn, targetID) {
		return targetID
	}

	var scopePrefix string
	if rule.ScopeSegments > 0 && len(scopeParts) >= rule.ScopeSegments {
		scopePrefix = strings.Join(scopeParts[:rule.ScopeSegments], delim)
	}

	for _, targetNS := range rule.TargetPrefixes {
		var cand string
		if scopePrefix != "" {
			cand = targetNS + delim + scopePrefix + delim + targetID
		} else {
			cand = targetNS + delim + targetID
		}
		if keyExists(txn, cand) {
			return cand
		}
	}
	return ""
}

func keyExists(txn *badger.Txn, key string) bool {
	_, err := txn.Get([]byte(key))
	return err == nil
}

func makeEdgeRef(sourceKey, targetKey, label string, dashed bool) EdgeRef {
	if label == "" {
		label = "ref"
	}
	return EdgeRef{
		ID:        fmt.Sprintf("%s->%s#%s", sourceKey, targetKey, label),
		SourceKey: sourceKey,
		TargetKey: targetKey,
		Label:     label,
		Dashed:    dashed,
	}
}

func projectRecordToGraphNode(rec EntryRecord, sp *schema.NamespaceSpec, delim string) GraphNode {
	if delim == "" {
		delim = schema.DefaultDelimiter
	}
	node := GraphNode{
		ID:        rec.Key,
		Key:       rec.Key,
		Namespace: rec.Namespace,
		Kind:      rec.Namespace,
		Title:     trailingSegment(rec.Key, delim),
		Accent:    "slate",
		SizeBytes: rec.SizeBytes,
	}
	if node.Kind == "" {
		node.Kind = rec.Encoding
	}
	if sp != nil {
		node.IsIndex = sp.IsIndex
		if sp.Accent != "" {
			node.Accent = sp.Accent
		} else if sp.IsIndex {
			node.Accent = "cyan"
		}
	}

	if len(rec.Segments) > 0 {
		node.Metadata = make(map[string]string, len(rec.Segments))
		for k, v := range rec.Segments {
			node.Metadata[k] = v
		}
	}

	m, isObj := rec.JSONValue.(map[string]any)
	if !isObj {
		if rec.Encoding == "text" && rec.ValuePreview != "" {
			node.Subtitle = truncateOneLine(rec.ValuePreview, 120)
		}
		return node
	}

	kindField := "type"
	if sp != nil && sp.KindField != "" {
		kindField = sp.KindField
	}
	if rawKind, ok := m[kindField].(string); ok && strings.TrimSpace(rawKind) != "" {
		node.Kind = strings.TrimSpace(rawKind)
	}

	var titleCandidates []string
	if sp != nil && sp.TitleField != "" {
		titleCandidates = append(titleCandidates, sp.TitleField)
	}
	titleCandidates = append(titleCandidates, "title", "name", "path", "active_shard")
	for _, field := range titleCandidates {
		if s, ok := m[field].(string); ok && strings.TrimSpace(s) != "" {
			node.Title = truncateOneLine(s, 80)
			break
		}
	}

	var subCandidates []string
	if sp != nil && sp.SubtitleField != "" {
		subCandidates = append(subCandidates, sp.SubtitleField)
	}
	subCandidates = append(subCandidates, "content", "summary", "overview", "description")
	for _, field := range subCandidates {
		if s, ok := m[field].(string); ok && strings.TrimSpace(s) != "" {
			line := truncateOneLine(s, 140)
			if line != node.Title {
				node.Subtitle = line
				break
			}
		}
	}

	tagsField := "tags"
	if sp != nil && sp.TagsField != "" {
		tagsField = sp.TagsField
	}
	if rawTags, ok := m[tagsField].([]any); ok {
		for _, t := range rawTags {
			if ts, isStr := t.(string); isStr && strings.TrimSpace(ts) != "" {
				node.Tags = append(node.Tags, strings.TrimSpace(ts))
			}
		}
	}

	if rawMeta, ok := m["metadata"].(map[string]any); ok && len(rawMeta) > 0 {
		if node.Metadata == nil {
			node.Metadata = make(map[string]string)
		}
		for k, v := range rawMeta {
			if sv, isStr := v.(string); isStr && sv != "" && len(sv) <= 96 {
				node.Metadata["meta."+k] = sv
			}
		}
	}

	return node
}

func trailingSegment(key string, delim string) string {
	idx := strings.LastIndex(key, delim)
	if idx >= 0 && idx+1 < len(key) {
		return key[idx+1:]
	}
	return key
}

func truncateOneLine(s string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func isBinaryBytes(sample []byte) bool {
	if len(sample) == 0 {
		return false
	}
	check := sample
	if len(check) > binaryCheckWindow {
		check = check[:binaryCheckWindow]
	}
	if bytes.IndexByte(check, 0) != -1 {
		return true
	}
	check = trimValidUTF8(check)
	return !utf8.Valid(check)
}

func trimValidUTF8(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		r, width := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || width != 1 {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}
