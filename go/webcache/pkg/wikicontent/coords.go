package wikicontent

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/tinywideclouds.com/webcache/pkg/content"
)

var validLangRe = regexp.MustCompile(`^[a-z]{2,12}(?:-[a-z0-9]{2,12})?$`)

// Coordinate identifies a Wikipedia article, optional section, and optional URI-implied format.
type Coordinate struct {
	Lang    string
	Slug    string
	Section string
	Format  content.DeliveryFormat // Populated when URI ends in .md, .xml, or .html
}

func (c Coordinate) CacheKey() string {
	return c.Lang + ":" + c.Slug
}

func (c Coordinate) URI(format content.DeliveryFormat) string {
	eff := format
	if eff == "" {
		eff = c.Format
	}
	if eff == "" {
		eff = content.FormatMarkdown
	}
	base := fmt.Sprintf("wiki://%s/%s%s", c.Lang, c.Slug, eff.Extension())
	if c.Section != "" {
		return base + "#" + c.Section
	}
	return base
}

func ParseCoordinate(raw string) (Coordinate, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Coordinate{}, fmt.Errorf("wikicontent: empty coordinate")
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return Coordinate{}, fmt.Errorf("wikicontent: invalid URI %q: %w", raw, err)
	}

	var lang, rawSlug string
	var impliedFmt content.DeliveryFormat

	switch strings.ToLower(u.Scheme) {
	case "wiki":
		lang = strings.ToLower(u.Host)
		rawSlug = strings.TrimPrefix(u.Path, "/")
		lowerPath := strings.ToLower(rawSlug)
		switch {
		case strings.HasSuffix(lowerPath, ".md"):
			impliedFmt = content.FormatMarkdown
			rawSlug = rawSlug[:len(rawSlug)-3]
		case strings.HasSuffix(lowerPath, ".xml"):
			impliedFmt = content.FormatXML
			rawSlug = rawSlug[:len(rawSlug)-4]
		case strings.HasSuffix(lowerPath, ".html"):
			impliedFmt = content.FormatHTML
			rawSlug = rawSlug[:len(rawSlug)-5]
		}
	case "http", "https":
		hostParts := strings.Split(strings.ToLower(u.Hostname()), ".")
		if len(hostParts) < 3 || hostParts[len(hostParts)-2] != "wikipedia" || hostParts[len(hostParts)-1] != "org" {
			return Coordinate{}, fmt.Errorf("wikicontent: unsupported wikipedia host %q", u.Hostname())
		}
		lang = hostParts[0]
		if len(hostParts) == 4 && hostParts[1] == "m" {
			lang = hostParts[0]
		}
		if !strings.HasPrefix(u.Path, "/wiki/") {
			return Coordinate{}, fmt.Errorf("wikicontent: expected /wiki/<Title> path, got %q", u.Path)
		}
		rawSlug = strings.TrimPrefix(u.Path, "/wiki/")
	default:
		return Coordinate{}, fmt.Errorf("wikicontent: unsupported scheme %q (expected wiki:// or https://)", u.Scheme)
	}

	if !validLangRe.MatchString(lang) {
		return Coordinate{}, fmt.Errorf("wikicontent: invalid language code %q", lang)
	}
	decodedSlug, err := url.PathUnescape(rawSlug)
	if err != nil {
		decodedSlug = rawSlug
	}
	slug := strings.TrimSpace(strings.ReplaceAll(decodedSlug, " ", "_"))
	if slug == "" {
		return Coordinate{}, fmt.Errorf("wikicontent: missing article title in %q", raw)
	}

	section, _ := url.PathUnescape(u.Fragment)
	return Coordinate{
		Lang:    lang,
		Slug:    slug,
		Section: strings.TrimSpace(section),
		Format:  impliedFmt,
	}, nil
}
