package llm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestLoggingModelClient_WritesTempFileWithSourcesInTurnToolsAndLogsOnlyPointer(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	debugDir := t.TempDir()

	inner := &MockModelClient{
		Responses: []llm.StreamChunk{
			{Text: "chunk-1"},
			{Text: "chunk-2"},
		},
	}

	client := llm.NewLoggingModelClient(logger, debugDir, inner)

	bundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{
			Persona:               "Architect persona secret payload",
			FormattingConstraints: "Strict JSON",
		},
		Mapbook: cognition.Mapbook{
			Maps: map[string]string{
				"Structural": "src/main.go",
				"Conceptual": "Domain boundaries",
			},
		},
		Trajectory: cognition.Trajectory{
			LongTermMemory: []string{"Pinned invariant"},
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "user", Content: "Previous prompt"},
				{Role: "model", Content: "Previous response"},
			},
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: "Current instruction",
			},
			InTurnEvents: []cognition.TrajectoryEvent{
				{
					Role: "model",
					ToolCall: &cognition.ToolCallRecord{
						ID:               "call-1",
						Name:             "inspect_workspace",
						Args:             map[string]any{"paths": []string{"docs"}},
						ThoughtSignature: []byte("sig-bytes"),
					},
				},
				{
					Role: "user",
					ToolResponse: &cognition.ToolResponseRecord{
						ID:     "call-1",
						Name:   "inspect_workspace",
						Output: "Found docs/hittites/",
					},
				},
			},
		},
		Workbench: []cognition.WorkbenchItem{
			{Path: "src/main.go", Content: "package main\nfunc main() {}", TokenCount: 7},
		},
		ContextSources: []cognition.ContextSource{
			{
				Kind:         "wikipedia",
				Title:        "Hurrian songs",
				URL:          "[https://en.wikipedia.org/wiki/Hurrian_songs](https://en.wikipedia.org/wiki/Hurrian_songs)",
				RetrievalURL: "[https://en.wikipedia.org/wiki/Hurrian_songs](https://en.wikipedia.org/wiki/Hurrian_songs)",
			},
		},
		ActiveTags: []string{"golang", "http"},
	}

	spec := thinkstate.ModelSpec{
		Intention: "simple_chat",
		Family:    "gemini",
		Name:      "gemini-4-neon",
		Thinking:  "low",
	}

	var received []string
	for chunk, err := range client.GenerateContentStream(context.Background(), spec, bundle, tools.NewRegistry(), thinkstate.Config{}) {
		if err != nil {
			t.Fatalf("unexpected stream error: %v", err)
		}
		received = append(received, chunk.Text)
	}

	if len(received) != 2 || received[0] != "chunk-1" || received[1] != "chunk-2" {
		t.Fatalf("expected chunks [chunk-1 chunk-2], got %v", received)
	}

	rawLog := logBuf.String()
	if strings.Contains(rawLog, "Architect persona secret payload") || strings.Contains(rawLog, "func main() {}") {
		t.Fatalf("expected slog output to contain only a file pointer, not full context payload: %s", rawLog)
	}

	var entry map[string]any
	if err := json.Unmarshal([]byte(rawLog), &entry); err != nil {
		t.Fatalf("failed decoding structured log entry %q: %v", rawLog, err)
	}

	if entry["msg"] != "Recorded LLM request context" {
		t.Errorf("expected log message 'Recorded LLM request context', got %v", entry["msg"])
	}
	if entry["in_turn_events"] != float64(2) || entry["context_sources"] != float64(1) {
		t.Errorf("expected in_turn_events=2 and context_sources=1 in log entry, got %+v", entry)
	}

	filePath, ok := entry["file"].(string)
	if !ok || filePath == "" {
		t.Fatalf("expected non-empty temp file path in log entry, got %v", entry["file"])
	}

	fileBytes, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("failed reading recorded LLM temp file %s: %v", filePath, err)
	}
	recorded := string(fileBytes)

	for _, want := range []string{
		"- **Family:** `gemini`",
		"- **Model:** `gemini-4-neon`",
		"- **Intention:** `simple_chat`",
		"- **Thinking:** `low`",
		"Architect persona secret payload",
		"Strict JSON",
		"Pinned invariant",
		"Previous prompt",
		"Previous response",
		"src/main.go",
		"Hurrian songs",
		"Current instruction",
		"FunctionCall `inspect_workspace`, id=`call-1`, sig_bytes=9",
		"FunctionResponse `inspect_workspace`, id=`call-1`",
		"Found docs/hittites/",
	} {
		if !strings.Contains(recorded, want) {
			t.Errorf("expected recorded temp file to contain %q, got:\n%s", want, recorded)
		}
	}

	conceptualIdx := strings.Index(recorded, "### Layer: `Conceptual`")
	structuralIdx := strings.Index(recorded, "### Layer: `Structural`")
	if conceptualIdx == -1 || structuralIdx == -1 || conceptualIdx > structuralIdx {
		t.Errorf("expected sorted mapbook layers (Conceptual before Structural) in temp file")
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

func TestLoggingModelClient_DefaultTempDirPruningAndErrorPropagation(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	expectedErr := errors.New("upstream rate limit")
	inner := &MockModelClient{Err: expectedErr}
	client := llm.NewLoggingModelClient(logger, "", inner)

	spec := thinkstate.ModelSpec{Family: "gemini", Name: "gemini/4:hydrogen", Thinking: "medium"}
	var gotErr error
	for _, err := range client.GenerateContentStream(context.Background(), spec, cognition.ThinkBundle{}, nil, thinkstate.Config{}) {
		gotErr = err
	}
	if !errors.Is(gotErr, expectedErr) {
		t.Fatalf("expected propagated error %v, got %v", expectedErr, gotErr)
	}

	var entry map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &entry); err != nil {
		t.Fatalf("failed decoding structured log entry: %v", err)
	}
	if filePath, ok := entry["file"].(string); ok && filePath != "" {
		t.Cleanup(func() { _ = os.Remove(filePath) })
		if _, statErr := os.Stat(filePath); statErr != nil {
			t.Errorf("expected default temp file %s to exist: %v", filePath, statErr)
		}
	} else {
		t.Errorf("expected default temp file path to be logged")
	}

	pruneDir := t.TempDir()
	pruneClient := llm.NewLoggingModelClient(logger, pruneDir, &MockModelClient{})
	for i := 0; i < 55; i++ {
		for range pruneClient.GenerateContentStream(context.Background(), spec, cognition.ThinkBundle{}, nil, thinkstate.Config{}) {
		}
	}
	dirEntries, _ := os.ReadDir(pruneDir)
	if len(dirEntries) > 50 {
		t.Errorf("expected pruneOldMarkdownFiles to cap directory at 50 files, got %d", len(dirEntries))
	}

	nilClient := llm.NewLoggingModelClient(nil, "", nil)
	var nilErr error
	for _, err := range nilClient.GenerateContentStream(context.Background(), spec, cognition.ThinkBundle{}, nil, thinkstate.Config{}) {
		nilErr = err
	}
	if nilErr == nil {
		t.Fatalf("expected error when inner ModelClient is nil")
	}
}
