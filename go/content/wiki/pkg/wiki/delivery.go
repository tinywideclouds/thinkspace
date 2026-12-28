package wiki

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/tinywideclouds.com/webcache/pkg/content"
)

const LicenseCCBYSA = "CC BY-SA 4.0"

var multiBlankLineRe = regexp.MustCompile(`\n{3,}`)

// CachedSection stores format-neutral pruned HTML and harvested wikilinks in lookupcache.
type CachedSection struct {
	ID        string   `json:"id"`
	Heading   string   `json:"heading"`
	Level     int      `json:"level"`
	CleanHTML string   `json:"cleanHtml"`
	Bytes     int      `json:"bytes"`
	Links     []string `json:"links,omitempty"`
}

// Article is the format-neutral cached structure persisted on disk.
type Article struct {
	Lang         string          `json:"lang"`
	Title        string          `json:"title"`
	CanonicalURL string          `json:"canonicalUrl"`
	RevisionID   string          `json:"revisionId,omitempty"`
	Sections     []CachedSection `json:"sections"`
	Links        []string        `json:"links,omitempty"`
	TotalBytes   int             `json:"totalBytes"`
}

// Deliver projects a cached Article into a pure content.Document in the requested format.
func Deliver(coord Coordinate, art Article, fetchedAt time.Time, opts content.FetchOptions) (content.Document, error) {
	format := opts.Format
	if format == "" {
		format = coord.Format
	}
	if format == "" {
		format = content.FormatMarkdown
	}
	if _, err := content.ParseFormat(string(format)); err != nil {
		return content.Document{}, err
	}

	effectiveCoord := coord
	effectiveCoord.Format = format
	if s := strings.TrimSpace(opts.Section); s != "" {
		effectiveCoord.Section = s
	}

	selected := selectSections(art.Sections, effectiveCoord.Section)
	deliveredSections := make([]content.Section, 0, len(selected))
	totalSectionBytes := 0
	var activeLinks []string
	seenLinks := make(map[string]struct{})

	selfSlug := strings.ToLower(strings.ReplaceAll(art.Title, " ", "_"))
	for _, sec := range selected {
		secBody := formatSectionBody(sec, format)
		deliveredSections = append(deliveredSections, content.Section{
			ID:      sec.ID,
			Heading: sec.Heading,
			Level:   sec.Level,
			Body:    secBody,
			Bytes:   len(secBody),
		})
		totalSectionBytes += len(secBody)

		for _, linkURI := range sec.Links {
			lower := strings.ToLower(linkURI)
			if strings.HasSuffix(lower, "/"+selfSlug) {
				continue
			}
			if _, exists := seenLinks[lower]; !exists {
				seenLinks[lower] = struct{}{}
				activeLinks = append(activeLinks, linkURI)
			}
		}
	}

	sourceURL := art.CanonicalURL
	var parentURI string
	if effectiveCoord.Section != "" {
		sourceURL += "#" + strings.ReplaceAll(effectiveCoord.Section, " ", "_")
		parentCoord := effectiveCoord
		parentCoord.Section = ""
		parentURI = parentCoord.URI(format)
	}

	uri := effectiveCoord.URI(format)
	fullBody := assembleDocumentBody(uri, sourceURL, art, format, deliveredSections)

	var langs []string
	if art.Lang != "" {
		langs = []string{art.Lang}
	}

	return content.Document{
		URI:         uri,
		ParentURI:   parentURI,
		SourceURL:   sourceURL,
		RevisionID:  art.RevisionID,
		FetchedAt:   fetchedAt,
		License:     LicenseCCBYSA,
		Title:       art.Title,
		Languages:   langs,
		Links:       activeLinks,
		Format:      format,
		ContentType: format.ContentType(),
		Sections:    deliveredSections,
		Body:        fullBody,
		TotalBytes:  totalSectionBytes,
	}, nil
}

func selectSections(all []CachedSection, targetSection string) []CachedSection {
	if strings.TrimSpace(targetSection) == "" {
		return all
	}
	normTarget := normalizeAnchor(targetSection)
	var out []CachedSection
	for _, sec := range all {
		if sec.Level == 0 || normalizeAnchor(sec.ID) == normTarget || normalizeAnchor(sec.Heading) == normTarget {
			out = append(out, sec)
		}
	}
	return out
}

func formatSectionBody(sec CachedSection, format content.DeliveryFormat) string {
	switch format {
	case content.FormatHTML:
		return sec.CleanHTML
	case content.FormatXML:
		var buf bytes.Buffer
		md := htmlFragmentToMarkdown(sec.CleanHTML)
		_ = xml.EscapeText(&buf, []byte(md))
		return buf.String()
	default:
		return htmlFragmentToMarkdown(sec.CleanHTML)
	}
}

