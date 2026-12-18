package fuzzy

import (
	"strings"
	"unicode"
)

// FoldedField holds pre-tokenized, diacritic-folded tokens and adjacent 2-token compounds
// (so hyphenated names like "Ur-Nammu" match single-word typos like "Unama").
type FoldedField struct {
	Raw       string
	Joined    string
	Tokens    []string
	Compounds []string
}

// WeightedField pairs a pre-folded document field with its importance multiplier.
type WeightedField struct {
	Field  FoldedField
	Weight float64
}

var stopWords = map[string]bool{
	"a":   true,
	"an":  true,
	"and": true,
	"for": true,
	"in":  true,
	"of":  true,
	"on":  true,
	"the": true,
	"to":  true,
}

// FoldRune maps common Latin/Near-Eastern transliteration diacritics to ASCII base runes.
func FoldRune(r rune) (rune, bool) {
	r = unicode.ToLower(r)
	switch r {
	case 'à', 'á', 'â', 'ã', 'ä', 'å', 'ā', 'ă', 'ą':
		return 'a', true
	case 'ç', 'ć', 'č', 'ĉ':
		return 'c', true
	case 'ď', 'đ', 'ḍ':
		return 'd', true
	case 'è', 'é', 'ê', 'ë', 'ē', 'ĕ', 'ė', 'ę', 'ě':
		return 'e', true
	case 'ĝ', 'ğ', 'ġ', 'ģ':
		return 'g', true
	case 'ĥ', 'ħ', 'ḫ', 'ḥ':
		return 'h', true
	case 'ì', 'í', 'î', 'ï', 'ī', 'ĭ', 'į', 'ı':
		return 'i', true
	case 'ĵ':
		return 'j', true
	case 'ķ':
		return 'k', true
	case 'ĺ', 'ļ', 'ľ', 'ł':
		return 'l', true
	case 'ñ', 'ń', 'ņ', 'ň':
		return 'n', true
	case 'ò', 'ó', 'ô', 'õ', 'ö', 'ø', 'ō', 'ŏ', 'ő':
		return 'o', true
	case 'ŕ', 'ŗ', 'ř':
		return 'r', true
	case 'ś', 'ŝ', 'ş', 'š', 'ṣ':
		return 's', true
	case 'ţ', 'ť', 'ŧ', 'ṭ':
		return 't', true
	case 'ù', 'ú', 'û', 'ü', 'ū', 'ŭ', 'ů', 'ű', 'ų':
		return 'u', true
	case 'ŵ':
		return 'w', true
	case 'ý', 'ÿ', 'ŷ':
		return 'y', true
	case 'ź', 'ż', 'ž', 'ẓ':
		return 'z', true
	case 'ʾ', 'ʿ', '\'', '’', '‘':
		return 0, false
	}
	if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
		return r, true
	}
	return ' ', true
}

// Tokenize folds diacritics, splits on punctuation/whitespace, and returns lowercase ASCII tokens.
func Tokenize(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	for _, r := range s {
		folded, keep := FoldRune(r)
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
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return nil
	}
	return strings.Fields(cleaned)
}

// PrepareField pre-computes folded tokens and adjacent 2-word compounds for fast repeated scoring.
func PrepareField(raw string) FoldedField {
	tokens := Tokenize(raw)
	if len(tokens) == 0 {
		return FoldedField{Raw: raw}
	}
	var compounds []string
	if len(tokens) > 1 {
		compounds = make([]string, 0, len(tokens)-1)
		for i := 0; i < len(tokens)-1; i++ {
			compounds = append(compounds, tokens[i]+tokens[i+1])
		}
	}
	return FoldedField{
		Raw:       raw,
		Joined:    strings.Join(tokens, " "),
		Tokens:    tokens,
		Compounds: compounds,
	}
}

// QueryTokens extracts folded query tokens, dropping stop-words unless the query consists ONLY of stop-words.
func QueryTokens(query string) []string {
	all := Tokenize(query)
	if len(all) == 0 {
		return nil
	}
	filtered := make([]string, 0, len(all))
	for _, tok := range all {
		if !stopWords[tok] {
			filtered = append(filtered, tok)
		}
	}
	if len(filtered) > 0 {
		return filtered
	}
	return all
}

