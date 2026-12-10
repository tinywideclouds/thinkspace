package llm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"log/slog"
	"os"
	"strings"
	"testing"

	"google.golang.org/genai"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/llm/gemini"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestHealer_TrailingProseCodeFenceNonHexUnicodeAndRawMultilineControlChars(t *testing.T) {
	healer := llm.DefaultJSONHealer()

	// 1. Fenced JSON followed by trailing prose containing a second ```bash ... ``` fence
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

func TestLoggingModelClient_DynamicBacktickFencePreventsBrokenMarkdown(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	debugDir := t.TempDir()

	client := llm.NewLoggingModelClient(logger, debugDir, &MockModelClient{})
	bundle := cognition.ThinkBundle{
		Workbench: []cognition.WorkbenchItem{{
			Path:    "docs/fences.md",
			Content: "Nested 4-backtick block:\n````markdown\nhello\n````",
		}},
	}

	for range client.GenerateContentStream(context.Background(), thinkstate.ModelSpec{Name: "gemini-4-neon"}, bundle, nil, thinkstate.Config{}) {
	}

	var entry map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal log entry failed: %v", err)
	}
	raw, err := os.ReadFile(entry["file"].(string))
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if !strings.Contains(string(raw), "`````\nNested 4-backtick block:") {
		t.Errorf("expected 5-backtick outer fence when file content contains 4-backtick fence, got:\n%s", string(raw))
	}
}

func TestGeminiAdapter_LeadingModelWorkingMemoryPrependsUserAnchorAndSurfacesMalformedFunctionCall(t *testing.T) {
	ctx := context.Background()

	var capturedHistory []*genai.Content
	adapter := gemini.NewAdapterWithStreamFunc(
		gemini.Config{},
		func(_ context.Context, _ string, history []*genai.Content, _ *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
			capturedHistory = history
			return func(yield func(*genai.GenerateContentResponse, error) bool) {
				yield(&genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						FinishReason: genai.FinishReasonMalformedFunctionCall,
						Content:      &genai.Content{Role: "model"},
					}},
				}, nil)
			}
		},
		nil,
	)

	// WorkingMemory starts with Role="model" (e.g. after DigestionHorizon splits mid-pair) and LongTermMemory is empty
	bundle := cognition.ThinkBundle{
		Trajectory: cognition.Trajectory{
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "model", Content: "Prior assistant reply after horizon"},
			},
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: "Follow-up question",
			},
		},
	}

	var gotErr error
	for _, err := range adapter.GenerateContentStream(ctx, thinkstate.ModelSpec{Name: "gemini-4-carbon"}, bundle, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			gotErr = err
		}
	}

	if len(capturedHistory) == 0 || capturedHistory[0].Role != "user" {
		t.Fatalf("expected compiled Gemini history to ALWAYS start with Role='user', got %+v", capturedHistory)
	}
	for i := 1; i < len(capturedHistory); i++ {
		if capturedHistory[i].Role == capturedHistory[i-1].Role {
			t.Errorf("role alternation violated at [%d]: %q", i, capturedHistory[i].Role)
		}
	}
	if gotErr == nil || !strings.Contains(gotErr.Error(), "MALFORMED_FUNCTION_CALL") {
		t.Errorf("expected MALFORMED_FUNCTION_CALL with empty output to surface error, got: %v", gotErr)
	}
}
