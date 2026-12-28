package text

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	startMarkerRe = regexp.MustCompile(`(?im)^\*{3}\s*START OF (?:THE|THIS) PROJECT GUTENBERG EBOOK[^\n]*\*{3}\s*$`)
	endMarkerRe   = regexp.MustCompile(`(?im)^\*{3}\s*END OF (?:THE|THIS) PROJECT GUTENBERG EBOOK[^\n]*\*{3}\s*$`)

	// Matches numbered/Roman/ordinal headings like:
	// "CHAPTER I", "Chapter 1.", "Letter 4", "BOOK THE FIRST", "VOLUME II.", "Stave I: Marley's Ghost", "ACT II. SCENE 1."
	numberedHeadingRe = regexp.MustCompile(
		`(?i)^(?:CHAPTER|BOOK|PART|VOLUME|VOL\.|ACT|SCENE|LETTER|CANTO|STAVE|SECTION|LECTURE|ESSAY|STORY|TALE)\s+` +
			`(?:THE\s+)?` +
			`(?:[0-9]{1,3}|[IVXLCDM]{1,9}|ONE|TWO|THREE|FOUR|FIVE|SIX|SEVEN|EIGHT|NINE|TEN|ELEVEN|TWELVE|` +
			`FIRST|SECOND|THIRD|FOURTH|FIFTH|SIXTH|SEVENTH|EIGHTH|NINTH|TENTH|ELEVENTH|TWELFTH)` +
			`(?:[.:—\-\s][^\n]{0,80})?$`,
	)

	// Matches standalone structural divisions when they appear on their own short line.
	namedHeadingRe = regexp.MustCompile(
		`(?i)^(?:PROLOGUE|EPILOGUE|INTRODUCTION|PREFACE|FOREWORD|AFTERWORD|CONCLUSION|APPENDIX(?:\s+[A-Z0-9]+)?)\.?\s*$`,
	)

	tocHeaderRe  = regexp.MustCompile(`(?i)^(?:CONTENTS|TABLE OF CONTENTS)\.?\s*$`)
	multiBlankRe = regexp.MustCompile(`\n{3,}`)
)

const minProseBytesAfterHeading = 90

type Section struct {
	ID      string `json:"id"`
	Heading string `json:"heading"`
	Body    string `json:"body"`
	Bytes   int    `json:"bytes"`
}

// StripBoilerplate normalizes line endings, removes UTF-8 BOM, and trims Project Gutenberg
// header/footer license blocks when standard *** START/END *** markers are present.
func StripBoilerplate(raw string) string {
	s := strings.TrimPrefix(raw, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	if loc := startMarkerRe.FindStringIndex(s); loc != nil {
		s = s[loc[1]:]
	}
	if loc := endMarkerRe.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}

	return multiBlankRe.ReplaceAllString(strings.TrimSpace(s), "\n\n")
}

func isHeadingLine(trimmed string) bool {
	if trimmed == "" || len(trimmed) > 96 {
		return false
	}
	// Reject TOC lines ending with dot-leaders and page numbers (e.g. "Chapter I ...... 12")
	if strings.Contains(trimmed, "...") {
		return false
	}
	return numberedHeadingRe.MatchString(trimmed) || namedHeadingRe.MatchString(trimmed)
}

