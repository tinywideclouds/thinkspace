package turn

import (
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// markdownLinkRe matches Markdown links `[label](url)` including balanced 1-level parentheses
// common in Wikipedia disambiguation URLs such as `[https://en.wikipedia.org/wiki/Go_(game](https://en.wikipedia.org/wiki/Go_(game))`.
var markdownLinkRe = regexp.MustCompile(`\[([^\]]+)\]\(((?:\([^()\s]*\)|[^()\s])+)\)`)

type virtualProvenance struct {
	virtualURI string
	baseURI    string // virtualURI without #fragment
	sourceURL  string
	baseSource string // sourceURL without #fragment
	title      string
	status     string
}

func extractVirtualProvenance(items []cognition.WorkbenchItem) []virtualProvenance {
	var out []virtualProvenance
	for _, item := range items {
		if !workbench.IsSchemeURI(item.Path) {
			continue
		}
		vp := parseItemProvenance(item.Path, item.Content)
		if vp.sourceURL == "" {
			continue
		}
		out = append(out, vp)
	}
	return out
}

func parseItemProvenance(virtualURI, content string) virtualProvenance {
	baseURI, _, _ := strings.Cut(strings.TrimSpace(virtualURI), "#")
	vp := virtualProvenance{
		virtualURI: strings.TrimSpace(virtualURI),
		baseURI:    baseURI,
		status:     workbench.VirtualStatusOK,
	}

	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "---\n") || strings.HasPrefix(trimmed, "---\r\n") {
		norm := strings.ReplaceAll(trimmed, "\r\n", "\n")
		rest := norm[4:]
		if endIdx := strings.Index(rest, "\n---"); endIdx != -1 {
			frontmatter := rest[:endIdx]
			for line := range strings.SplitSeq(frontmatter, "\n") {
				key, rawVal, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				val := strings.TrimSpace(rawVal)
				if unquoted, err := strconv.Unquote(val); err == nil {
					val = unquoted
				}
				switch strings.TrimSpace(key) {
				case "source":
					vp.sourceURL = val
				case "title":
					vp.title = val
				case "status":
					vp.status = val
				}
			}
		}
	} else if strings.HasPrefix(trimmed, "<?xml") || strings.HasPrefix(trimmed, "<context_document") || strings.HasPrefix(trimmed, "<article") {
		vp.sourceURL = extractQuotedAttr(trimmed, "source=")
		if vp.sourceURL == "" {
			vp.sourceURL = extractQuotedAttr(trimmed, "data-source=")
		}
		vp.title = extractQuotedAttr(trimmed, "title=")
		if vp.title == "" {
			vp.title = extractFirstTagText(trimmed, "h1")
		}
	}

	vp.baseSource, _, _ = strings.Cut(vp.sourceURL, "#")
	return vp
}

func extractQuotedAttr(s, prefix string) string {
	idx := strings.Index(s, prefix)
	if idx == -1 {
		return ""
	}
	after := s[idx+len(prefix):]
	if len(after) < 2 || after[0] != '"' {
		return ""
	}
	end := strings.IndexByte(after[1:], '"')
	if end == -1 {
		return ""
	}
	return html.UnescapeString(after[1 : 1+end])
}

func extractFirstTagText(s, tag string) string {
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	start := strings.Index(s, openTag)
	if start == -1 {
		return ""
	}
	after := s[start+len(openTag):]
	end := strings.Index(after, closeTag)
	if end == -1 {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(after[:end]))
}

// isVirtualURIBoundaryByte reports whether ch terminates a virtual base URI token
// (e.g. `#fragment`, `)`, `]`, whitespace, quotes, or sentence punctuation) rather than continuing a path slug.
func isVirtualURIBoundaryByte(ch byte) bool {
	switch ch {
	case '#', ')', ']', '>', '"', '\'', '`', ' ', '\t', '\r', '\n', ',', ';', '?':
		return true
	default:
		return false
	}
}

func replaceVirtualURIPrefixOnBoundary(text, vPrefix, replacement string) string {
	if vPrefix == "" || !strings.Contains(text, vPrefix) {
		return text
	}
	var out strings.Builder
	out.Grow(len(text))

	cursor := 0
	for cursor < len(text) {
		relIdx := strings.Index(text[cursor:], vPrefix)
		if relIdx == -1 {
			out.WriteString(text[cursor:])
			break
		}
		matchStart := cursor + relIdx
		matchEnd := matchStart + len(vPrefix)

		validBoundary := matchEnd == len(text) || isVirtualURIBoundaryByte(text[matchEnd])
		if !validBoundary && text[matchEnd] == '.' {
			if matchEnd+1 == len(text) || isVirtualURIBoundaryByte(text[matchEnd+1]) {
				validBoundary = true
			}
		}

		if validBoundary {
			out.WriteString(text[cursor:matchStart])
			out.WriteString(replacement)
			cursor = matchEnd
		} else {
			out.WriteString(text[cursor:matchEnd])
			cursor = matchEnd
		}
	}
	return out.String()
}