func assembleDocumentBody(
	uri string,
	sourceURL string,
	art Article,
	format content.DeliveryFormat,
	sections []content.Section,
) string {
	switch format {
	case content.FormatXML:
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
		fmt.Fprintf(&b, `<document uri=%q source=%q title=%q revision_id=%q license=%q>`+"\n",
			uri, sourceURL, art.Title, art.RevisionID, LicenseCCBYSA)
		for _, sec := range sections {
			fmt.Fprintf(&b, "  <section id=%q heading=%q level=\"%d\">\n%s\n  </section>\n",
				sec.ID, sec.Heading, sec.Level, sec.Body)
		}
		b.WriteString("</document>\n")
		return b.String()

	case content.FormatHTML:
		var b strings.Builder
		b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n")
		fmt.Fprintf(&b, "<title>%s</title>\n", html.EscapeString(art.Title))
		fmt.Fprintf(&b, "<link rel=\"canonical\" href=%q>\n", sourceURL)
		if art.RevisionID != "" {
			fmt.Fprintf(&b, "<meta name=\"revision-id\" content=%q>\n", art.RevisionID)
		}
		fmt.Fprintf(&b, "<meta name=\"license\" content=%q>\n</head>\n<body>\n", LicenseCCBYSA)
		fmt.Fprintf(&b, "<article data-uri=%q>\n<h1>%s</h1>\n", uri, html.EscapeString(art.Title))
		for _, sec := range sections {
			fmt.Fprintf(&b, "<section id=%q>\n%s\n</section>\n", sec.ID, sec.Body)
		}
		b.WriteString("</article>\n</body>\n</html>\n")
		return b.String()

	default: // Markdown
		var b strings.Builder
		fmt.Fprintf(&b, "---\nsource: %s\ntitle: %q\n", sourceURL, art.Title)
		if art.RevisionID != "" {
			fmt.Fprintf(&b, "revision_id: %q\n", art.RevisionID)
		}
		fmt.Fprintf(&b, "license: %s\n---\n\n", LicenseCCBYSA)
		fmt.Fprintf(&b, "# %s\n\n", art.Title)
		for _, sec := range sections {
			b.WriteString(sec.Body)
			b.WriteString("\n\n")
		}
		return strings.TrimSpace(b.String()) + "\n"
	}
}

// --- Clean HTML Fragment -> GFM Markdown Projector ---

func htmlFragmentToMarkdown(cleanHTML string) string {
	wrapperNode := &nethtml.Node{Type: nethtml.ElementNode, DataAtom: atom.Div, Data: "div"}
	nodes, err := nethtml.ParseFragment(strings.NewReader(cleanHTML), wrapperNode)
	if err != nil {
		return cleanHTML
	}
	var b strings.Builder
	for _, n := range nodes {
		renderMDBlock(&b, n, 0)
	}
	return multiBlankLineRe.ReplaceAllString(strings.TrimSpace(b.String()), "\n\n")
}

func renderMDBlock(b *strings.Builder, n *nethtml.Node, listDepth int) {
	if n == nil {
		return
	}
	if n.Type == nethtml.TextNode {
		text := collapseSpaces(n.Data)
		if strings.TrimSpace(text) != "" {
			b.WriteString(text)
		}
		return
	}
	if n.Type != nethtml.ElementNode {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderMDBlock(b, c, listDepth)
		}
		return
	}

	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		lvl := int(n.DataAtom.String()[1] - '0')
		if text := strings.TrimSpace(renderMDInlineChildren(n)); text != "" {
			b.WriteString("\n\n" + strings.Repeat("#", lvl) + " " + text + "\n\n")
		}
	case atom.P:
		if text := strings.TrimSpace(renderMDInlineChildren(n)); text != "" {
			b.WriteString("\n\n" + text + "\n\n")
		}
	case atom.Pre:
		if raw := strings.Trim(plainText(n), "\n"); raw != "" {
			b.WriteString("\n\n```\n" + raw + "\n```\n\n")
		}
	case atom.Blockquote:
		var sub strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderMDBlock(&sub, c, listDepth)
		}
		inner := multiBlankLineRe.ReplaceAllString(strings.TrimSpace(sub.String()), "\n\n")
		if inner != "" {
			b.WriteString("\n\n")
			for line := range strings.SplitSeq(inner, "\n") {
				if strings.TrimSpace(line) == "" {
					b.WriteString(">\n")
				} else {
					b.WriteString("> " + line + "\n")
				}
			}
			b.WriteString("\n")
		}
	case atom.Ul, atom.Ol:
		if listDepth == 0 {
			b.WriteString("\n\n")
		} else {
			b.WriteString("\n")
		}
		idx := 1
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == nethtml.ElementNode && c.DataAtom == atom.Li {
				prefix := "- "
				if n.DataAtom == atom.Ol {
					prefix = strconv.Itoa(idx) + ". "
					idx++
				}
				renderMDListItem(b, c, prefix, listDepth)
			}
		}
		if listDepth == 0 {
			b.WriteString("\n")
		}
	case atom.Dl:
		b.WriteString("\n\n")
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != nethtml.ElementNode {
				continue
			}
			switch c.DataAtom {
			case atom.Dt:
				if t := strings.TrimSpace(renderMDInlineChildren(c)); t != "" {
					b.WriteString("**" + t + "**\n")
				}
			case atom.Dd:
				if t := strings.TrimSpace(renderMDInlineChildren(c)); t != "" {
					b.WriteString(": " + t + "\n")
				}
			}
		}
		b.WriteString("\n")
	case atom.Table:
		if tbl := renderMDTable(n); tbl != "" {
			b.WriteString("\n\n" + tbl + "\n\n")
		}
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderMDBlock(b, c, listDepth)
		}
	}
}

