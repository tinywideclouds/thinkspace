package gutenberg

import (
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/tinywideclouds.com/webcache/pkg/content"
)

// Coordinate identifies a Project Gutenberg book, optional section/directive fragment
// (e.g. "chapter-i", "toc", "full"), and optional URI-implied delivery format.
type Coordinate struct {
	ID      int
	Section string
	Format  content.DeliveryFormat
}

func (c Coordinate) CacheKey() string {
	return strconv.Itoa(c.ID)
}

func (c Coordinate) URI(format content.DeliveryFormat) string {
	eff := format
	if eff == "" {
		eff = c.Format
	}
	if eff == "" {
		eff = content.FormatMarkdown
	}
	base := fmt.Sprintf("gutenberg://%d%s", c.ID, eff.Extension())
	if c.Section != "" {
		return base + "#" + c.Section
	}
	return base
}

func ParseCoordinate(raw string) (Coordinate, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Coordinate{}, fmt.Errorf("gutenberg: empty coordinate")
	}

	// Fast path for bare IDs ("1342" or "pg1342") without a URI scheme.
	if !strings.Contains(trimmed, "://") {
		base, frag, _ := strings.Cut(trimmed, "#")
		base, impliedFmt := stripFormatExt(base)
		id, err := ParseID(base)
		if err != nil {
			return Coordinate{}, err
		}
		return Coordinate{
			ID:      id,
			Section: strings.TrimSpace(frag),
			Format:  impliedFmt,
		}, nil
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return Coordinate{}, fmt.Errorf("gutenberg: invalid URI %q: %w", raw, err)
	}

	var id int
	var impliedFmt content.DeliveryFormat

	switch strings.ToLower(u.Scheme) {
	case "gutenberg":
		rawTarget := u.Host
		if p := strings.TrimPrefix(u.Path, "/"); p != "" {
			if rawTarget != "" {
				rawTarget = rawTarget + "/" + p
			} else {
				rawTarget = p
			}
		}
		rawTarget, impliedFmt = stripFormatExt(rawTarget)
		parsedID, parseErr := ParseID(rawTarget)
		if parseErr != nil {
			return Coordinate{}, parseErr
		}
		id = parsedID

	case "http", "https":
		host := strings.ToLower(u.Hostname())
		if host != "gutenberg.org" && !strings.HasSuffix(host, ".gutenberg.org") {
			return Coordinate{}, fmt.Errorf("gutenberg: unsupported host %q", u.Hostname())
		}
		parsedID, parseErr := extractIDFromWebPath(u.Path)
		if parseErr != nil {
			return Coordinate{}, parseErr
		}
		id = parsedID

	default:
		return Coordinate{}, fmt.Errorf("gutenberg: unsupported scheme %q", u.Scheme)
	}

	section, _ := url.PathUnescape(u.Fragment)
	return Coordinate{
		ID:      id,
		Section: strings.TrimSpace(section),
		Format:  impliedFmt,
	}, nil
}

func stripFormatExt(s string) (string, content.DeliveryFormat) {
	lower := strings.ToLower(s)
	switch {
	case strings.HasSuffix(lower, ".md"):
		return s[:len(s)-3], content.FormatMarkdown
	case strings.HasSuffix(lower, ".xml"):
		return s[:len(s)-4], content.FormatXML
	case strings.HasSuffix(lower, ".html"):
		return s[:len(s)-5], content.FormatHTML
	default:
		return s, ""
	}
}

func extractIDFromWebPath(rawPath string) (int, error) {
	clean := strings.Trim(path.Clean(rawPath), "/")
	parts := strings.Split(clean, "/")
	if len(parts) >= 2 && (parts[0] == "ebooks" || parts[0] == "etext") {
		return ParseID(parts[1])
	}
	if len(parts) >= 3 && parts[0] == "cache" && parts[1] == "epub" {
		return ParseID(parts[2])
	}
	if len(parts) >= 2 && parts[0] == "files" {
		last := parts[len(parts)-1]
		if base, _, hasDot := strings.Cut(last, "."); hasDot {
			base, _, _ = strings.Cut(base, "-")
			if id, err := ParseID(base); err == nil {
				return id, nil
			}
		}
		return ParseID(parts[len(parts)-1])
	}
	return 0, fmt.Errorf("gutenberg: unrecognized URL path %q", rawPath)
}