// enrichWithVirtualAttribution normalizes any stray virtual scheme links (e.g. wiki://...) in text
// to their real canonical SourceURL, appends all virtual workbench URLSourceStatus entries
// (including FETCH_FAILED failures), and records CitationSpan byte offsets for cited links.
func enrichWithVirtualAttribution(
	workbenchItems []cognition.WorkbenchItem,
	text string,
	existingSources []llm.URLSourceStatus,
	existingCitations []llm.CitationSpan,
) (normalizedText string, sources []llm.URLSourceStatus, citations []llm.CitationSpan) {
	vItems := extractVirtualProvenance(workbenchItems)
	if len(vItems) == 0 {
		return text, existingSources, existingCitations
	}

	normalizedText = text
	byBaseVirtual := make(map[string]virtualProvenance, len(vItems)*2)
	byBaseSource := make(map[string]virtualProvenance, len(vItems))

	for _, vp := range vItems {
		byBaseVirtual[vp.baseURI] = vp
		if vp.baseSource != "" {
			byBaseSource[vp.baseSource] = vp
		}
		for _, ext := range []string{".md", ".xml", ".html"} {
			if strings.HasSuffix(vp.baseURI, ext) {
				trimmedPrefix := strings.TrimSuffix(vp.baseURI, ext)
				if _, exists := byBaseVirtual[trimmedPrefix]; !exists {
					byBaseVirtual[trimmedPrefix] = vp
				}
			}
		}
	}

	virtualPrefixes := make([]string, 0, len(byBaseVirtual))
	for prefix := range byBaseVirtual {
		virtualPrefixes = append(virtualPrefixes, prefix)
	}
	sort.Slice(virtualPrefixes, func(i, j int) bool {
		if len(virtualPrefixes[i]) != len(virtualPrefixes[j]) {
			return len(virtualPrefixes[i]) > len(virtualPrefixes[j])
		}
		return virtualPrefixes[i] < virtualPrefixes[j]
	})

	for _, vPrefix := range virtualPrefixes {
		vp := byBaseVirtual[vPrefix]
		if vp.baseSource != "" {
			normalizedText = replaceVirtualURIPrefixOnBoundary(normalizedText, vPrefix, vp.baseSource)
		}
	}

	sources = append([]llm.URLSourceStatus(nil), existingSources...)
	seenURL := make(map[string]int, len(sources))
	for i, s := range sources {
		seenURL[s.URL] = i
	}
	for _, vp := range vItems {
		if idx, exists := seenURL[vp.sourceURL]; exists {
			if sources[idx].Title == "" && vp.title != "" {
				sources[idx].Title = vp.title
			}
			if sources[idx].Status == "" && vp.status != "" {
				sources[idx].Status = vp.status
			}
			continue
		}
		seenURL[vp.sourceURL] = len(sources)
		sources = append(sources, llm.URLSourceStatus{
			URL:    vp.sourceURL,
			Title:  vp.title,
			Status: vp.status,
		})
	}

	citations = append([]llm.CitationSpan(nil), existingCitations...)
	type spanKey struct {
		start int
		end   int
		url   string
	}
	seenSpans := make(map[spanKey]bool, len(citations))
	for _, c := range citations {
		seenSpans[spanKey{start: c.StartIndex, end: c.EndIndex, url: c.URL}] = true
	}

	for _, loc := range markdownLinkRe.FindAllStringSubmatchIndex(normalizedText, -1) {
		fullStart, fullEnd := loc[0], loc[1]
		linkTarget := normalizedText[loc[4]:loc[5]]
		baseTarget, _, _ := strings.Cut(linkTarget, "#")
		vp, matched := byBaseSource[baseTarget]
		if !matched || vp.status == workbench.VirtualStatusFetchFailed {
			continue
		}
		key := spanKey{start: fullStart, end: fullEnd, url: linkTarget}
		if seenSpans[key] {
			continue
		}
		seenSpans[key] = true
		citations = append(citations, llm.CitationSpan{
			StartIndex: fullStart,
			EndIndex:   fullEnd,
			URL:        linkTarget,
			Title:      vp.title,
		})
	}

	return normalizedText, sources, citations
}