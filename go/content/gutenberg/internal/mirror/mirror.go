package mirror

import (
	"fmt"
	"strconv"
	"strings"
)

// Mirror resolves candidate plain-text URLs for a Gutenberg ebook ID according to a mirror's directory layout.
type Mirror interface {
	Name() string
	CandidateURLs(id int) []string
}

// FlatCacheMirror models mirrors serving generated plain-text files under <BaseURL>/<id>/pg<id>.txt.
// Example: https://www.gutenberg.org/cache/epub
type FlatCacheMirror struct {
	name    string
	baseURL string
}

func NewFlatCacheMirror(name, baseURL string) *FlatCacheMirror {
	return &FlatCacheMirror{
		name:    strings.TrimSpace(name),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
	}
}

func (m *FlatCacheMirror) Name() string { return m.name }

func (m *FlatCacheMirror) CandidateURLs(id int) []string {
	return []string{
		fmt.Sprintf("%s/%d/pg%d.txt", m.baseURL, id, id),
		fmt.Sprintf("%s/%d/pg%d-0.txt", m.baseURL, id, id),
	}
}

// ShardedMirror models classic Project Gutenberg mirrors that shard IDs by leading digits:
// ID 1342 -> <BaseURL>/1/3/4/1342/1342-0.txt (UTF-8), 1342.txt (ASCII), 1342-8.txt (Latin-1).
// Single-digit IDs (1..9) live under <BaseURL>/0/<id>/.
type ShardedMirror struct {
	name    string
	baseURL string
}

func NewShardedMirror(name, baseURL string) *ShardedMirror {
	return &ShardedMirror{
		name:    strings.TrimSpace(name),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
	}
}

func (m *ShardedMirror) Name() string { return m.name }

func (m *ShardedMirror) CandidateURLs(id int) []string {
	dir := ShardedPath(id)
	return []string{
		fmt.Sprintf("%s/%s/%d-0.txt", m.baseURL, dir, id),
		fmt.Sprintf("%s/%s/%d.txt", m.baseURL, dir, id),
		fmt.Sprintf("%s/%s/%d-8.txt", m.baseURL, dir, id),
	}
}

// ShardedPath computes the classic Project Gutenberg digit-sharded directory path for id.
// Examples: 7 -> "0/7", 84 -> "8/84", 1342 -> "1/3/4/1342".
func ShardedPath(id int) string {
	s := strconv.Itoa(id)
	if len(s) == 1 {
		return "0/" + s
	}
	parts := make([]string, 0, len(s))
	for i := 0; i < len(s)-1; i++ {
		parts = append(parts, s[i:i+1])
	}
	parts = append(parts, s)
	return strings.Join(parts, "/")
}

// DefaultMirrors returns a polite default mirror list (official flat cache + classic sharded files tree).
func DefaultMirrors() []Mirror {
	return []Mirror{
		NewFlatCacheMirror("gutenberg-cache", "https://www.gutenberg.org/cache/epub"),
		NewShardedMirror("gutenberg-files", "https://www.gutenberg.org/files"),
	}
}