// ScoreQuery scores a raw user query against a document's weighted fields.
// Returns 0 when the document is not a plausible match.
func ScoreQuery(query string, fields []WeightedField) float64 {
	qTokens := QueryTokens(query)
	if len(qTokens) == 0 || len(fields) == 0 {
		return 0
	}

	foldedPhrase := strings.Join(Tokenize(query), " ")
	var phraseBonus float64
	if len(foldedPhrase) >= 3 {
		for _, wf := range fields {
			if wf.Field.Joined == "" {
				continue
			}
			if wf.Field.Joined == foldedPhrase {
				phraseBonus = max(phraseBonus, 0.45*wf.Weight)
			} else if strings.HasPrefix(wf.Field.Joined, foldedPhrase) {
				phraseBonus = max(phraseBonus, 0.30*wf.Weight)
			} else if strings.Contains(wf.Field.Joined, foldedPhrase) {
				phraseBonus = max(phraseBonus, 0.20*wf.Weight)
			}
		}
	}

	var totalScore float64
	matchedTokens := 0

	for _, qt := range qTokens {
		bestTokenWeighted := 0.0
		bestRawSim := 0.0

		for _, wf := range fields {
			sim := scoreTokenAgainstField(qt, wf.Field)
			if sim > bestRawSim {
				bestRawSim = sim
			}
			if weighted := sim * wf.Weight; weighted > bestTokenWeighted {
				bestTokenWeighted = weighted
			}
		}

		minSim := minTokenSimilarity(qt)
		if bestRawSim < minSim {
			continue
		}
		matchedTokens++
		totalScore += bestTokenWeighted
	}

	if matchedTokens == 0 {
		return 0
	}

	// Require majority token coverage on multi-token queries so stray 1-word hits don't pollute top results.
	coverage := float64(matchedTokens) / float64(len(qTokens))
	if len(qTokens) >= 2 && matchedTokens == 1 && totalScore < 1.35 {
		return 0
	}

	avgScore := totalScore / float64(len(qTokens))
	return (avgScore * (0.55 + 0.45*coverage)) + phraseBonus
}

func minTokenSimilarity(qToken string) float64 {
	switch len(qToken) {
	case 0:
		return 1.0
	case 1:
		return 0.90
	case 2:
		return 0.75
	case 3:
		return 0.62
	default:
		return 0.50
	}
}

func scoreTokenAgainstField(qToken string, field FoldedField) float64 {
	if len(field.Tokens) == 0 {
		return 0
	}
	best := 0.0
	for _, cand := range field.Tokens {
		if s := TokenSimilarity(qToken, cand); s > best {
			best = s
			if best >= 1.0 {
				return 1.0
			}
		}
	}
	if len(qToken) >= 4 {
		for _, comp := range field.Compounds {
			if s := TokenSimilarity(qToken, comp) * 0.96; s > best {
				best = s
			}
		}
	}
	return best
}

// TokenSimilarity computes a [0.0, 1.0] fuzzy similarity between a folded query token and candidate token.
func TokenSimilarity(queryTok, candTok string) float64 {
	if queryTok == "" || candTok == "" {
		return 0
	}
	if queryTok == candTok {
		return 1.0
	}

	if strings.HasPrefix(candTok, queryTok) {
		ratio := float64(len(queryTok)) / float64(len(candTok))
		return 0.84 + 0.14*ratio
	}

	if len(queryTok) >= 3 && strings.Contains(candTok, queryTok) {
		ratio := float64(len(queryTok)) / float64(len(candTok))
		return 0.70 + 0.18*ratio
	}

	maxLen := max(len(queryTok), len(candTok))
	minLen := min(len(queryTok), len(candTok))
	if maxLen-minLen > max(4, maxLen/2+1) {
		return 0
	}

	dist := damerauLevenshteinASCII(queryTok, candTok)
	editSim := 1.0 - (float64(dist) / float64(maxLen))
	if queryTok[0] == candTok[0] && editSim > 0 {
		editSim = min(0.95, editSim+0.08)
	}

	subseqSim := 0.0
	if len(queryTok) >= 3 && isOrderedSubsequence(queryTok, candTok) {
		ratio := float64(len(queryTok)) / float64(len(candTok))
		subseqSim = 0.54 + 0.28*ratio
		if queryTok[0] == candTok[0] {
			subseqSim += 0.06
		}
	}

	triSim := 0.0
	if len(queryTok) >= 3 && len(candTok) >= 3 {
		triSim = trigramDiceASCII(queryTok, candTok)
	}

	return max(editSim, max(subseqSim, triSim))
}

func isOrderedSubsequence(needle, haystack string) bool {
	if len(needle) > len(haystack) {
		return false
	}
	ni := 0
	for hi := 0; hi < len(haystack) && ni < len(needle); hi++ {
		if haystack[hi] == needle[ni] {
			ni++
		}
	}
	return ni == len(needle)
}

func damerauLevenshteinASCII(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	prevPrev := make([]int, lb+1)
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)

	for j := 0; j <= lb; j++ {
		prev[j] = j
	}

	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			best := min(del, min(ins, sub))

			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				best = min(best, prevPrev[j-2]+1)
			}
			curr[j] = best
		}
		copy(prevPrev, prev)
		copy(prev, curr)
	}
	return prev[lb]
}

func trigramDiceASCII(a, b string) float64 {
	pa := " " + a + " "
	pb := " " + b + " "
	if len(pa) < 3 || len(pb) < 3 {
		return 0
	}

	na := len(pa) - 2
	nb := len(pb) - 2
	counts := make(map[string]int, na)
	for i := 0; i < na; i++ {
		counts[pa[i:i+3]]++
	}

	shared := 0
	for i := 0; i < nb; i++ {
		tri := pb[i : i+3]
		if c := counts[tri]; c > 0 {
			shared++
			counts[tri] = c - 1
		}
	}
	return (2.0 * float64(shared)) / float64(na+nb)
}
