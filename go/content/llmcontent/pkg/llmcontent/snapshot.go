package llmcontent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/tinywideclouds.com/webcache/pkg/content"
)

const maxFrontmatterLinks = 120

// ASTSection summarizes a navigable section and its estimated token weight inside a snapshotted file.
type ASTSection struct {
	ID      string `json:"id"`
	Heading string `json:"heading"`
	Level   int    `json:"level"`
	Tokens  int    `json:"tokens"`
}

// Snapshot is an audited, self-contained Markdown artifact with Information AST YAML frontmatter,
// ready to be written into a ThinkSpace workbench.
type Snapshot struct {
	Source        string       `json:"source"`        // "wiki" | "gutenberg"
	URI           string       `json:"uri"`           // Canonical URI, e.g. "wiki://en/Epic_of_Gilgamesh.md"
	ParentURI     string       `json:"parentUri,omitempty"`
	SourceURL     string       `json:"sourceUrl"`
	SuggestedPath string       `json:"suggestedPath"` // e.g. "references/wiki/en/Epic_of_Gilgamesh.md"
	Title         string       `json:"title"`
	Authors       []string     `json:"authors,omitempty"`
	RevisionID    string       `json:"revisionId,omitempty"`
	AccessedAt    time.Time    `json:"accessedAt"`
	License       string       `json:"license,omitempty"`
	ContentSHA256 string       `json:"contentSha256"`
	TokenCount    int          `json:"tokenCount"`
	Truncated     bool         `json:"truncated,omitempty"`
	Topics        []string     `json:"topics,omitempty"`
	Links         []string     `json:"links,omitempty"`
	Sections      []ASTSection `json:"sections,omitempty"`
	Markdown      string       `json:"markdown"`
}

