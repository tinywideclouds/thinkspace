package badgerstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/fileindex/internal/db"
)

const nsDoc = "fi:doc"

// Compile-time check that *Store implements index.Store.
var _ db.Store = (*Store)(nil)

// Store persists index.StoredRecord entries inside BadgerDB.
type Store struct {
	db     *badger.DB
	ownsDB bool
}

// Open opens (or creates) a disk-backed BadgerDB directory for fileindex persistence.
func Open(dir string) (*Store, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil, errors.New("badgerstore: directory path is required")
	}
	opts := badger.DefaultOptions(trimmed).WithLogger(nil)
	return OpenWithOptions(opts)
}

// OpenInMemory opens an ephemeral in-memory BadgerDB store (ideal for deterministic unit tests).
func OpenInMemory() (*Store, error) {
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	return OpenWithOptions(opts)
}

// OpenWithOptions opens a BadgerDB instance using caller-supplied badger.Options.
func OpenWithOptions(opts badger.Options) (*Store, error) {
	db, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("badgerstore: opening badger db: %w", err)
	}
	return &Store{
		db:     db,
		ownsDB: true,
	}, nil
}

// Wrap shares an already-opened *badger.DB without taking Close() ownership of the underlying handle
// (useful if an embedding host chooses to co-locate fileindex keys inside an existing Badger instance).
func Wrap(db *badger.DB) (*Store, error) {
	if db == nil {
		return nil, errors.New("badgerstore: badger.DB handle is nil")
	}
	return &Store{
		db:     db,
		ownsDB: false,
	}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil || !s.ownsDB {
		return nil
	}
	return s.db.Close()
}

// RunValueLogGC triggers Badger value-log garbage collection when discardRatio (e.g. 0.5) is met.
func (s *Store) RunValueLogGC(discardRatio float64) error {
	if s == nil || s.db == nil {
		return nil
	}
	if discardRatio <= 0 || discardRatio >= 1 {
		discardRatio = 0.5
	}
	err := s.db.RunValueLogGC(discardRatio)
	if errors.Is(err, badger.ErrNoRewrite) {
		return nil
	}
	return err
}

func encodeScopeSegment(scope string) string {
	norm := strings.TrimSpace(scope)
	norm = strings.ReplaceAll(norm, "%", "%25")
	norm = strings.ReplaceAll(norm, ":", "%3A")
	return norm
}

func scopePrefix(scope string) []byte {
	return fmt.Appendf(nil, "%s:%s:", nsDoc, encodeScopeSegment(scope))
}

func docKey(scope, relPath string) []byte {
	return fmt.Appendf(nil, "%s:%s:%s", nsDoc, encodeScopeSegment(scope), relPath)
}

func (s *Store) LoadScope(ctx context.Context, scope string) (map[string]db.StoredRecord, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("badgerstore: store is not initialized")
	}
	cleanScope := strings.TrimSpace(scope)
	if cleanScope == "" {
		return nil, errors.New("badgerstore: scope is required")
	}

	prefix := scopePrefix(cleanScope)
	records := make(map[string]db.StoredRecord)

	err := s.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()

		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if valErr := it.Item().Value(func(val []byte) error {
				var rec db.StoredRecord
				if err := json.Unmarshal(val, &rec); err != nil {
					return fmt.Errorf("badgerstore: decoding key %s: %w", string(it.Item().Key()), err)
				}
				if rec.Path != "" {
					records[rec.Path] = rec
				}
				return nil
			}); valErr != nil {
				return valErr
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return records, nil
}

func (s *Store) ApplyBatch(
	ctx context.Context,
	scope string,
	upserts []db.StoredRecord,
	deletePaths []string,
) error {
	if s == nil || s.db == nil {
		return errors.New("badgerstore: store is not initialized")
	}
	cleanScope := strings.TrimSpace(scope)
	if cleanScope == "" {
		return errors.New("badgerstore: scope is required")
	}
	if len(upserts) == 0 && len(deletePaths) == 0 {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	wb := s.db.NewWriteBatch()
	defer wb.Cancel()

	for _, rec := range upserts {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if rec.Path == "" {
			continue
		}
		rec.Scope = cleanScope
		payload, err := json.Marshal(rec)
		if err != nil {
			return fmt.Errorf("badgerstore: marshaling record %s: %w", rec.Path, err)
		}
		if err := wb.Set(docKey(cleanScope, rec.Path), payload); err != nil {
			return fmt.Errorf("badgerstore: writing record %s: %w", rec.Path, err)
		}
	}

	for _, delPath := range deletePaths {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		trimmedPath := strings.TrimSpace(delPath)
		if trimmedPath == "" {
			continue
		}
		if err := wb.Delete(docKey(cleanScope, trimmedPath)); err != nil {
			return fmt.Errorf("badgerstore: deleting record %s: %w", trimmedPath, err)
		}
	}

	return wb.Flush()
}

func (s *Store) DropScope(_ context.Context, scope string) error {
	if s == nil || s.db == nil {
		return errors.New("badgerstore: store is not initialized")
	}
	cleanScope := strings.TrimSpace(scope)
	if cleanScope == "" {
		return errors.New("badgerstore: scope is required")
	}
	return s.db.DropPrefix(scopePrefix(cleanScope))
}
