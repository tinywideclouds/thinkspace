package content

import (
	"context"
	"fmt"
	"strings"
)

type DeliveryFormat string

const (
	FormatMarkdown DeliveryFormat = "markdown"
	FormatXML      DeliveryFormat = "xml"
	FormatHTML     DeliveryFormat = "html"
)

func (f DeliveryFormat) Extension() string {
	switch f {
	case FormatXML:
		return ".xml"
	case FormatHTML:
		return ".html"
	default:
		return ".md"
	}
}

func (f DeliveryFormat) ContentType() string {
	switch f {
	case FormatXML:
		return "application/xml; charset=utf-8"
	case FormatHTML:
		return "text/html; charset=utf-8"
	default:
		return "text/markdown; charset=utf-8"
	}
}

func ParseFormat(raw string) (DeliveryFormat, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "md", "markdown":
		return FormatMarkdown, nil
	case "xml":
		return FormatXML, nil
	case "html", "htm":
		return FormatHTML, nil
	default:
		return "", fmt.Errorf("content: unsupported delivery format %q (expected markdown, xml, or html)", raw)
	}
}

type FetchOptions struct {
	Format  DeliveryFormat
	Section string // Optional section ID or heading filter; empty = all sections
}

type Section struct {
	ID      string `json:"id"`
	Heading string `json:"heading"`
	Level   int    `json:"level"` // 0 = Lead, 2 = h2, 3 = h3
	Body    string `json:"body"`  // Formatted in Document.Format
	Bytes   int    `json:"bytes"`
}

type Document struct {
	URI         string         `json:"uri"`       // Canonical scheme URI, e.g. "wiki://en/Hurrian_songs.md"
	SourceURL   string         `json:"sourceUrl"` // Real external URL, e.g. "https://en.wikipedia.org/wiki/Hurrian_songs"
	RevisionID  string         `json:"revisionId,omitempty"`
	License     string         `json:"license,omitempty"`
	Title       string         `json:"title"`
	Format      DeliveryFormat `json:"format"`
	ContentType string         `json:"contentType"`
	Sections    []Section      `json:"sections"`
	Body        string         `json:"body"` // Complete rendered document in Format
	TotalBytes  int            `json:"totalBytes"`
}

// Source is implemented by every content provider in webcache (wikicontent, future rfccontent, etc.).
type Source interface {
	Scheme() string
	Match(rawURI string) (canonicalURI string, ok bool)
	Fetch(ctx context.Context, uri string, opts FetchOptions) (Document, error)
}
