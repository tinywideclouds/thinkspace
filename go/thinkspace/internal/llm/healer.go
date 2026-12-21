package llm

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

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
// inner triple-backticks that appear inside unfenced or fenced JSON string values, and ignoring
// unrelated trailing code blocks in post-JSON prose.
type MarkdownBlockExtractor struct{}

func (h *MarkdownBlockExtractor) Heal(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	// If the response already begins directly with a balanced JSON object (unfenced pure JSON),
	// any triple-backticks inside it belong to JSON string values and MUST NOT be stripped!
	if strings.HasPrefix(trimmed, "{") {
		if balanced, ok := extractBalancedJSONObject(trimmed, 0); ok && len(balanced) == len(trimmed) {
			return raw, false
		}
	}

	openIdx := strings.Index(raw, "```")
	if openIdx == -1 {
		return raw, false
	}
	// If a known schema root object starts BEFORE the first ``` fence, the ``` is inside a JSON string value.
	if loc := anchoredKeyRegex.FindStringIndex(raw); loc != nil && loc[0] < openIdx {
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

	// Prefer closing the fence immediately after the balanced root JSON object inside body
	// so trailing prose with additional ```bash ... ``` examples cannot swallow the close fence.
	trimmedBody := strings.TrimLeft(body, " \t\r\n")
	if strings.HasPrefix(trimmedBody, "{") {
		leadingWS := len(body) - len(trimmedBody)
		if balanced, ok := extractBalancedJSONObject(body, leadingWS); ok {
			afterObj := body[leadingWS+len(balanced):]
			if nextFence := strings.Index(afterObj, "```"); nextFence != -1 && strings.TrimSpace(afterObj[:nextFence]) == "" {
				return balanced, true
			}
		}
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

var anchoredKeyRegex = regexp.MustCompile(`\{\s*"(thought|patches|adopt_files|digests|goal|packages)"\s*:`)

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

func isHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func hasRawControlInString(raw string) bool {
	inString := false
	escaped := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if !inString {
			if ch == '"' {
				inString = true
			}
			continue
		}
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
			continue
		}
		if ch < 0x20 {
			return true
		}
	}
	return false
}

// GoEscapeSanitizer fixes invalid JSON escapes commonly hallucinated inside Go/Markdown string literals
// (e.g., `\)` or `\ ` or `\users`) AND escapes raw unescaped control characters (`\n`, `\r`, `\t`) inside
// JSON strings while strictly tracking string boundaries and preserving valid escapes (`\\`, `\n`, `\uXXXX`).
type GoEscapeSanitizer struct{}

func (h *GoEscapeSanitizer) Heal(raw string) (string, bool) {
	if !strings.Contains(raw, `\`) && !hasRawControlInString(raw) {
		return raw, false
	}

	var b strings.Builder
	b.Grow(len(raw) + 16)
	inString := false
	modified := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if !inString {
			if ch == '"' {
				inString = true
			}
			b.WriteByte(ch)
			continue
		}

		if ch == '"' {
			inString = false
			b.WriteByte(ch)
			continue
		}

		if ch != '\\' {
			if ch < 0x20 {
				modified = true
				switch ch {
				case '\n':
					b.WriteString(`\n`)
				case '\r':
					b.WriteString(`\r`)
				case '\t':
					b.WriteString(`\t`)
				default:
					fmt.Fprintf(&b, `\u%04x`, ch)
				}
				continue
			}
			b.WriteByte(ch)
			continue
		}

		// Trailing lone backslash before EOF inside unclosed string
		if i+1 >= len(raw) {
			b.WriteByte(ch)
			continue
		}

		next := raw[i+1]
		switch next {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			b.WriteByte('\\')
			b.WriteByte(next)
			i++
		case 'u':
			if i+5 < len(raw) &&
				isHexByte(raw[i+2]) &&
				isHexByte(raw[i+3]) &&
				isHexByte(raw[i+4]) &&
				isHexByte(raw[i+5]) {
				b.WriteString(raw[i : i+6])
				i += 5
			} else {
				// Invalid \u escape (e.g. "\users") -> drop stray backslash and preserve 'u'
				modified = true
				b.WriteByte('u')
				i++
			}
		default:
			// Invalid escape such as `\)` or `\ ` -> drop stray backslash, emit target char
			modified = true
			b.WriteByte(next)
			i++
		}
	}

	if !modified {
		return raw, false
	}
	return b.String(), true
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
