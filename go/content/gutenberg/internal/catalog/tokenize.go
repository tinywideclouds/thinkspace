package catalog

import (
	"strings"
	"unicode"
)

var catalogStopWords = map[string]bool{
	"a": true, "an": true, "and": true, "by": true, "de": true,
	"der": true, "die": true, "du": true, "el": true, "et": true,
	"for": true, "from": true, "in": true, "la": true, "le": true,
	"les": true, "of": true, "on": true, "or": true, "the": true,
	"to": true, "und": true, "von": true, "with": true,
}

// IndexTokens extracts deduplicated, diacritic-folded ASCII tokens (len >= 2, non-stopword)
// from a book's Title and Authors for compact Badger prefix indexing.
func IndexTokens(title string, authors []string) []string {
	seen := make(map[string]struct{}, 12)
	var out []string
	collect := func(s string) {
		for _, tok := range FoldTokens(s) {
			if len(tok) < 2 || catalogStopWords[tok] {
				continue
			}
			// Skip 4-digit author birth/death years (1775, 1817) unless part of title
			if _, exists := seen[tok]; !exists {
				seen[tok] = struct{}{}
				out = append(out, tok)
			}
		}
	}
	collect(title)
	for _, a := range authors {
		for _, tok := range FoldTokens(a) {
			if len(tok) < 2 || catalogStopWords[tok] || isFourDigitYear(tok) {
				continue
			}
			if _, exists := seen[tok]; !exists {
				seen[tok] = struct{}{}
				out = append(out, tok)
			}
		}
	}
	return out
}

// QueryTokens extracts search tokens from a user query, dropping stop-words unless the query is all stop-words.
func QueryTokens(raw string) []string {
	all := FoldTokens(raw)
	if len(all) == 0 {
		return nil
	}
	var filtered []string
	for _, tok := range all {
		if len(tok) >= 2 && !catalogStopWords[tok] {
			filtered = append(filtered, tok)
		}
	}
	if len(filtered) > 0 {
		return filtered
	}
	return all
}

// FoldTokens normalizes Latin diacritics to lowercase ASCII and splits on non-alphanumerics.
func FoldTokens(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	for _, r := range s {
		folded, keep := foldCatalogRune(r)
		if !keep {
			continue
		}
		if folded == ' ' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(folded)
		prevSpace = false
	}
	return strings.Fields(b.String())
}

func foldCatalogRune(r rune) (rune, bool) {
	r = unicode.ToLower(r)
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å', 'ā', 'ă', 'ą':
		return 'a', true
	case 'ç', 'ć', 'č':
		return 'c', true
	case 'è', 'é', 'ê', 'ë', 'ē', 'ę', 'ě':
		return 'e', true
	case 'ì', 'í', 'î', 'ï', 'ī':
		return 'i', true
	case 'ł':
		return 'l', true
	case 'ñ', 'ń', 'ň':
		return 'n', true
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ø', 'ō', 'ő':
		return 'o', true
	case 'ś', 'š', 'ş':
		return 's', true
	case 'ù', 'ú', 'û', 'ü', 'ū', 'ű':
		return 'u', true
	case 'ý', 'ÿ':
		return 'y', true
	case 'ź', 'ż', 'ž':
		return 'z', true
	case '\'', '’', '‘':
		return 0, false
	}
	if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
		return r, true
	}
	return ' ', true
}

func isFourDigitYear(tok string) bool {
	if len(tok) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if tok[i] < '0' || tok[i] > '9' {
			return false
		}
	}
	return true
}