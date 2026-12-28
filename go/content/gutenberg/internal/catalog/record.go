package catalog

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// BookRecord is the normalized metadata entry for a single Project Gutenberg text.
// ID is the canonical numeric Gutenberg ebook ID (portable across all mirrors).
type BookRecord struct {
	ID          int      `json:"id"`
	Type        string   `json:"type"`                  // e.g. "Text", "Sound", "Dataset"
	Issued      string   `json:"issued,omitempty"`      // YYYY-MM-DD
	Title       string   `json:"title"`
	Languages   []string `json:"languages,omitempty"`   // ISO-639 codes, e.g. ["en"]
	Authors     []string `json:"authors,omitempty"`
	Subjects    []string `json:"subjects,omitempty"`
	LoCC        []string `json:"locc,omitempty"`        // Library of Congress Classifications
	Bookshelves []string `json:"bookshelves,omitempty"`
}

// URI returns the canonical scheme URI for this book (e.g. "gutenberg://1342").
func (b BookRecord) URI() string {
	return FormatURI(b.ID)
}

// SourceURL returns the canonical Project Gutenberg landing page URL.
func (b BookRecord) SourceURL() string {
	return fmt.Sprintf("https://www.gutenberg.org/ebooks/%d", b.ID)
}

// FormatURI formats a canonical gutenberg://<id> URI.
func FormatURI(id int) string {
	return fmt.Sprintf("gutenberg://%d", id)
}

// ParseID parses a numeric Gutenberg ID from a raw number ("1342"), "pg1342", or "gutenberg://1342".
func ParseID(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.ToLower(s), "gutenberg://")
	s = strings.TrimPrefix(s, "pg")
	if idx := strings.IndexAny(s, "/#?."); idx != -1 {
		s = s[:idx]
	}
	id, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("catalog: invalid gutenberg id %q", raw)
	}
	return id, nil
}

// SourceMeta tracks the last imported catalog feed watermark so re-imports are idempotent.
type SourceMeta struct {
	SourceURL    string    `json:"sourceUrl,omitempty"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
	ContentHash  string    `json:"contentHash,omitempty"`
	RecordCount  int       `json:"recordCount"`
	ImportedAt   time.Time `json:"importedAt"`
}

// SearchQuery filters and ranks catalog records.
type SearchQuery struct {
	Text     string
	Language string // Optional ISO-639 filter, e.g. "en"
	Type     string // Optional type filter, e.g. "Text" (empty = all)
	Limit    int    // Default 20, max 100
}

// SearchHit pairs a matched BookRecord with its relevance score.
type SearchHit struct {
	Book  BookRecord `json:"book"`
	Score float64    `json:"score"`
}