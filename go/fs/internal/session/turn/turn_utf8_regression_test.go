package turn_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestTurnExecutor_MultiByteUTF8TruncationPreservesValidRunes(t *testing.T) {
	ctx := context.Background()
	_, wsService, _ := setupExecutorTest(t, "intake", "test-utf8-truncation")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-utf8-truncation",
		ProjectID: "intake",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := wsService.InitializeChat(ctx, address); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	// 4-byte cuneiform signs (𒀭 U+1202D, 𒍠 U+12360) placed across byte offsets 115..122 and 278..284
	// previously split a 4-byte UTF-8 sequence in half when byte-sliced at [:117] and [:280].
	cuneiformThought := strings.Repeat("𒀭𒉀𒍠𒊩", 45)
	cuneiformErrMsg := "upstream stream abort: " + strings.Repeat("𒀭𒌓𒋤𒁺", 90)

	scripted := &teScriptedStreamClient{
		fn: func(_ context.Context, yield func(llm.StreamChunk, error) bool) {
			if !yield(llm.StreamChunk{Thought: cuneiformThought}, nil) {
				return
			}
			if !yield(llm.StreamChunk{Text: "Partial Hurrian response before error."}, nil) {
				return
			}
			yield(llm.StreamChunk{}, errors.New(cuneiformErrMsg))
		},
	}

	executor := turn.NewTurnExecutor(nil, scripted, wsService)
	emitter := &teTestEmitter{}
	ui := &teTestUI{}
	respID := uuid.NewV7()

	_, err := executor.Execute(
		ctx,
		address,
		respID,
		uuid.Nil(),
		thinkstate.ModelSpec{Name: "gemini-4-neon"},
		true,
		&teTestThinkSpace{},
		cognition.ThinkBundle{},
		tools.NewRegistry(),
		ui,
		ui,
		emitter,
	)
	if err == nil {
		t.Fatalf("expected scripted stream error")
	}

	var thoughtSummary string
	for _, ev := range emitter.events {
		if ev.Type == "thought" {
			thoughtSummary = ev.Summary
			if !utf8.ValidString(ev.Summary) || !utf8.ValidString(ev.Message) {
				t.Fatalf("invalid UTF-8 produced in thought telemetry summary: %q", ev.Summary)
			}
		}
	}
	if thoughtSummary == "" || !strings.HasSuffix(thoughtSummary, "...") {
		t.Errorf("expected truncated valid UTF-8 thought summary ending in '...', got %q", thoughtSummary)
	}

	nodes, getErr := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
	if getErr != nil || len(nodes) != 1 {
		t.Fatalf("expected persisted partial response node, got %d (err=%v)", len(nodes), getErr)
	}
	streamErrMeta := nodes[0].Metadata["stream_error"]
	if !utf8.ValidString(streamErrMeta) || !strings.HasSuffix(streamErrMeta, "…") {
		t.Errorf("expected valid UTF-8 truncated stream_error metadata ending in '…', got %q", streamErrMeta)
	}
}
