package index

import (
	"bytes"
	"path"
	"strings"
)

const maxExtractScanBytes = 32 * 1024 // Scan first 32 KiB per file for frontmatter, headings, and symbols

// ExtractedMetadata holds human-readable metadata parsed from a text/markdown/code file.
type ExtractedMetadata struct {
	Title    string
	Overview string
	Tags     []string
	Headings []string
	IsBinary bool
}

// ExtractMetadata parses optional YAML frontmatter, Markdown H1/H2 headings, or code declarations.
func ExtractMetadata(relPath string, raw []byte) ExtractedMetadata {
	sample := raw
	if len(sample) > maxExtractScanBytes {
		sample = sample[:maxExtractScanBytes]
	}
	if bytes.IndexByte(sample, 0) != -1 {
		return ExtractedMetadata{IsBinary: true}
	}

	text := strings.ReplaceAll(string(sample), "\r\n", "\n")
	var meta ExtractedMetadata

	body := text
	if fm, rest, ok := cutYAMLFrontmatter(text); ok {
		parseSimpleYAMLFrontmatter(fm, &meta)
		body = rest
	}

	ext := strings.ToLower(path.Ext(relPath))
	isMarkdown := ext == ".md" || ext == ".mdx" || ext == ".markdown" || ext == ".txt"

	if isMarkdown {
		extractMarkdownHeadingsAndLead(body, &meta)
	} else {
		extractCodeSymbols(body, &meta)
	}

	if strings.TrimSpace(meta.Title) == "" {
		meta.Title = humanizeBaseFilename(relPath)
	}
	return meta
}

func cutYAMLFrontmatter(text string) (frontmatter string, rest string, ok bool) {
	if !strings.HasPrefix(text, "---\n") {
		return "", text, false
	}
	afterOpen := text[4:]
	endIdx := strings.Index(afterOpen, "\n---\n")
	if endIdx == -1 {
		if strings.HasSuffix(afterOpen, "\n---") {
			return afterOpen[:len(afterOpen)-4], "", true
		}
		return "", text, false
	}
	return afterOpen[:endIdx], afterOpen[endIdx+5:], true
}

func parseSimpleYAMLFrontmatter(fm string, out *ExtractedMetadata) {
	lines := strings.Split(fm, "\n")
	inTagsList := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if inTagsList {
			if strings.HasPrefix(trimmed, "- ") && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "-")) {
				if tag := unquoteYAMLValue(strings.TrimPrefix(trimmed, "- ")); tag != "" {
					out.Tags = appendUniqueFold(out.Tags, tag)
				}
				continue
			}
			inTagsList = false
		}

		key, val, hasColon := strings.Cut(line, ":")
		if !hasColon {
			continue
		}
		normKey := strings.ToLower(strings.TrimSpace(key))
		cleanVal := strings.TrimSpace(val)

		switch normKey {
		case "title":
			if v := unquoteYAMLValue(cleanVal); v != "" {
				out.Title = v
			}
		case "overview", "description", "summary":
			if v := unquoteYAMLValue(cleanVal); v != "" && out.Overview == "" {
				out.Overview = v
			}
		case "tags", "keywords":
			if cleanVal == "" {
				inTagsList = true
				continue
			}
			for _, t := range parseInlineYAMLList(cleanVal) {
				out.Tags = appendUniqueFold(out.Tags, t)
			}
		}
	}
}

func parseInlineYAMLList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	if strings.TrimSpace(trimmed) == "" {
		return nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := unquoteYAMLValue(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func unquoteYAMLValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			s = s[1 : len(s)-1]
		}
	}
	s = strings.ReplaceAll(s, `\"`, `"`)
	return strings.TrimSpace(s)
}

func extractMarkdownHeadingsAndLead(body string, out *ExtractedMetadata) {
	inFence := false
	var firstParagraph string

	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" {
			continue
		}

		if strings.HasPrefix(trimmed, "# ") {
			h1 := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if h1 != "" {
				if out.Title == "" {
					out.Title = h1
				} else {
					out.Headings = appendUniqueFold(out.Headings, h1)
				}
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			if h2 := strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")); h2 != "" && len(out.Headings) < 12 {
				out.Headings = appendUniqueFold(out.Headings, h2)
			}
			continue
		}
		if strings.HasPrefix(trimmed, "### ") {
			if h3 := strings.TrimSpace(strings.TrimPrefix(trimmed, "### ")); h3 != "" && len(out.Headings) < 12 {
				out.Headings = appendUniqueFold(out.Headings, h3)
			}
			continue
		}

		if firstParagraph == "" &&
			!strings.HasPrefix(trimmed, "#") &&
			!strings.HasPrefix(trimmed, "|") &&
			!strings.HasPrefix(trimmed, ">") &&
			!strings.HasPrefix(trimmed, "- ") &&
			!strings.HasPrefix(trimmed, "* ") {
			firstParagraph = truncateRunes(trimmed, 160)
		}
	}

	if out.Overview == "" && firstParagraph != "" {
		out.Overview = firstParagraph
	}
}

func extractCodeSymbols(body string, out *ExtractedMetadata) {
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		for _, prefix := range []string{
			"package ",
			"type ",
			"func ",
			"export class ",
			"export interface ",
			"export function ",
			"export type ",
			"message ",
			"enum ",
		} {
			if strings.HasPrefix(trimmed, prefix) && len(out.Headings) < 12 {
				rest := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
				sym := extractLeadingIdentifier(rest)
				if sym != "" {
					out.Headings = appendUniqueFold(out.Headings, sym)
				}
				break
			}
		}
	}
}

func extractLeadingIdentifier(s string) string {
	if strings.HasPrefix(s, "(") {
		if closeIdx := strings.IndexByte(s, ')'); closeIdx != -1 {
			s = strings.TrimSpace(s[closeIdx+1:])
		}
	}
	end := 0
	for end < len(s) {
		ch := s[end]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			end++
			continue
		}
		break
	}
	return s[:end]
}

func humanizeBaseFilename(relPath string) string {
	clean := path.Clean(strings.ReplaceAll(relPath, "\\", "/"))
	base := path.Base(clean)
	if base == "." || base == "/" {
		return relPath
	}
	return base
}

func appendUniqueFold(list []string, candidate string) []string {
	clean := strings.TrimSpace(candidate)
	if clean == "" {
		return list
	}
	for _, existing := range list {
		if strings.EqualFold(existing, clean) {
			return list
		}
	}
	return append(list, clean)
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}