// SplitSections divides a cleaned Gutenberg text into logical sections, skipping inline
// ASCII Tables of Contents and disambiguating repeated chapter numbers across volumes/books.
// Falls back to paragraph-aligned ~12 KiB parts when fewer than 2 real headings exist.
func SplitSections(cleanText string) []Section {
	if strings.TrimSpace(cleanText) == "" {
		return nil
	}

	lines := strings.Split(cleanText, "\n")

	type rawBlock struct {
		heading   string
		proseText string
		fullLines []string
	}

	var blocks []rawBlock
	cur := rawBlock{heading: ""}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Heading lines must be preceded by start-of-text or a blank line in plain-text editions.
		prevBlank := i == 0 || strings.TrimSpace(lines[i-1]) == ""
		if prevBlank && isHeadingLine(trimmed) {
			blocks = append(blocks, cur)
			cur = rawBlock{
				heading:   trimmed,
				fullLines: []string{trimmed},
			}
			continue
		}

		cur.fullLines = append(cur.fullLines, line)
		if trimmed != "" && !tocHeaderRe.MatchString(trimmed) {
			if cur.proseText != "" {
				cur.proseText += "\n"
			}
			cur.proseText += trimmed
		}
	}
	blocks = append(blocks, cur)

	// Filter out inline TOC heading stubs (heading blocks with < minProseBytesAfterHeading of body prose,
	// unless a parent container like "BOOK ONE" immediately precedes "Chapter I" with 0 prose of its own
	// AND is NOT repeated later in the book).
	headingCounts := make(map[string]int, len(blocks))
	for _, b := range blocks {
		if b.heading != "" {
			headingCounts[normalizeHeadingKey(b.heading)]++
		}
	}

	var realSections []Section
	var frontmatterLines []string
	seenSlugs := make(map[string]int)
	realHeadingCount := 0

	for idx, b := range blocks {
		body := strings.TrimSpace(strings.Join(b.fullLines, "\n"))
		if body == "" {
			continue
		}

		if b.heading == "" {
			frontmatterLines = append(frontmatterLines, body)
			continue
		}

		proseLen := len(strings.TrimSpace(b.proseText))
		isDuplicateHeading := headingCounts[normalizeHeadingKey(b.heading)] > 1
		isContainerBeforeChapter := proseLen == 0 &&
			!isDuplicateHeading &&
			idx+1 < len(blocks) &&
			len(strings.TrimSpace(blocks[idx+1].proseText)) >= minProseBytesAfterHeading

		// Inline TOC entry: short/empty prose before the next heading, especially when the heading appears again in the body.
		if proseLen < minProseBytesAfterHeading && !isContainerBeforeChapter {
			if len(realSections) == 0 {
				frontmatterLines = append(frontmatterLines, body)
			} else {
				// Fold tiny sub-header into the next or current section rather than emitting a 1-line stub.
				last := &realSections[len(realSections)-1]
				last.Body = strings.TrimSpace(last.Body + "\n\n" + body)
				last.Bytes = len(last.Body)
			}
			continue
		}

		if len(frontmatterLines) > 0 && len(realSections) == 0 {
			fmBody := strings.TrimSpace(strings.Join(frontmatterLines, "\n\n"))
			if len(fmBody) >= minProseBytesAfterHeading {
				realSections = append(realSections, Section{
					ID:      "frontmatter",
					Heading: "Frontmatter",
					Body:    fmBody,
					Bytes:   len(fmBody),
				})
			}
			frontmatterLines = nil
		}

		realHeadingCount++
		baseSlug := slugifyHeading(b.heading, realHeadingCount)
		seenSlugs[baseSlug]++
		uniqueSlug := baseSlug
		if seenSlugs[baseSlug] > 1 {
			uniqueSlug = fmt.Sprintf("%s-%d", baseSlug, seenSlugs[baseSlug])
		}

		realSections = append(realSections, Section{
			ID:      uniqueSlug,
			Heading: b.heading,
			Body:    body,
			Bytes:   len(body),
		})
	}

	if realHeadingCount >= 2 {
		return realSections
	}
	return chunkByParagraphs(cleanText, 12*1024)
}

func normalizeHeadingKey(h string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.Trim(h, ".:;-— "))), " ")
}

func chunkByParagraphs(cleanText string, targetBytes int) []Section {
	paras := strings.Split(cleanText, "\n\n")
	var out []Section
	var buf strings.Builder
	part := 1

	flush := func() {
		body := strings.TrimSpace(buf.String())
		if body == "" {
			return
		}
		out = append(out, Section{
			ID:      fmt.Sprintf("part-%d", part),
			Heading: fmt.Sprintf("Part %d", part),
			Body:    body,
			Bytes:   len(body),
		})
		part++
		buf.Reset()
	}

	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if buf.Len() > 0 && buf.Len()+len(p)+2 > targetBytes {
			flush()
		}
		if buf.Len() > 0 {
			buf.WriteString("\n\n")
		}
		buf.WriteString(p)
	}
	flush()
	return out
}

func slugifyHeading(heading string, idx int) string {
	lower := strings.ToLower(heading)
	var b strings.Builder
	lastDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	if slug == "" {
		return fmt.Sprintf("section-%d", idx)
	}
	return slug
}