// PrepareSnapshot resolves rawURI (`wiki://`, `gutenberg://`, `wikipedia.org`, `gutenberg.org`)
// into an audited Markdown document stamped with Information AST frontmatter and a canonical workbench path.
func (s *Service) PrepareSnapshot(ctx context.Context, rawURI string) (Snapshot, error) {
	src, canonical, ok := s.Match(rawURI)
	if !ok {
		return Snapshot{}, fmt.Errorf("llmcontent: unrecognized content URI %q", rawURI)
	}

	_, directive := splitSpecialFragment(rawURI)
	frag := extractFragment(canonical)
	if directive != "" {
		frag = directive
	}

	accessedAt := time.Now().UTC()

	// Explicit #toc snapshot
	if strings.EqualFold(frag, "toc") {
		insp, err := s.Inspect(ctx, stripFragment(canonical))
		if err != nil {
			return Snapshot{}, err
		}
		proseBody := stripLeadingYAMLFrontmatter(formatLLMDirectoryMarkdown(insp, false))
		sections := make([]ASTSection, len(insp.Sections))
		for i, sec := range insp.Sections {
			sections[i] = ASTSection{
				ID:      sec.ID,
				Heading: sec.Heading,
				Level:   sec.Level,
				Tokens:  sec.EstimatedTokens,
			}
		}
		snap := Snapshot{
			Source:        src.Scheme(),
			URI:           insp.TOCURI,
			ParentURI:     insp.URI,
			SourceURL:     insp.SourceURL,
			SuggestedPath: suggestWorkbenchPath(src.Scheme(), insp.TOCURI, insp.Title),
			Title:         insp.Title + " (Table of Contents)",
			Authors:       insp.Authors,
			AccessedAt:    accessedAt,
			License:       insp.License,
			Sections:      sections,
		}
		snap.Markdown = assembleSnapshotMarkdown(snap, proseBody)
		snap.TokenCount = s.estimateTokens(snap.Markdown)
		snap.Markdown = assembleSnapshotMarkdown(snap, proseBody) // Stamp exact final token count
		sum := sha256.Sum256([]byte(snap.Markdown))
		snap.ContentSHA256 = hex.EncodeToString(sum[:])
		return snap, nil
	}

	// Un-fragmented oversized check -> degrade safely to TOC unless #full or #section was explicitly chosen
	explicitFull := strings.EqualFold(frag, "full")
	if frag == "" {
		if outliner, isOutliner := src.(content.Outliner); isOutliner {
			if outline, outErr := outliner.Outline(ctx, stripFragment(canonical)); outErr == nil {
				if estimateTokensFromBytes(outline.TotalBytes) > s.cfg.SoftMaxTokens && len(outline.Sections) > 1 {
					tocSnap, tocErr := s.PrepareSnapshot(ctx, attachFragment(stripFragment(canonical), "toc"))
					if tocErr == nil {
						tocSnap.Truncated = true
						return tocSnap, nil
					}
				}
			}
		}
	}

	fetchURI := canonical
	if explicitFull {
		fetchURI = stripFragment(canonical)
	}

	doc, err := src.Fetch(ctx, fetchURI, content.FetchOptions{Format: content.FormatMarkdown})
	if err != nil {
		return Snapshot{}, err
	}
	if !doc.FetchedAt.IsZero() {
		accessedAt = doc.FetchedAt.UTC()
	}

	proseBody := stripLeadingYAMLFrontmatter(doc.Body)
	truncated := false
	if s.cfg.HardMaxTokens > 0 && s.estimateTokens(proseBody) > s.cfg.HardMaxTokens {
		maxRunes := s.cfg.HardMaxTokens * 4
		runes := []rune(proseBody)
		if len(runes) > maxRunes {
			proseBody = strings.TrimSpace(string(runes[:maxRunes])) +
				fmt.Sprintf("\n\n[LLM Content Notice: Truncated at %d tokens hard ceiling.]\n", s.cfg.HardMaxTokens)
			truncated = true
		}
	}

	astSections := make([]ASTSection, 0, len(doc.Sections))
	for _, sec := range doc.Sections {
		astSections = append(astSections, ASTSection{
			ID:      sec.ID,
			Heading: sec.Heading,
			Level:   sec.Level,
			Tokens:  estimateTokensFromBytes(sec.Bytes),
		})
	}

	links := doc.Links
	if len(links) > maxFrontmatterLinks {
		links = links[:maxFrontmatterLinks]
	}

	title := doc.Title
	if frag != "" && !explicitFull && len(doc.Sections) == 1 && !strings.EqualFold(doc.Sections[0].Heading, title) {
		title = fmt.Sprintf("%s — %s", doc.Title, doc.Sections[0].Heading)
	}

	snap := Snapshot{
		Source:        src.Scheme(),
		URI:           doc.URI,
		ParentURI:     doc.ParentURI,
		SourceURL:     doc.SourceURL,
		SuggestedPath: suggestWorkbenchPath(src.Scheme(), doc.URI, doc.Title),
		Title:         title,
		Authors:       doc.Authors,
		RevisionID:    doc.RevisionID,
		AccessedAt:    accessedAt,
		License:       doc.License,
		Truncated:     truncated,
		Topics:        doc.Topics,
		Links:         links,
		Sections:      astSections,
	}

	initialMD := assembleSnapshotMarkdown(snap, proseBody)
	snap.TokenCount = s.estimateTokens(initialMD)
	snap.Markdown = assembleSnapshotMarkdown(snap, proseBody)
	sum := sha256.Sum256([]byte(snap.Markdown))
	snap.ContentSHA256 = hex.EncodeToString(sum[:])

	return snap, nil
}

