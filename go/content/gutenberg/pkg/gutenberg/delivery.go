package gutenberg

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/tinywideclouds.com/content/gutenberg/internal/text"
	"github.com/tinywideclouds.com/webcache/pkg/content"
)

const LicensePublicDomain = "Public Domain (Project Gutenberg)"

// CachedBook is the format-neutral normalized text and section structure stored in lookupcache.
type CachedBook struct {
	ID           int            `json:"id"`
	Title        string         `json:"title"`
	Authors      []string       `json:"authors,omitempty"`
	Languages    []string       `json:"languages,omitempty"`
	Subjects     []string       `json:"subjects,omitempty"`
	Bookshelves  []string       `json:"bookshelves,omitempty"`
	Issued       string         `json:"issued,omitempty"`
	CanonicalURL string         `json:"canonicalUrl"`
	ResolvedURL  string         `json:"resolvedUrl,omitempty"`
	MirrorName   string         `json:"mirrorName,omitempty"`
	Sections     []text.Section `json:"sections"`
	TotalBytes   int            `json:"totalBytes"`
}

func (cb CachedBook) Topics() []string {
	seen := make(map[string]struct{}, len(cb.Subjects)+len(cb.Bookshelves))
	var out []string
	for _, list := range [][]string{cb.Subjects, cb.Bookshelves} {
		for _, item := range list {
			clean := strings.TrimSpace(item)
			if clean == "" {
				continue
			}
			key := strings.ToLower(clean)
			if _, exists := seen[key]; !exists {
				seen[key] = struct{}{}
				out = append(out, clean)
			}
		}
	}
	return out
}

// Deliver projects a CachedBook (or requested section) into a content.Document in Markdown, XML, or HTML.
func Deliver(coord Coordinate, book CachedBook, fetchedAt time.Time, opts content.FetchOptions) (content.Document, error) {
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

	effCoord := coord
	effCoord.Format = format
	if s := strings.TrimSpace(opts.Section); s != "" {
		effCoord.Section = s
	}

	targetSection := strings.TrimSpace(effCoord.Section)
	selected, err := selectBookSections(book.Sections, targetSection)
	if err != nil {
		return content.Document{}, err
	}

	deliveredSections := make([]content.Section, 0, len(selected))
	totalBytes := 0
	for _, sec := range selected {
		formattedBody := formatTextSection(sec, format)
		deliveredSections = append(deliveredSections, content.Section{
			ID:      sec.ID,
			Heading: sec.Heading,
			Level:   2,
			Body:    formattedBody,
			Bytes:   len(formattedBody),
		})
		totalBytes += len(formattedBody)
	}

	sourceURL := book.CanonicalURL
	if sourceURL == "" {
		sourceURL = fmt.Sprintf("https://www.gutenberg.org/ebooks/%d", book.ID)
	}

	var parentURI string
	if targetSection != "" {
		parentCoord := effCoord
		parentCoord.Section = ""
		parentURI = parentCoord.URI(format)
	}

	uri := effCoord.URI(format)
	fullBody := assembleBookDocument(uri, sourceURL, book, format, deliveredSections)

	return content.Document{
		URI:         uri,
		ParentURI:   parentURI,
		SourceURL:   sourceURL,
		FetchedAt:   fetchedAt,
		License:     LicensePublicDomain,
		Title:       book.Title,
		Authors:     book.Authors,
		Languages:   book.Languages,
		Topics:      book.Topics(),
		Format:      format,
		ContentType: format.ContentType(),
		Sections:    deliveredSections,
		Body:        fullBody,
		TotalBytes:  totalBytes,
	}, nil
}

func selectBookSections(all []text.Section, target string) ([]text.Section, error) {
	if target == "" {
		return all, nil
	}
	norm := normalizeSectionToken(target)
	for _, sec := range all {
		if normalizeSectionToken(sec.ID) == norm || normalizeSectionToken(sec.Heading) == norm {
			return []text.Section{sec}, nil
		}
	}
	available := make([]string, 0, min(len(all), 12))
	for i := 0; i < len(all) && i < 12; i++ {
		available = append(available, all[i].ID)
	}
	suffix := ""
	if len(all) > 12 {
		suffix = ", ..."
	}
	return nil, fmt.Errorf("gutenberg: section %q not found (available: %s%s)", target, strings.Join(available, ", "), suffix)
}

