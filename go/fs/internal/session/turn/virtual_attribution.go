package turn

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

var markdownLinkRe = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)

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
	if strings.HasPrefix(trimmed, "---\n") {
		rest := trimmed[4:]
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
	return after[1 : 1+end]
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
	byBaseVirtual := make(map[string]virtualProvenance, len(vItems))
	byBaseSource := make(map[string]virtualProvenance, len(vItems))

	for _, vp := range vItems {
		byBaseVirtual[vp.baseURI] = vp
		if vp.baseSource != "" {
			byBaseSource[vp.baseSource] = vp
		}
		// Also map extensionless virtual URI (e.g. wiki://en/Hurrian_songs -> https://en.wikipedia.org/wiki/Hurrian_songs)
		for _, ext := range []string{".md", ".xml", ".html"} {
			if strings.HasSuffix(vp.baseURI, ext) {
				byBaseVirtual[strings.TrimSuffix(vp.baseURI, ext)] = vp
			}
		}
	}

	// 1. Rewrite any stray virtual URIs in response text to their real external SourceURL
	for vPrefix, vp := range byBaseVirtual {
		if vp.baseSource != "" && strings.Contains(normalizedText, vPrefix) {
			normalizedText = strings.ReplaceAll(normalizedText, vPrefix, vp.baseSource)
		}
	}

	// 2. Merge URLSourceStatus entries (preserving both VIRTUAL_WORKBENCH_OK and FETCH_FAILED)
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

	// 3. Extract CitationSpans for Markdown links [label](https://...wikipedia.org/...) matching virtual items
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
