package badger

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	badgerdb "github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/content/gutenberg/internal/catalog"
)

const (
	bookPrefix          = "pg:book:"
	tokLangPrefix       = "pg:tok:"     // pg:tok:<lang>:<token>:<09d>
	tokAnyPrefix        = "pg:tok:*:"   // pg:tok:*:<token>:<09d> (used when SearchQuery.Language is empty)
	metaKey             = "pg:meta:feed"
	maxPrefixCandidates = 4000
	maxHydratedRecords  = 150
)

var _ catalog.Store = (*Store)(nil)

type Store struct {
	db *badgerdb.DB
}

func Open(dir string) (*Store, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return nil, errors.New("badger: directory path is required")
	}
	opts := badgerdb.DefaultOptions(trimmed).WithLogger(nil)
	db, err := badgerdb.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("badger: open %s: %w", trimmed, err)
	}
	return &Store{db: db}, nil
}

func OpenInMemory() (*Store, error) {
	opts := badgerdb.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	db, err := badgerdb.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("badger: open in-memory: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func bookKey(id int) []byte {
	return fmt.Appendf(nil, "%s%09d", bookPrefix, id)
}

func tokenKey(lang, tok string, id int) []byte {
	return fmt.Appendf(nil, "%s%s:%s:%09d", tokLangPrefix, lang, tok, id)
}

func tokenScanPrefix(lang, queryTok string) []byte {
	if lang == "" {
		return fmt.Appendf(nil, "%s%s", tokAnyPrefix, queryTok)
	}
	return fmt.Appendf(nil, "%s%s:%s", tokLangPrefix, lang, queryTok)
}

func parseIDFromTokenKey(key []byte) (int, bool) {
	idx := bytes.LastIndexByte(key, ':')
	if idx == -1 || idx+1 >= len(key) {
		return 0, false
	}
	id, err := strconv.Atoi(string(key[idx+1:]))
	return id, err == nil && id > 0
}

func (s *Store) Get(_ context.Context, id int) (catalog.BookRecord, bool, error) {
	if id <= 0 {
		return catalog.BookRecord{}, false, nil
	}
	var rec catalog.BookRecord
	err := s.db.View(func(txn *badgerdb.Txn) error {
		item, err := txn.Get(bookKey(id))
		if err != nil {
			return err
		}
		return item.Value(func(val []byte) error {
			return json.Unmarshal(val, &rec)
		})
	})
	if errors.Is(err, badgerdb.ErrKeyNotFound) {
		return catalog.BookRecord{}, false, nil
	}
	if err != nil {
		return catalog.BookRecord{}, false, err
	}
	return rec, true, nil
}

func (s *Store) PutBatch(ctx context.Context, records []catalog.BookRecord) error {
	if len(records) == 0 {
		return nil
	}
	wb := s.db.NewWriteBatch()
	defer wb.Cancel()

	for _, rec := range records {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if rec.ID <= 0 {
			continue
		}
		payload, err := json.Marshal(rec)
		if err != nil {
			return fmt.Errorf("badger: marshal book %d: %w", rec.ID, err)
		}
		if err := wb.Set(bookKey(rec.ID), payload); err != nil {
			return fmt.Errorf("badger: write book %d: %w", rec.ID, err)
		}

		tokens := catalog.IndexTokens(rec.Title, rec.Authors)
		langs := rec.Languages
		for _, tok := range tokens {
			if err := wb.Set(tokenKey("*", tok, rec.ID), nil); err != nil {
				return err
			}
			for _, lang := range langs {
				cleanLang := strings.ToLower(strings.TrimSpace(lang))
				if cleanLang != "" && !strings.Contains(cleanLang, ":") {
					if err := wb.Set(tokenKey(cleanLang, tok, rec.ID), nil); err != nil {
						return err
					}
				}
			}
		}
	}
	return wb.Flush()
}

func (s *Store) Search(ctx context.Context, q catalog.SearchQuery) ([]catalog.SearchHit, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}

	rawText := strings.TrimSpace(q.Text)
	langFilter := strings.ToLower(strings.TrimSpace(q.Language))
	typeFilter := strings.ToLower(strings.TrimSpace(q.Type))

	var hits []catalog.SearchHit

	// 1. Direct ID fast path ("84", "pg84", "gutenberg://84")
	if exactID, err := catalog.ParseID(rawText); err == nil {
		if rec, ok, getErr := s.Get(ctx, exactID); getErr == nil && ok {
			if matchesFilters(rec, langFilter, typeFilter) {
				hits = append(hits, catalog.SearchHit{Book: rec, Score: 100.0})
			}
		}
		if len(catalog.QueryTokens(rawText)) <= 1 && len(hits) > 0 {
			return hits, nil
		}
	}

	qTokens := catalog.QueryTokens(rawText)

	// 2. Empty query: return first `limit` records matching filters without loading the whole DB
	if len(qTokens) == 0 {
		err := s.db.View(func(txn *badgerdb.Txn) error {
			it := txn.NewIterator(badgerdb.DefaultIteratorOptions)
			defer it.Close()
			prefix := []byte(bookPrefix)
			for it.Seek(prefix); it.ValidForPrefix(prefix) && len(hits) < limit; it.Next() {
				if ctx != nil && ctx.Err() != nil {
					return ctx.Err()
				}
				var rec catalog.BookRecord
				if valErr := it.Item().Value(func(v []byte) error { return json.Unmarshal(v, &rec) }); valErr != nil {
					continue
				}
				if matchesFilters(rec, langFilter, typeFilter) {
					hits = append(hits, catalog.SearchHit{Book: rec, Score: 1.0})
				}
			}
			return nil
		})
		if hits == nil {
			hits = []catalog.SearchHit{}
		}
		return hits, err
	}

	// Sort query tokens longest-first so the most selective prefix drives the initial candidate set.
	sortedTokens := slices.Clone(qTokens)
	sort.Slice(sortedTokens, func(i, j int) bool {
		return len(sortedTokens[i]) > len(sortedTokens[j])
	})

	var candidateIDs []int
	err := s.db.View(func(txn *badgerdb.Txn) error {
		keyOnlyOpts := badgerdb.DefaultIteratorOptions
		keyOnlyOpts.PrefetchValues = false
		it := txn.NewIterator(keyOnlyOpts)
		defer it.Close()

		var currentSet map[int]int // bookID -> exact-token-match bonus count
		for idx, qt := range sortedTokens {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			prefix := tokenScanPrefix(langFilter, qt)
			exactSepPrefix := append(slices.Clone(prefix), ':')
			nextSet := make(map[int]int)
			scanned := 0

			for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
				k := it.Item().Key()
				id, ok := parseIDFromTokenKey(k)
				if !ok {
					continue
				}
				exactBonus := 0
				if bytes.HasPrefix(k, exactSepPrefix) {
					exactBonus = 1
				}
				if idx == 0 {
					nextSet[id] = max(nextSet[id], exactBonus)
					scanned++
					if scanned >= maxPrefixCandidates {
						break
					}
				} else if prevBonus, keep := currentSet[id]; keep {
					nextSet[id] = prevBonus + exactBonus
				}
			}
			currentSet = nextSet
			if len(currentSet) == 0 {
				return nil
			}
		}

		type scoredID struct {
			id    int
			bonus int
		}
		ranked := make([]scoredID, 0, len(currentSet))
		for id, bonus := range currentSet {
			ranked = append(ranked, scoredID{id: id, bonus: bonus})
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].bonus != ranked[j].bonus {
				return ranked[i].bonus > ranked[j].bonus
			}
			return ranked[i].id < ranked[j].id // Lower Gutenberg IDs are classic canonical editions!
		})
		if len(ranked) > maxHydratedRecords {
			ranked = ranked[:maxHydratedRecords]
		}
		candidateIDs = make([]int, len(ranked))
		for i, r := range ranked {
			candidateIDs[i] = r.id
		}
		return nil
	})
	if err != nil || len(candidateIDs) == 0 {
		if hits == nil {
			return []catalog.SearchHit{}, err
		}
		return hits, err
	}

	foldedPhrase := strings.Join(catalog.FoldTokens(rawText), " ")
	err = s.db.View(func(txn *badgerdb.Txn) error {
		for _, id := range candidateIDs {
			item, getErr := txn.Get(bookKey(id))
			if getErr != nil {
				continue
			}
			var rec catalog.BookRecord
			if valErr := item.Value(func(v []byte) error { return json.Unmarshal(v, &rec) }); valErr != nil {
				continue
			}
			if !matchesFilters(rec, langFilter, typeFilter) {
				continue
			}
			score := scoreHydratedBook(rec, foldedPhrase, qTokens)
			hits = append(hits, catalog.SearchHit{Book: rec, Score: score})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Book.ID < hits[j].Book.ID
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func matchesFilters(rec catalog.BookRecord, langFilter, typeFilter string) bool {
	if typeFilter != "" && !strings.EqualFold(strings.TrimSpace(rec.Type), typeFilter) {
		return false
	}
	if langFilter != "" {
		found := false
		for _, l := range rec.Languages {
			if strings.EqualFold(strings.TrimSpace(l), langFilter) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func scoreHydratedBook(rec catalog.BookRecord, foldedPhrase string, qTokens []string) float64 {
	titleFolded := strings.Join(catalog.FoldTokens(rec.Title), " ")
	authFolded := strings.Join(catalog.FoldTokens(strings.Join(rec.Authors, " ")), " ")

	score := 0.0
	if foldedPhrase != "" {
		switch {
		case titleFolded == foldedPhrase:
			score += 25.0
		case strings.HasPrefix(titleFolded, foldedPhrase):
			score += 14.0
		case strings.Contains(titleFolded, foldedPhrase):
			score += 8.0
		}
	}

	titleWords := strings.Fields(titleFolded)
	authWords := strings.Fields(authFolded)
	for _, qt := range qTokens {
		best := 0.0
		for _, tw := range titleWords {
			if tw == qt {
				best = max(best, 4.0)
			} else if strings.HasPrefix(tw, qt) {
				best = max(best, 2.8)
			}
		}
		for _, aw := range authWords {
			if aw == qt {
				best = max(best, 3.2)
			} else if strings.HasPrefix(aw, qt) {
				best = max(best, 2.2)
			}
		}
		score += best
	}
	return score
}

func (s *Store) Iterate(ctx context.Context, fn func(catalog.BookRecord) error) error {
	prefix := []byte(bookPrefix)
	return s.db.View(func(txn *badgerdb.Txn) error {
		it := txn.NewIterator(badgerdb.DefaultIteratorOptions)
		defer it.Close()

		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			var rec catalog.BookRecord
			if err := it.Item().Value(func(val []byte) error {
				return json.Unmarshal(val, &rec)
			}); err != nil {
				return err
			}
			if err := fn(rec); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Count(ctx context.Context) (int, error) {
	prefix := []byte(bookPrefix)
	opts := badgerdb.DefaultIteratorOptions
	opts.PrefetchValues = false

	count := 0
	err := s.db.View(func(txn *badgerdb.Txn) error {
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			count++
		}
		return nil
	})
	return count, err
}

func (s *Store) SaveMeta(_ context.Context, meta catalog.SourceMeta) error {
	payload, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return s.db.Update(func(txn *badgerdb.Txn) error {
		return txn.Set([]byte(metaKey), payload)
	})
}

func (s *Store) LoadMeta(_ context.Context) (catalog.SourceMeta, bool, error) {
	var meta catalog.SourceMeta
	err := s.db.View(func(txn *badgerdb.Txn) error {
		item, err := txn.Get([]byte(metaKey))
		if err != nil {
			return err
		}
		return item.Value(func(val []byte) error {
			return json.Unmarshal(val, &meta)
		})
	})
	if errors.Is(err, badgerdb.ErrKeyNotFound) {
		return catalog.SourceMeta{}, false, nil
	}
	if err != nil {
		return catalog.SourceMeta{}, false, err
	}
	return meta, true, nil
}