func formatTextSection(sec text.Section, format content.DeliveryFormat) string {
	body := strings.TrimSpace(sec.Body)
	if !strings.HasPrefix(strings.ToUpper(body), strings.ToUpper(sec.Heading)) {
		body = "## " + sec.Heading + "\n\n" + body
	} else {
		firstNL := strings.IndexByte(body, '\n')
		if firstNL == -1 {
			body = "## " + body
		} else {
			body = "## " + strings.TrimSpace(body[:firstNL]) + "\n\n" + strings.TrimSpace(body[firstNL+1:])
		}
	}
	return formatRawBody(body, format)
}

func formatRawBody(markdownText string, format content.DeliveryFormat) string {
	switch format {
	case content.FormatXML:
		var buf bytes.Buffer
		_ = xml.EscapeText(&buf, []byte(markdownText))
		return buf.String()
	case content.FormatHTML:
		var b strings.Builder
		for para := range strings.SplitSeq(markdownText, "\n\n") {
			trimmed := strings.TrimSpace(para)
			if trimmed == "" {
				continue
			}
			if strings.HasPrefix(trimmed, "## ") {
				fmt.Fprintf(&b, "<h2>%s</h2>\n", html.EscapeString(strings.TrimPrefix(trimmed, "## ")))
			} else {
				fmt.Fprintf(&b, "<p>%s</p>\n", html.EscapeString(trimmed))
			}
		}
		return strings.TrimSpace(b.String())
	default:
		return markdownText
	}
}

func assembleBookDocument(
	uri string,
	sourceURL string,
	book CachedBook,
	format content.DeliveryFormat,
	sections []content.Section,
) string {
	switch format {
	case content.FormatXML:
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
		fmt.Fprintf(&b, `<document uri=%q source=%q title=%q authors=%q license=%q>`+"\n",
			uri, sourceURL, book.Title, strings.Join(book.Authors, "; "), LicensePublicDomain)
		for _, sec := range sections {
			fmt.Fprintf(&b, "  <section id=%q heading=%q level=\"%d\">\n%s\n  </section>\n",
				sec.ID, sec.Heading, sec.Level, sec.Body)
		}
		b.WriteString("</document>\n")
		return b.String()

	case content.FormatHTML:
		var b strings.Builder
		b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n")
		fmt.Fprintf(&b, "<title>%s</title>\n", html.EscapeString(book.Title))
		fmt.Fprintf(&b, "<link rel=\"canonical\" href=%q>\n", sourceURL)
		fmt.Fprintf(&b, "<meta name=\"license\" content=%q>\n</head>\n<body>\n", LicensePublicDomain)
		fmt.Fprintf(&b, "<article data-uri=%q>\n<h1>%s</h1>\n", uri, html.EscapeString(book.Title))
		for _, sec := range sections {
			fmt.Fprintf(&b, "<section id=%q>\n%s\n</section>\n", sec.ID, sec.Body)
		}
		b.WriteString("</article>\n</body>\n</html>\n")
		return b.String()

	default:
		var b strings.Builder
		fmt.Fprintf(&b, "---\nsource: %s\ntitle: %q\n", sourceURL, book.Title)
		if len(book.Authors) > 0 {
			fmt.Fprintf(&b, "authors: %q\n", strings.Join(book.Authors, "; "))
		}
		if len(book.Languages) > 0 {
			fmt.Fprintf(&b, "language: %q\n", strings.Join(book.Languages, ", "))
		}
		fmt.Fprintf(&b, "license: %s\n---\n\n", LicensePublicDomain)
		fmt.Fprintf(&b, "# %s\n\n", book.Title)
		for _, sec := range sections {
			b.WriteString(sec.Body)
			b.WriteString("\n\n")
		}
		return strings.TrimSpace(b.String()) + "\n"
	}
}

func normalizeSectionToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	return s
}