func renderMDListItem(b *strings.Builder, li *nethtml.Node, prefix string, depth int) {
	indent := strings.Repeat("  ", depth)
	var inlineBuf strings.Builder
	var nested []*nethtml.Node
	for c := li.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.ElementNode && (c.DataAtom == atom.Ul || c.DataAtom == atom.Ol) {
			nested = append(nested, c)
			continue
		}
		renderMDInline(&inlineBuf, c)
	}
	line := strings.TrimSpace(collapseSpaces(inlineBuf.String()))
	if line != "" || len(nested) > 0 {
		b.WriteString(indent + prefix + line)
		for _, nl := range nested {
			renderMDBlock(b, nl, depth+1)
		}
		if !strings.HasSuffix(b.String(), "\n") {
			b.WriteString("\n")
		}
	}
}

func renderMDInlineChildren(n *nethtml.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderMDInline(&b, c)
	}
	return collapseSpaces(b.String())
}

func renderMDInline(b *strings.Builder, n *nethtml.Node) {
	if n == nil {
		return
	}
	if n.Type == nethtml.TextNode {
		b.WriteString(n.Data)
		return
	}
	if n.Type != nethtml.ElementNode {
		return
	}
	switch n.DataAtom {
	case atom.Br:
		b.WriteString(" ")
	case atom.B, atom.Strong:
		if t := strings.TrimSpace(renderMDInlineChildren(n)); t != "" {
			b.WriteString("**" + t + "**")
		}
	case atom.I, atom.Em:
		if t := strings.TrimSpace(renderMDInlineChildren(n)); t != "" {
			b.WriteString("*" + t + "*")
		}
	case atom.Code:
		if t := strings.TrimSpace(plainText(n)); t != "" {
			b.WriteString("`" + t + "`")
		}
	case atom.Sub:
		if t := strings.TrimSpace(renderMDInlineChildren(n)); t != "" {
			b.WriteString("_" + t)
		}
	case atom.Sup:
		if t := strings.TrimSpace(renderMDInlineChildren(n)); t != "" {
			b.WriteString("^" + t)
		}
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderMDInline(b, c)
		}
	}
}

func renderMDTable(tbl *nethtml.Node) string {
	var rows [][]string
	maxCols := 0
	var collect func(*nethtml.Node)
	collect = func(cur *nethtml.Node) {
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != nethtml.ElementNode || c.DataAtom == atom.Table || c.DataAtom == atom.Caption {
				continue
			}
			if c.DataAtom == atom.Tr {
				var row []string
				for cell := c.FirstChild; cell != nil; cell = cell.NextSibling {
					if cell.Type == nethtml.ElementNode && (cell.DataAtom == atom.Th || cell.DataAtom == atom.Td) {
						val := strings.TrimSpace(renderMDInlineChildren(cell))
						val = strings.ReplaceAll(val, "|", `\|`)
						val = strings.ReplaceAll(val, "\n", " ")
						row = append(row, val)
					}
				}
				if len(row) > 0 {
					maxCols = max(maxCols, len(row))
					rows = append(rows, row)
				}
				continue
			}
			collect(c)
		}
	}
	collect(tbl)
	if len(rows) == 0 || maxCols == 0 {
		return ""
	}
	var b strings.Builder
	for rIdx, row := range rows {
		for len(row) < maxCols {
			row = append(row, "")
		}
		fmt.Fprintf(&b, "| %s |\n", strings.Join(row, " | "))
		if rIdx == 0 {
			seps := make([]string, maxCols)
			for i := range seps {
				seps[i] = "---"
			}
			fmt.Fprintf(&b, "| %s |\n", strings.Join(seps, " | "))
		}
	}
	return strings.TrimSpace(b.String())
}

func plainText(n *nethtml.Node) string {
	var b strings.Builder
	var walk func(*nethtml.Node)
	walk = func(cur *nethtml.Node) {
		if cur.Type == nethtml.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func collapseSpaces(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		inSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

func normalizeAnchor(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "_", " "))
}