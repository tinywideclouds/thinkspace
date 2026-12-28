package parsoid

import (
	"bytes"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type PrunedSection struct {
	ID        string
	Heading   string
	Level     int
	CleanHTML string
	Bytes     int
	Links     []string // Deduplicated internal Wikipedia article slugs referenced in this section
}

type PruneOptions struct {
	KeepInfoboxes bool
	KeepLinks     bool // False by default: unwraps <a> tags to plain inline children
}

var droppedTailHeadings = map[string]bool{
	"see also":        true,
	"notes":           true,
	"footnotes":       true,
	"references":      true,
	"citations":       true,
	"sources":         true,
	"further reading": true,
	"external links":  true,
	"works cited":     true,
	"general sources": true,
}

var droppedWikiNamespaces = map[string]bool{
	"file":      true,
	"image":     true,
	"media":     true,
	"special":   true,
	"talk":      true,
	"user":      true,
	"wikipedia": true,
	"wp":        true,
	"project":   true,
	"template":  true,
	"help":      true,
	"category":  true,
	"portal":    true,
	"draft":     true,
	"module":    true,
	"mos":       true,
	"timedtext": true,
	"mediawiki": true,
}

var droppedClasses = []string{
	"mw-ref",
	"reflist",
	"mw-references-wrap",
	"navbox",
	"vertical-navbox",
	"sidebar",
	"sistersitebox",
	"mw-editsection",
	"hatnote",
	"ambox",
	"catlinks",
	"authority-control",
	"noprint",
	"mw-empty-elt",
	"shortdescription",
}

type Pruner struct{}

func NewPruner() *Pruner {
	return &Pruner{}
}

func (p *Pruner) Prune(rawHTML []byte, opts PruneOptions) ([]PrunedSection, error) {
	doc, err := html.Parse(bytes.NewReader(rawHTML))
	if err != nil {
		return nil, err
	}

	sectionNodes := findTopLevelSections(doc)
	var out []PrunedSection

	for _, secNode := range sectionNodes {
		id, heading, level := extractSectionHeader(secNode)
		if level >= 2 && droppedTailHeadings[strings.ToLower(strings.TrimSpace(heading))] {
			continue
		}

		var links []string
		seenLinks := make(map[string]struct{})
		pruneNode(secNode, opts, seenLinks, &links)
		stripAttributesRecursive(secNode, opts.KeepLinks)

		if strings.TrimSpace(rawText(secNode)) == "" {
			continue
		}

		var buf bytes.Buffer
		for c := secNode.FirstChild; c != nil; c = c.NextSibling {
			if err := html.Render(&buf, c); err != nil {
				return nil, err
			}
		}

		cleanHTML := strings.TrimSpace(buf.String())
		if cleanHTML == "" {
			continue
		}

		out = append(out, PrunedSection{
			ID:        id,
			Heading:   heading,
			Level:     level,
			CleanHTML: cleanHTML,
			Bytes:     len(cleanHTML),
			Links:     links,
		})
	}

	return out, nil
}

func findTopLevelSections(root *html.Node) []*html.Node {
	var body *html.Node
	var findBody func(*html.Node)
	findBody = func(n *html.Node) {
		if n.Type == html.ElementNode && n.DataAtom == atom.Body {
			body = n
			return
		}
		for c := n.FirstChild; c != nil && body == nil; c = c.NextSibling {
			findBody(c)
		}
	}
	findBody(root)
	if body == nil {
		return nil
	}

	var out []*html.Node
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.DataAtom == atom.Section && hasAttr(c, "data-mw-section-id") {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = append(out, body)
	}
	return out
}

func pruneNode(n *html.Node, opts PruneOptions, seenLinks map[string]struct{}, links *[]string) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling

		if shouldDropNode(c, opts) {
			n.RemoveChild(c)
			c = next
			continue
		}

		if c.Type == html.ElementNode && c.DataAtom == atom.A {
			if slug, ok := extractWikiLinkSlug(c); ok {
				key := strings.ToLower(slug)
				if _, exists := seenLinks[key]; !exists {
					seenLinks[key] = struct{}{}
					*links = append(*links, slug)
				}
			}

			if !opts.KeepLinks {
				pruneNode(c, opts, seenLinks, links)
				for child := c.FirstChild; child != nil; {
					nextChild := child.NextSibling
					c.RemoveChild(child)
					n.InsertBefore(child, c)
					child = nextChild
				}
				n.RemoveChild(c)
				c = next
				continue
			}
		}

		if c.Type == html.ElementNode && c.DataAtom == atom.Span {
			pruneNode(c, opts, seenLinks, links)
			for child := c.FirstChild; child != nil; {
				nextChild := child.NextSibling
				c.RemoveChild(child)
				n.InsertBefore(child, c)
				child = nextChild
			}
			n.RemoveChild(c)
			c = next
			continue
		}

		pruneNode(c, opts, seenLinks, links)
		c = next
	}
}

