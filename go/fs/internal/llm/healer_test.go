package llm_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/llm"
)

func TestCompositeHealer_TestData(t *testing.T) {
	healer := llm.GetHealerForModel("gemini-4-hydrogen")
	if healer == nil {
		t.Fatalf("Expected a configured composite healer, got nil")
	}

	matchPath := filepath.Join("testdata", "healers", "gemini", "*_raw.txt")
	files, err := filepath.Glob(matchPath)
	if err != nil {
		t.Fatalf("Failed to glob testdata: %v", err)
	}

	if len(files) == 0 {
		t.Skip("No testdata found. Create files in internal/llm/testdata/healers/gemini/ to run.")
	}

	for _, rawFile := range files {
		baseName := strings.TrimSuffix(filepath.Base(rawFile), "_raw.txt")
		t.Run(baseName, func(t *testing.T) {
			expectedFile := filepath.Join(filepath.Dir(rawFile), baseName+"_expected.json")

			rawBytes, err := os.ReadFile(rawFile)
			if err != nil {
				t.Fatalf("Failed to read raw file: %v", err)
			}

			expectedBytes, err := os.ReadFile(expectedFile)
			if err != nil {
				t.Fatalf("Failed to read expected file: %v", err)
			}

			rawStr := string(rawBytes)
			expectedStr := strings.TrimSpace(string(expectedBytes))

			healedStr, modified := healer.Heal(rawStr)

			if strings.TrimSpace(rawStr) != expectedStr && !modified {
				t.Errorf("Expected healer to flag as modified, but it returned false")
			}

			if healedStr != expectedStr {
				t.Errorf("Healer output mismatch.\nExpected:\n%s\nGot:\n%s", expectedStr, healedStr)
			}
		})
	}
}

func TestCompositeHealer_ModelAgnosticAndBackslashSpace(t *testing.T) {
	models := []string{"gemini-4-hydrogen", "gemini-3.8-flash", "custom-model-v1", ""}
	raw := "```json\n{\"thought\":\"Fixing spacing\",\"patches\":[{\"file\":\"src/main.go\",\"action\":\"full_replace\",\"code\":\"package main\\n// comment\\ with backslash space\"}]}\n```"

	for _, model := range models {
		t.Run("model_"+model, func(t *testing.T) {
			healer := llm.GetHealerForModel(model)
			if healer == nil {
				t.Fatalf("expected non-nil healer for model %q", model)
			}

			healed, modified := healer.Heal(raw)
			if !modified {
				t.Errorf("expected healer to sanitize markdown fences and backslash-space escape")
			}

			var parsed map[string]any
			if err := json.Unmarshal([]byte(healed), &parsed); err != nil {
				t.Fatalf("expected healed JSON to unmarshal cleanly, got error: %v\nhealed:\n%s", err, healed)
			}
		})
	}
}

func TestCompositeHealer_PreservesInnerTripleBackticksInBothFencedAndUnfencedJSON(t *testing.T) {
	healer := llm.DefaultJSONHealer()

	// Case 1: Outer ```json fence + inner ```go fence inside JSON string + unbalanced '{' inside string + trailing {note}
	fencedRaw := "Here is the patch:\n```json\n" +
		`{"thought":"Update README","patches":[{"file":"docs/guide.md","action":"full_replace","code":"# Guide\n` + "```go\\nfunc demo() {\\n```" + `\nliteral brace: {"}]}` +
		"\n```\nHope that helps {let me know}!"

	healed, modified := healer.Heal(fencedRaw)
	if !modified {
		t.Fatalf("expected healer to strip outer fences and trailing prose")
	}

	var parsed struct {
		Thought string `json:"thought"`
		Patches []struct {
			File string `json:"file"`
			Code string `json:"code"`
		} `json:"patches"`
	}
	if err := json.Unmarshal([]byte(healed), &parsed); err != nil {
		t.Fatalf("expected healed fenced JSON with inner backticks to unmarshal cleanly, got: %v\nhealed:\n%s", err, healed)
	}
	if len(parsed.Patches) != 1 || !strings.Contains(parsed.Patches[0].Code, "```go") || !strings.Contains(parsed.Patches[0].Code, "literal brace: {") {
		t.Errorf("inner code string was corrupted during fenced healing: %+v", parsed.Patches)
	}

	// Case 2 (Regression): Pure UNFENCED JSON containing inner ```go ... ``` inside "code"
	unfencedPureJSON := `{"thought":"Write README without outer fences","patches":[{"file":"README.md","action":"full_replace","code":"# Docs\n` + "```go\\nfunc main() {}\\n```" + `\nDone."}]}`
	healedUnfenced, modUnfenced := healer.Heal(unfencedPureJSON)
	if modUnfenced || healedUnfenced != unfencedPureJSON {
		t.Fatalf("expected pure valid unfenced JSON with inner backticks NOT to be mutilated!\nmodified=%v\ngot:\n%s", modUnfenced, healedUnfenced)
	}

	// Case 3: Stray leading prose + unfenced JSON containing inner ```go ... ```
	proseThenUnfenced := "Sure, applying README update:\n" + unfencedPureJSON + "\nAll set."
	healedFromProse, modProse := healer.Heal(proseThenUnfenced)
	if !modProse {
		t.Fatalf("expected leading/trailing prose to be trimmed")
	}
	if err := json.Unmarshal([]byte(healedFromProse), &parsed); err != nil {
		t.Fatalf("expected prose-wrapped unfenced JSON with inner backticks to unmarshal cleanly, got: %v\nhealed:\n%s", err, healedFromProse)
	}
}

func TestCompositeHealer_TrailingProseCodeFenceNonHexUnicodeAndRawMultilineControlChars(t *testing.T) {
	healer := llm.DefaultJSONHealer()

	// Regression: Fenced JSON followed by trailing prose containing a second ```bash ... ``` fence,
	// non-hex \users escape, and raw newline/tab inside string literal.
	rawWithSecondFence := "```json\n" +
		"{\"thought\":\"Path C:\\users\\tim\nline two\tindented\",\"patches\":[]}\n" +
		"```\n" +
		"Run verification:\n```bash\ngo test ./...\n```\n"

	healed, modified := healer.Heal(rawWithSecondFence)
	if !modified {
		t.Fatalf("expected healer to report modified=true")
	}

	var parsed struct {
		Thought string `json:"thought"`
		Patches []any  `json:"patches"`
	}
	if err := json.Unmarshal([]byte(healed), &parsed); err != nil {
		t.Fatalf("expected healed JSON to unmarshal cleanly, got error: %v\nhealed:\n%s", err, healed)
	}
	if !strings.Contains(parsed.Thought, "users") {
		t.Errorf("expected non-hex \\users escape to preserve 'u' character, got %q", parsed.Thought)
	}
	if !strings.Contains(parsed.Thought, "line two\tindented") {
		t.Errorf("expected raw newline/tab inside string literal to be escaped into valid JSON, got %q", parsed.Thought)
	}
}

func TestGoEscapeSanitizer_PreservesValidEscapedBackslashes(t *testing.T) {
	sanitizer := &llm.GoEscapeSanitizer{}

	validJSON := `{"pattern":"\\)","unicode":"\u0041","newline":"\n"}`
	healed, modified := sanitizer.Heal(validJSON)
	if modified {
		t.Errorf("expected valid escaped backslash JSON not to be modified, got: %s", healed)
	}
	if healed != validJSON {
		t.Errorf("expected %q, got %q", validJSON, healed)
	}
}
