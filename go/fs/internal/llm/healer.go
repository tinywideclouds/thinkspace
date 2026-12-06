package llm

import (
	"log/slog"
	"regexp"
	"strings"
)

var jsonEscapeTokenRegex = regexp.MustCompile(`\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}|(.))`)

// ResponseHealer defines middleware to correct known model hallucination or syntax errors.
type ResponseHealer interface {
	Heal(raw string) (string, bool)
}

// CompositeHealer chains multiple heuristics together.
type CompositeHealer []ResponseHealer

func (ch CompositeHealer) Heal(raw string) (string, bool) {
	current := raw
	anyModified := false

	for _, healer := range ch {
		if healer == nil {
			continue
		}
		healed, modified := healer.Heal(current)
		if modified {
			current = healed
			anyModified = true
		}
	}

	return current, anyModified
}

// extractBalancedJSONObject scans s from startIdx (which must point to '{') and returns
// the balanced JSON object slice, ignoring '{' and '}' characters inside quoted JSON strings.
func extractBalancedJSONObject(s string, startIdx int) (string, bool) {
	if startIdx < 0 || startIdx >= len(s) || s[startIdx] != '{' {
		return "", false
	}

	depth := 0
	inString := false
	escaped := false

	for i := startIdx; i < len(s); i++ {
		ch := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}

		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return strings.TrimSpace(s[startIdx : i+1]), true
			}
		}
	}

	return "", false
}

// MarkdownBlockExtractor strips outer markdown code fences (```json ... ```) while preserving
// inner triple-backticks that appear inside JSON string values (such as Markdown or Go raw strings).
type MarkdownBlockExtractor struct{}

func (h *MarkdownBlockExtractor) Heal(raw string) (string, bool) {
	openIdx := strings.Index(raw, "```")
	if openIdx == -1 {
		return raw, false
	}

	afterOpen := raw[openIdx+3:]
	lineEnd := strings.IndexByte(afterOpen, '\n')
	var body string
	if lineEnd != -1 {
		langTag := strings.TrimSpace(afterOpen[:lineEnd])
		// Only treat the first line as a fence info string if it looks like a language identifier
		if !strings.ContainsAny(langTag, "{}\":") {
			body = afterOpen[lineEnd+1:]
		} else {
			body = afterOpen
		}
	} else {
		body = afterOpen
	}

	closeIdx := strings.LastIndex(body, "```")
	if closeIdx == -1 {
		return raw, false
	}

	extracted := strings.TrimSpace(body[:closeIdx])
	if extracted == "" {
		return raw, false
	}
	return extracted, true
}

var anchoredKeyRegex = regexp.MustCompile(`\{\s*"(thought|patches|digests|goal|packages)"\s*:`)

// JSONBoundaryExtractor locates the outermost balanced JSON object in raw, anchoring preferentially
// to known schema root keys while respecting string literals and escaped quotes.
type JSONBoundaryExtractor struct{}

func (h *JSONBoundaryExtractor) Heal(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		if balanced, ok := extractBalancedJSONObject(trimmed, 0); ok && len(balanced) == len(trimmed) {
			return raw, false
		}
	}

	if loc := anchoredKeyRegex.FindStringIndex(raw); loc != nil {
		if balanced, ok := extractBalancedJSONObject(raw, loc[0]); ok {
			return balanced, true
		}
	}

	if firstBrace := strings.IndexByte(raw, '{'); firstBrace != -1 {
		if balanced, ok := extractBalancedJSONObject(raw, firstBrace); ok {
			return balanced, true
		}
	}

	return raw, false
}

// GoEscapeSanitizer fixes invalid JSON escapes commonly hallucinated inside Go code strings (e.g., `\)` or `\ `)
// while preserving valid escapes such as `\\`, `\n`, `\t`, `\"`, and `\uXXXX`.
type GoEscapeSanitizer struct{}

func (h *GoEscapeSanitizer) Heal(raw string) (string, bool) {
	modified := false
	sanitized := jsonEscapeTokenRegex.ReplaceAllStringFunc(raw, func(match string) string {
		if len(match) == 6 || strings.ContainsRune(`"\/bfnrt`, rune(match[1])) {
			return match
		}
		modified = true
		return match[1:]
	})

	return sanitized, modified
}

// DefaultJSONHealer returns the standard model-agnostic JSON response healing pipeline.
func DefaultJSONHealer() ResponseHealer {
	return CompositeHealer{
		&MarkdownBlockExtractor{},
		&JSONBoundaryExtractor{},
		&GoEscapeSanitizer{},
	}
}

// GetHealerForModel composes the JSON response healing pipeline for a configured model.
func GetHealerForModel(modelName string) ResponseHealer {
	if strings.TrimSpace(modelName) == "" {
		slog.Warn("GetHealerForModel called with empty model name; falling back to default JSON healer")
	}
	return DefaultJSONHealer()
}