func extractWikiLinkSlug(a *html.Node) (string, bool) {
	// Skip non-existent redlinks ("class=new") and external links
	if hasClass(a, "new") || hasClass(a, "external") || hasClass(a, "extiw") {
		return "", false
	}
	rel := getAttr(a, "rel")
	if rel != "" && !strings.Contains(rel, "mw:WikiLink") {
		return "", false
	}

	href := strings.TrimSpace(getAttr(a, "href"))
	if href == "" || strings.HasPrefix(href, "#") {
		return "", false
	}

	var rawSlug string
	switch {
	case strings.HasPrefix(href, "./"):
		rawSlug = strings.TrimPrefix(href, "./")
	case strings.HasPrefix(href, "/wiki/"):
		rawSlug = strings.TrimPrefix(href, "/wiki/")
	default:
		return "", false
	}

	if qIdx := strings.IndexByte(rawSlug, '?'); qIdx != -1 {
		rawSlug = rawSlug[:qIdx]
	}
	if fIdx := strings.IndexByte(rawSlug, '#'); fIdx != -1 {
		rawSlug = rawSlug[:fIdx]
	}
	decoded, err := url.PathUnescape(rawSlug)
	if err == nil {
		rawSlug = decoded
	}
	slug := strings.TrimSpace(strings.ReplaceAll(rawSlug, " ", "_"))
	slug = strings.TrimPrefix(slug, "/")
	if slug == "" {
		return "", false
	}

	if ns, _, hasColon := strings.Cut(slug, ":"); hasColon {
		normNS := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(ns), "_", " "))
		if droppedWikiNamespaces[normNS] || strings.HasSuffix(normNS, " talk") {
			return "", false
		}
	}
	return slug, true
}

func stripAttributesRecursive(n *html.Node, keepLinks bool) {
	if n.Type == html.ElementNode {
		var kept []html.Attribute
		for _, a := range n.Attr {
			switch {
			case keepLinks && n.DataAtom == atom.A && a.Key == "href":
				kept = append(kept, a)
			case (n.DataAtom == atom.Td || n.DataAtom == atom.Th) && (a.Key == "colspan" || a.Key == "rowspan"):
				kept = append(kept, a)
			case (n.DataAtom == atom.H2 || n.DataAtom == atom.H3 || n.DataAtom == atom.H4) && a.Key == "id":
				kept = append(kept, a)
			}
		}
		n.Attr = kept
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		stripAttributesRecursive(c, keepLinks)
	}
}

func shouldDropNode(n *html.Node, opts PruneOptions) bool {
	if n.Type == html.CommentNode {
		return true
	}
	if n.Type != html.ElementNode {
		return false
	}

	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Link, atom.Meta, atom.Figure, atom.Img, atom.Audio, atom.Video, atom.Noscript:
		return true
	case atom.Sup:
		if hasClass(n, "mw-ref") || hasClass(n, "reference") || hasClass(n, "noprint") {
			return true
		}
	}

	if role := getAttr(n, "role"); role == "navigation" || role == "note" {
		return true
	}
	if typeof := getAttr(n, "typeof"); strings.Contains(typeof, "mw:Extension/references") {
		return true
	}
	if !opts.KeepInfoboxes && hasClass(n, "infobox") {
		return true
	}
	return slices.ContainsFunc(droppedClasses, func(cls string) bool {
		return hasClass(n, cls)
	})
}

func extractSectionHeader(sec *html.Node) (id string, heading string, level int) {
	if getAttr(sec, "data-mw-section-id") == "0" {
		return "Lead", "Lead", 0
	}
	for c := sec.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			switch c.DataAtom {
			case atom.H2:
				return getAttr(c, "id"), strings.TrimSpace(rawText(c)), 2
			case atom.H3:
				return getAttr(c, "id"), strings.TrimSpace(rawText(c)), 3
			}
		}
	}
	return "", "", 0
}

func rawText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func hasClass(n *html.Node, target string) bool {
	return slices.Contains(strings.Fields(getAttr(n, "class")), target)
}