func assembleSnapshotMarkdown(snap Snapshot, proseBody string) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "uri: %s\n", strconv.Quote(snap.URI))
	if snap.ParentURI != "" {
		fmt.Fprintf(&b, "parent_uri: %s\n", strconv.Quote(snap.ParentURI))
	}
	fmt.Fprintf(&b, "source: %s\n", strconv.Quote(snap.SourceURL))
	fmt.Fprintf(&b, "title: %s\n", strconv.Quote(snap.Title))
	if len(snap.Authors) > 0 {
		fmt.Fprintf(&b, "authors: %s\n", strconv.Quote(strings.Join(snap.Authors, "; ")))
	}
	if snap.RevisionID != "" {
		fmt.Fprintf(&b, "revision_id: %s\n", strconv.Quote(snap.RevisionID))
	}
	if !snap.AccessedAt.IsZero() {
		fmt.Fprintf(&b, "accessed_at: %s\n", strconv.Quote(snap.AccessedAt.UTC().Format(time.RFC3339)))
	}
	if snap.License != "" {
		fmt.Fprintf(&b, "license: %s\n", strconv.Quote(snap.License))
	}
	if snap.TokenCount > 0 {
		fmt.Fprintf(&b, "tokens: %d\n", snap.TokenCount)
	}
	if len(snap.Topics) > 0 {
		b.WriteString("tags:\n")
		for _, topic := range snap.Topics {
			fmt.Fprintf(&b, "  - %s\n", strconv.Quote(topic))
		}
	}
	if len(snap.Links) > 0 {
		b.WriteString("links:\n")
		for _, link := range snap.Links {
			fmt.Fprintf(&b, "  - %s\n", strconv.Quote(link))
		}
	}
	if len(snap.Sections) > 0 {
		b.WriteString("sections:\n")
		for _, sec := range snap.Sections {
			fmt.Fprintf(&b, "  - { id: %s, heading: %s, tokens: %d }\n",
				strconv.Quote(sec.ID), strconv.Quote(sec.Heading), sec.Tokens)
		}
	}
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(proseBody))
	b.WriteString("\n")
	return b.String()
}

func stripLeadingYAMLFrontmatter(md string) string {
	norm := strings.ReplaceAll(md, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return strings.TrimSpace(norm)
	}
	rest := norm[4:]
	if idx := strings.Index(rest, "\n---\n"); idx != -1 {
		return strings.TrimSpace(rest[idx+5:])
	}
	return strings.TrimSpace(norm)
}

func suggestWorkbenchPath(scheme string, canonicalURI string, title string) string {
	u, err := url.Parse(canonicalURI)
	frag := ""
	if err == nil {
		frag, _ = url.PathUnescape(u.Fragment)
		frag = sanitizePathSlug(frag, false)
	}

	switch scheme {
	case "wiki":
		lang := "en"
		rawSlug := title
		if err == nil {
			if h := sanitizePathSlug(u.Host, false); h != "" {
				lang = h
			}
			p := strings.TrimPrefix(u.Path, "/")
			for _, ext := range []string{".md", ".xml", ".html"} {
				if strings.HasSuffix(strings.ToLower(p), ext) {
					p = p[:len(p)-len(ext)]
					break
				}
			}
			if p != "" {
				rawSlug = p
			}
		}
		cleanSlug := sanitizeWikiFilename(rawSlug)
		if frag != "" {
			return path.Join("references", "wiki", lang, cleanSlug+"--"+frag+".md")
		}
		return path.Join("references", "wiki", lang, cleanSlug+".md")

	case "gutenberg":
		idPart := "book"
		if err == nil && u.Host != "" {
			h := u.Host
			for _, ext := range []string{".md", ".xml", ".html"} {
				if strings.HasSuffix(strings.ToLower(h), ext) {
					h = h[:len(h)-len(ext)]
					break
				}
			}
			idPart = sanitizePathSlug(h, true)
		}
		titleSlug := sanitizePathSlug(title, true)
		if len(titleSlug) > 36 {
			titleSlug = strings.Trim(titleSlug[:36], "-")
		}
		folder := idPart
		if titleSlug != "" && titleSlug != idPart {
			folder = idPart + "-" + titleSlug
		}
		if frag != "" {
			return path.Join("references", "gutenberg", folder, frag+".md")
		}
		return path.Join("references", "gutenberg", folder+".md")

	default:
		slug := sanitizePathSlug(title, true)
		if slug == "" {
			slug = "snapshot"
		}
		return path.Join("references", slug+".md")
	}
}

func sanitizeWikiFilename(raw string) string {
	decoded, err := url.PathUnescape(raw)
	if err == nil {
		raw = decoded
	}
	raw = strings.ReplaceAll(strings.TrimSpace(raw), " ", "_")
	var b strings.Builder
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	clean := strings.Trim(b.String(), "_-")
	if clean == "" {
		return "Article"
	}
	return clean
}

func sanitizePathSlug(raw string, lowercase bool) string {
	s := strings.TrimSpace(raw)
	if lowercase {
		s = strings.ToLower(s)
	}
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}