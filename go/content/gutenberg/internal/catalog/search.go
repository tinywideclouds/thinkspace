package catalog

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type indexedBook struct {
	book     BookRecord
	titleLow string
	authLow  string
	subjLow  string
	langs    []string
	typeLow  string
}

type Index struct {
	mu     sync.RWMutex
	loaded bool
	books  []indexedBook
}

func NewIndex() *Index {
	return &Index{}
}

func (idx *Index) Loaded() bool {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.loaded
}

// Unload releases the in-memory slice so the GC can reclaim catalog RAM when leaving Research Mode.
func (idx *Index) Unload() {
	idx.mu.Lock()
	idx.books = nil
	idx.loaded = false
	idx.mu.Unlock()
}

// Reload streams all records from store into the in-memory Research Mode index.
func (idx *Index) Reload(ctx context.Context, store Store) error {
	var next []indexedBook
	err := store.Iterate(ctx, func(rec BookRecord) error {
		langs := make([]string, len(rec.Languages))
		for i, l := range rec.Languages {
			langs[i] = strings.ToLower(strings.TrimSpace(l))
		}
		topicParts := append(slices.Clone(rec.Subjects), rec.Bookshelves...)
		next = append(next, indexedBook{
			book:     rec,
			titleLow: strings.ToLower(rec.Title),
			authLow:  strings.ToLower(strings.Join(rec.Authors, " ")),
			subjLow:  strings.ToLower(strings.Join(topicParts, " ")),
			langs:    langs,
			typeLow:  strings.ToLower(strings.TrimSpace(rec.Type)),
		})
		return nil
	})
	if err != nil {
		return err
	}

	idx.mu.Lock()
	idx.books = next
	idx.loaded = true
	idx.mu.Unlock()
	return nil
}

func (idx *Index) Search(q SearchQuery) []SearchHit {
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}

	rawText := strings.TrimSpace(q.Text)
	langFilter := strings.ToLower(strings.TrimSpace(q.Language))
	typeFilter := strings.ToLower(strings.TrimSpace(q.Type))
	tokens := strings.Fields(strings.ToLower(rawText))

	exactID, hasExactID := 0, false
	if parsed, err := ParseID(rawText); err == nil {
		exactID, hasExactID = parsed, true
	}

	idx.mu.RLock()
	snapshot := idx.books
	idx.mu.RUnlock()

	var hits []SearchHit
	for _, entry := range snapshot {
		if langFilter != "" && !slices.Contains(entry.langs, langFilter) {
			continue
		}
		if typeFilter != "" && entry.typeLow != typeFilter {
			continue
		}

		score := scoreBook(entry, rawText, tokens, exactID, hasExactID)
		if score <= 0 {
			continue
		}
		hits = append(hits, SearchHit{Book: entry.book, Score: score})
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
	if hits == nil {
		return []SearchHit{}
	}
	return hits
}

// DiscoverByTopics ranks catalog books by overlap with a set of subject/topic keywords and author tokens
// (used when Research Mode is active to suggest primary-source texts related to workbench files).
func (idx *Index) DiscoverByTopics(topics []string, excludeIDs map[int]bool, lang string, limit int) []SearchHit {
	if limit <= 0 {
		limit = 10
	}
	langFilter := strings.ToLower(strings.TrimSpace(lang))

	var normPhrases []string
	var normTokens []string
	seenTok := make(map[string]bool)
	for _, raw := range topics {
		clean := strings.ToLower(strings.TrimSpace(raw))
		if len(clean) >= 3 {
			normPhrases = append(normPhrases, clean)
		}
		for _, tok := range QueryTokens(raw) {
			if len(tok) >= 3 && !seenTok[tok] {
				seenTok[tok] = true
				normTokens = append(normTokens, tok)
			}
		}
	}
	if len(normPhrases) == 0 && len(normTokens) == 0 {
		return []SearchHit{}
	}

	idx.mu.RLock()
	snapshot := idx.books
	idx.mu.RUnlock()

	var hits []SearchHit
	for _, e := range snapshot {
		if excludeIDs[e.book.ID] {
			continue
		}
		if e.typeLow != "" && e.typeLow != "text" {
			continue
		}
		if langFilter != "" && !slices.Contains(e.langs, langFilter) {
			continue
		}

		score := 0.0
		for _, ph := range normPhrases {
			if strings.Contains(e.subjLow, ph) {
				score += 5.0
			}
			if strings.Contains(e.titleLow, ph) {
				score += 4.0
			}
		}
		for _, tok := range normTokens {
			if strings.Contains(e.subjLow, tok) {
				score += 1.8
			}
			if strings.Contains(e.titleLow, tok) {
				score += 1.5
			}
			if strings.Contains(e.authLow, tok) {
				score += 2.0
			}
		}
		if score >= 3.0 {
			hits = append(hits, SearchHit{Book: e.book, Score: score})
		}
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
	if hits == nil {
		return []SearchHit{}
	}
	return hits
}

func scoreBook(e indexedBook, rawText string, tokens []string, exactID int, hasExactID bool) float64 {
	if hasExactID && e.book.ID == exactID {
		return 100.0
	}
	if len(tokens) == 0 {
		return 1.0
	}

	phrase := strings.ToLower(rawText)
	score := 0.0
	if e.titleLow == phrase {
		score += 20.0
	} else if strings.HasPrefix(e.titleLow, phrase) {
		score += 10.0
	} else if strings.Contains(e.titleLow, phrase) {
		score += 6.0
	}

	matched := 0
	for _, tok := range tokens {
		tokScore := 0.0
		if strings.Contains(e.titleLow, tok) {
			tokScore = max(tokScore, 3.0)
		}
		if strings.Contains(e.authLow, tok) {
			tokScore = max(tokScore, 2.5)
		}
		if strings.Contains(e.subjLow, tok) {
			tokScore = max(tokScore, 1.0)
		}
		if tok == strconv.Itoa(e.book.ID) {
			tokScore = max(tokScore, 8.0)
		}
		if tokScore > 0 {
			matched++
			score += tokScore
		}
	}

	if matched == 0 {
		return 0
	}
	if len(tokens) > 1 && matched < len(tokens) {
		return 0
	}
	return score
}