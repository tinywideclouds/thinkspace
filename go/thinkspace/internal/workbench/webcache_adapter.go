package workbench

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"strings"

	"github.com/tinywideclouds.com/webcache/pkg/content"
)

var _ VirtualProvider = (*WebCacheAdapter)(nil)

// WebCacheAdapter translates pure webcache content.Document payloads into LLM-sized
// VirtualItem records, owning token estimation and budget compaction.
type WebCacheAdapter struct {
	source           content.Source
	defaultMaxTokens int
	estimateTokens   TokenEstimator
}

func NewWebCacheAdapter(source content.Source, defaultMaxTokens int, estimator TokenEstimator) *WebCacheAdapter {
	if estimator == nil {
		estimator = defaultEstimateTokens
	}
	return &WebCacheAdapter{
		source:           source,
		defaultMaxTokens: defaultMaxTokens,
		estimateTokens:   estimator,
	}
}

func (a *WebCacheAdapter) Scheme() string {
	if a == nil || a.source == nil {
		return ""
	}
	return a.source.Scheme()
}

func (a *WebCacheAdapter) MatchSource(_ string, rawURI string) (string, bool) {
	if a == nil || a.source == nil {
		return "", false
	}
	return a.source.Match(rawURI)
}

func (a *WebCacheAdapter) Read(
	ctx context.Context,
	uri string,
	opts VirtualReadOptions,
) (VirtualItem, error) {
	if a == nil || a.source == nil {
		return VirtualItem{}, errors.New("webcache adapter: source is nil")
	}

	doc, err := a.source.Fetch(ctx, uri, content.FetchOptions{
		Format:  content.DeliveryFormat(opts.Format),
		Section: opts.Section,
	})
	if err != nil {
		return VirtualItem{}, err
	}

	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = a.defaultMaxTokens
	}

	est := a.estimateTokens
	if est == nil {
		est = defaultEstimateTokens
	}

	body, totalTokens, truncated := packForLLM(doc, maxTokens, est)

	return VirtualItem{
		URI:        doc.URI,
		Title:      doc.Title,
		SourceURL:  doc.SourceURL,
		RevisionID: doc.RevisionID,
		Format:     string(doc.Format),
		Content:    body,
		TokenCount: totalTokens,
		Truncated:  truncated,
		Status:     VirtualStatusOK,
	}, nil
}

type measuredSection struct {
	sec    content.Section
	tokens int
}

func packForLLM(doc content.Document, maxTokens int, est TokenEstimator) (body string, tokens int, truncated bool) {
	// Fast path: when untrimmed and webcache already formatted doc.Body, reuse it if under budget
	fullDocTokens := est(doc.Body)
	if doc.Body != "" && (maxTokens <= 0 || fullDocTokens <= maxTokens) {
		return doc.Body, fullDocTokens, false
	}

	measured := make([]measuredSection, len(doc.Sections))
	fullSectionTokens := 0
	for i, s := range doc.Sections {
		tok := est(s.Body)
		measured[i] = measuredSection{sec: s, tokens: tok}
		fullSectionTokens += tok
	}

	needsCompaction := maxTokens > 0 && fullSectionTokens > maxTokens && len(measured) > 1

	var lead *measuredSection
	rest := measured
	if len(measured) > 0 && measured[0].sec.Level == 0 {
		lead = &measured[0]
		rest = measured[1:]
	}

	var kept []content.Section
	usedTokens := 80
	if lead != nil && needsCompaction {
		usedTokens += lead.tokens + len(rest)*16
	} else if lead != nil {
		kept = append(kept, lead.sec)
		usedTokens += lead.tokens
		lead = nil
	}

	for _, ms := range rest {
		if maxTokens > 0 && usedTokens+ms.tokens > maxTokens {
			truncated = true
			break
		}
		kept = append(kept, ms.sec)
		usedTokens += ms.tokens
	}
	if needsCompaction {
		truncated = true
	}

	out := formatContextEnvelope(doc, lead, rest, kept, truncated)
	return out, est(out), truncated
}

