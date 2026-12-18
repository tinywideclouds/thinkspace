package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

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

type EntriesPage struct {
	Store      string        `json:"store"`
	Prefix     string        `json:"prefix"`
	Entries    []EntryRecord `json:"entries"`
	NextCursor string        `json:"nextCursor,omitempty"`
	HasMore    bool          `json:"hasMore"`
}

type StoreBrowser struct {
	storeName        string
	db               *badger.DB
	delimiter        string
	specs            []schema.NamespaceSpec
	defaultPageLimit int
	decoder          *RecordDecoder
}

func NewStoreBrowser(
	storeName string,
	db *badger.DB,
	delimiter string,
	specs []schema.NamespaceSpec,
	defaultPageLimit int,
	decoder *RecordDecoder,
) *StoreBrowser {
	return &StoreBrowser{
		storeName:        storeName,
		db:               db,
		delimiter:        delimiter,
		specs:            specs,
		defaultPageLimit: defaultPageLimit,
		decoder:          decoder,
	}
}

func (b *StoreBrowser) ExploreTree(
	ctx context.Context,
	prefix string,
	delimiter string,
) (TreeResult, error) {
	if delimiter == "" {
		delimiter = b.delimiter
	}

	res := TreeResult{
		Store:     b.storeName,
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

	useSchemaRootGrouping := prefix == "" && len(b.specs) > 0
	prefixBytes := []byte(prefix)

	err := b.db.View(func(txn *badger.Txn) error {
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
				if sp, remainder := matchNamespace(b.specs, fullKey); sp != nil {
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
		bucket := PrefixBucket{
			Prefix:      acc.fullPrefix,
			Segment:     acc.segment,
			Label:       acc.label,
			KeyCount:    acc.count,
			HasChildren: acc.hasChildren,
		}
		if sp, _ := matchNamespace(b.specs, strings.TrimSuffix(acc.fullPrefix, delimiter)); sp != nil {
			bucket.Namespace = sp.Prefix
			bucket.IsIndex = sp.IsIndex
		}
		res.Buckets = append(res.Buckets, bucket)
	}
	return res, nil
}

func (b *StoreBrowser) ListEntries(
	ctx context.Context,
	prefix string,
	filter string,
	cursor string,
	limit int,
	reverse bool,
	includeValues bool,
) (EntriesPage, error) {
	if limit <= 0 {
		limit = b.defaultPageLimit
	} else if limit > MaxPageLimit {
		limit = MaxPageLimit
	}

	page := EntriesPage{
		Store:   b.storeName,
		Prefix:  prefix,
		Entries: []EntryRecord{},
	}
	prefixBytes := []byte(prefix)
	lowerFilter := strings.ToLower(strings.TrimSpace(filter))

	err := b.db.View(func(txn *badger.Txn) error {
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
			if lowerFilter != "" && !strings.Contains(strings.ToLower(kStr), lowerFilter) {
				continue
			}

			if count >= limit {
				page.HasMore = true
				page.NextCursor = kStr
				break
			}

			rec, decErr := b.decoder.Decode(txn, b.specs, item, includeValues)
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

func (b *StoreBrowser) GetEntry(ctx context.Context, key string) (EntryRecord, error) {
	if ctx != nil && ctx.Err() != nil {
		return EntryRecord{}, ctx.Err()
	}

	var out EntryRecord
	err := b.db.View(func(txn *badger.Txn) error {
		item, getErr := txn.Get([]byte(key))
		if errors.Is(getErr, badger.ErrKeyNotFound) {
			return fmt.Errorf("%w: %q", ErrKeyNotFound, key)
		}
		if getErr != nil {
			return getErr
		}
		var decErr error
		out, decErr = b.decoder.Decode(txn, b.specs, item, true)
		return decErr
	})
	return out, err
}