func formatContextEnvelope(
	doc content.Document,
	compactedLead *measuredSection,
	allBody []measuredSection,
	kept []content.Section,
	truncated bool,
) string {
	baseURI, _, _ := strings.Cut(doc.URI, "#")

	switch doc.Format {
	case content.FormatXML:
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
		fmt.Fprintf(&b, `<context_document uri=%q source=%q title=%q revision_id=%q license=%q truncated="%t">`+"\n",
			doc.URI, doc.SourceURL, doc.Title, doc.RevisionID, doc.License, truncated)
		if compactedLead != nil {
			fmt.Fprintf(&b, "  <section id=%q heading=%q level=\"0\">\n%s\n  </section>\n",
				compactedLead.sec.ID, compactedLead.sec.Heading, compactedLead.sec.Body)
		}
		if truncated && len(allBody) > 0 {
			b.WriteString("  <section_directory>\n")
			for _, ms := range allBody {
				anchor := sectionAnchor(ms.sec)
				fmt.Fprintf(&b, "    <entry uri=%q heading=%q tokens=\"%d\"/>\n",
					baseURI+"#"+anchor, ms.sec.Heading, ms.tokens)
			}
			b.WriteString("  </section_directory>\n")
		}
		for _, sec := range kept {
			fmt.Fprintf(&b, "  <section id=%q heading=%q level=\"%d\">\n%s\n  </section>\n",
				sec.ID, sec.Heading, sec.Level, sec.Body)
		}
		b.WriteString("</context_document>\n")
		return b.String()

	case content.FormatHTML:
		var b strings.Builder
		fmt.Fprintf(&b, "<article data-uri=%q data-source=%q data-revision=%q data-truncated=\"%t\">\n",
			doc.URI, doc.SourceURL, doc.RevisionID, truncated)
		fmt.Fprintf(&b, "<h1>%s</h1>\n", html.EscapeString(doc.Title))
		if compactedLead != nil {
			fmt.Fprintf(&b, "<section id=%q>\n%s\n</section>\n", compactedLead.sec.ID, compactedLead.sec.Body)
		}
		if truncated && len(allBody) > 0 {
			b.WriteString("<nav id=\"section-directory\">\n<ul>\n")
			for _, ms := range allBody {
				anchor := sectionAnchor(ms.sec)
				fmt.Fprintf(&b, "  <li><code>%s#%s</code> — %s (~%d tokens)</li>\n",
					html.EscapeString(baseURI), html.EscapeString(anchor), html.EscapeString(ms.sec.Heading), ms.tokens)
			}
			b.WriteString("</ul>\n</nav>\n")
		}
		for _, sec := range kept {
			fmt.Fprintf(&b, "<section id=%q>\n%s\n</section>\n", sec.ID, sec.Body)
		}
		b.WriteString("</article>\n")
		return b.String()

	default:
		var b strings.Builder
		fmt.Fprintf(&b, "---\nsource: %s\ntitle: %q\n", doc.SourceURL, doc.Title)
		if doc.RevisionID != "" {
			fmt.Fprintf(&b, "revision_id: %q\n", doc.RevisionID)
		}
		if doc.License != "" {
			fmt.Fprintf(&b, "license: %s\n", doc.License)
		}
		b.WriteString("---\n\n")
		fmt.Fprintf(&b, "# %s\n\n", doc.Title)

		if compactedLead != nil {
			b.WriteString(compactedLead.sec.Body + "\n\n")
		}
		if truncated && len(allBody) > 0 {
			b.WriteString("## Section Directory (Compacted to fit LLM context budget)\n")
			for _, ms := range allBody {
				anchor := sectionAnchor(ms.sec)
				fmt.Fprintf(&b, "- `%s#%s` — %s (~%d tokens)\n", baseURI, anchor, ms.sec.Heading, ms.tokens)
			}
			b.WriteString("\n")
		}
		for _, sec := range kept {
			b.WriteString(sec.Body + "\n\n")
		}
		// Ensure xml import stays used if XML branch ever refactored
		_ = xml.Header
		return strings.TrimSpace(b.String()) + "\n"
	}
}

func sectionAnchor(sec content.Section) string {
	if sec.ID != "" {
		return sec.ID
	}
	return strings.ReplaceAll(sec.Heading, " ", "_")
}
