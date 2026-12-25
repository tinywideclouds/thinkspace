package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

type teInteractiveFallbackUI struct {
	teTestUI
	decisions    []gate.ModelFallbackDecision
	capturedReqs []gate.ModelFallbackRequest
}

func (ui *teInteractiveFallbackUI) ResolveModelFallback(req gate.ModelFallbackRequest) gate.ModelFallbackDecision {
	ui.capturedReqs = append(ui.capturedReqs, req)
	if len(ui.decisions) == 0 {
		return gate.ModelFallbackDecision{Action: gate.ModelFallbackCancel}
	}
	next := ui.decisions[0]
	ui.decisions = ui.decisions[1:]
	return next
}

type teStubInspector struct {
	reply string
}

func (s teStubInspector) InspectWorkspace(context.Context, *thinkgraph.ChatAddress, string, string, []string, telemetry.Emitter) (string, error) {
	return s.reply, nil
}

func TestTurnExecutor_NilModelClientGuard(t *testing.T) {
	nilClientExec := turn.NewTurnExecutor(nil, nil, nil)
	if _, err := nilClientExec.Execute(context.Background(), nil, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{}, false, nil, cognition.ThinkBundle{}, nil, nil, nil, nil); err == nil {
		t.Errorf("expected error when TurnExecutor modelClient is nil")
	}
}

func TestTurnExecutor_SlidingIdleWatchdogAndUserCancelBothPersistPartialProse(t *testing.T) {
	ctx := context.Background()
	_, wsService, _ := setupExecutorTest(t, "intake", "test-liveness")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-liveness",
		ProjectID: "intake",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := wsService.InitializeChat(ctx, address); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	scripted := &teScriptedStreamClient{
		fn: func(streamCtx context.Context, yield func(llm.StreamChunk, error) bool) {
			for i := 0; i < 3; i++ {
				time.Sleep(450 * time.Millisecond)
				if streamCtx.Err() != nil {
					yield(llm.StreamChunk{}, streamCtx.Err())
					return
				}
				if !yield(llm.StreamChunk{Thought: "**Verifying Hurrian intervals**"}, nil) {
					return
				}
			}
			if !yield(llm.StreamChunk{Text: "Hurrian Hymn No. 6 was played on a 9-stringed sammûm lyre."}, nil) {
				return
			}
			<-streamCtx.Done()
			yield(llm.StreamChunk{}, streamCtx.Err())
		},
	}

	executor := turn.NewTurnExecutor(nil, scripted, wsService)
	space := &teTestThinkSpace{
		customTimeouts: &thinkstate.TimeoutsConfig{
			TurnSeconds: 10,
			IdleSeconds: 1,
		},
	}

	respID := uuid.NewV7()
	ui := &teTestUI{}
	_, err := executor.Execute(ctx, address, respID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-carbon"}, true, space, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, &teTestEmitter{})
	if err == nil || !strings.Contains(err.Error(), "stalled with no chunks") {
		t.Fatalf("expected idle stall error after trailing silence, got: %v", err)
	}

	nodes, getErr := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
	if getErr != nil || len(nodes) != 1 {
		t.Fatalf("expected streamed prose persisted on timeout, got nodes=%d err=%v", len(nodes), getErr)
	}
	if !strings.Contains(nodes[0].Content, "9-stringed sammûm lyre") ||
		nodes[0].Metadata["stream_interrupted"] != "true" ||
		!strings.Contains(nodes[0].Metadata["stream_error"], "stalled with no chunks") {
		t.Errorf("unexpected persisted partial node on timeout: %+v", nodes[0])
	}

	cancelCtx, cancelTurn := context.WithCancel(ctx)
	cancelClient := &teScriptedStreamClient{
		fn: func(streamCtx context.Context, yield func(llm.StreamChunk, error) bool) {
			if !yield(llm.StreamChunk{Text: "Partial text before user clicked Stop."}, nil) {
				return
			}
			cancelTurn()
			<-streamCtx.Done()
			yield(llm.StreamChunk{}, streamCtx.Err())
		},
	}
	cancelExec := turn.NewTurnExecutor(nil, cancelClient, wsService)
	cancelRespID := uuid.NewV7()
	_, cancelErr := cancelExec.Execute(cancelCtx, address, cancelRespID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-carbon"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), &teTestUI{}, &teTestUI{}, nil)
	if !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected context.Canceled error, got: %v", cancelErr)
	}

	cancelNodes, getCancelErr := wsService.Graph().GetNodes(ctx, address, []string{cancelRespID.String()})
	if getCancelErr != nil || len(cancelNodes) != 1 {
		t.Fatalf("expected cancelled partial prose to be saved, got nodes=%d err=%v", len(cancelNodes), getCancelErr)
	}
	if cancelNodes[0].Content != "Partial text before user clicked Stop." ||
		cancelNodes[0].Metadata["stream_interrupted"] != "true" ||
		cancelNodes[0].Metadata["stream_error"] != "Stopped by user before completion." {
		t.Errorf("unexpected persisted node after user cancel: %+v", cancelNodes[0])
	}
}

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

	// Regression: 4-byte cuneiform signs across byte offsets 117 and 280 must truncate on rune boundaries.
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

	if _, err := executor.Execute(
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
	); err == nil {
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

func TestTurnExecutor_Execute_UsesExplicitTargetModelSpec(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, _, client := setupExecutorTest(t, "golang", "test-model")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-model",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{{Text: "Worker output"}}

	ui := &teTestUI{}
	wantSpec := thinkstate.ModelSpec{
		Intention: "code_generation",
		Family:    "gemini",
		Name:      "gemini-4-helium",
		Thinking:  "medium",
	}
	_, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), wantSpec, false, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, &teTestEmitter{})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if client.capturedSpec != wantSpec {
		t.Errorf("expected TurnExecutor to dispatch %+v, got %+v", wantSpec, client.capturedSpec)
	}
}

func TestTurnExecutor_PersistsURLSourcesAndCitationSpansOnModelNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "intake", "test-wiki-grounding")
	responseID := uuid.NewV7()
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-wiki-grounding",
		ProjectID: "intake",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	wikiURL := "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh"
	client.responses = []llm.StreamChunk{{
		Text: "Gilgamesh was the king of Uruk.",
		URLSources: []llm.URLSourceStatus{{
			URL:    wikiURL,
			Status: "URL_RETRIEVAL_STATUS_SUCCESS",
		}},
		Citations: []llm.CitationSpan{{
			StartIndex: 0,
			EndIndex:   31,
			URL:        wikiURL,
		}},
	}}

	bundle := cognition.ThinkBundle{
		ContextSources: []cognition.ContextSource{{
			Kind:         "wikipedia",
			Title:        "Epic of Gilgamesh",
			URL:          wikiURL,
			RetrievalURL: wikiURL,
		}},
	}

	ui := &teTestUI{}
	_, err := executor.Execute(ctx, address, responseID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-neon"}, true, &teTestThinkSpace{}, bundle, tools.NewRegistry(), ui, ui, nil)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	nodes, err := wsService.Graph().GetNodes(ctx, address, []string{responseID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}

	var savedSources []llm.URLSourceStatus
	if err := json.Unmarshal([]byte(nodes[0].Metadata["url_sources"]), &savedSources); err != nil {
		t.Fatalf("unmarshal url_sources metadata failed: %v", err)
	}
	if len(savedSources) != 1 || savedSources[0].Title != "Epic of Gilgamesh" || savedSources[0].Status != "URL_RETRIEVAL_STATUS_SUCCESS" {
		t.Errorf("expected attached title merged onto retrieved url_sources, got %+v", savedSources)
	}

	var savedCitations []llm.CitationSpan
	if err := json.Unmarshal([]byte(nodes[0].Metadata["citations"]), &savedCitations); err != nil {
		t.Fatalf("unmarshal citations metadata failed: %v", err)
	}
	if len(savedCitations) != 1 || savedCitations[0].EndIndex != 31 || savedCitations[0].Title != "Epic of Gilgamesh" {
		t.Errorf("unexpected persisted citations metadata: %+v", savedCitations)
	}
}

func TestTurnExecutor_StreamsThoughtsToTelemetryWithoutPersistingToResponse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-thoughts")
	responseID := uuid.NewV7()
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-thoughts",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{
		{Thought: "**Checking package boundaries**\nReviewing interfaces."},
		{Text: "Clean response."},
	}

	ui := &teTestUI{}
	emitter := &teTestEmitter{}
	_, err := executor.Execute(ctx, address, responseID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-carbon"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, emitter)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	foundThought := false
	for _, ev := range emitter.events {
		if ev.Type == "thought" && strings.Contains(ev.Message, "Checking package boundaries") {
			foundThought = true
		}
	}
	if !foundThought {
		t.Errorf("expected thought telemetry event in emitter, got %+v", emitter.events)
	}
	if len(ui.chunks) != 1 || ui.chunks[0].text != "Clean response." || ui.chunks[0].address != address {
		t.Errorf("expected only addressed answer text streamed to UI chunks, got %+v", ui.chunks)
	}

	timeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil || len(timeline) != 1 || timeline[0].Content != "Clean response." {
		t.Errorf("expected persisted model node to exclude thoughts, got %+v (err=%v)", timeline, err)
	}
}

func TestTurnExecutor_Execute_StandardResponse_StreamsChunksAndFinalDurableNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-thread")
	responseID := uuid.NewV7()
	parentID := uuid.NewV7()

	address := &thinkgraph.ChatAddress{
		ChatID:    "test-thread",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "aside-0195",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixAside),
		},
	}

	client.responses = []llm.StreamChunk{
		{Text: "Hello "},
		{Text: "world"},
	}

	ui := &teTestUI{}
	emitter := &teTestEmitter{}

	signal, err := executor.Execute(ctx, address, responseID, parentID, thinkstate.ModelSpec{Name: "test-manager"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, emitter)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if _, ok := signal.(*signals.SignalTerminal); !ok {
		t.Errorf("Expected SignalTerminal for standard response, got %T", signal)
	}

	if len(ui.chunks) != 2 || ui.chunks[0].text != "Hello " || ui.chunks[1].text != "world" {
		t.Fatalf("Expected 2 live text chunks ('Hello ', 'world'), got %+v", ui.chunks)
	}
	for i, ch := range ui.chunks {
		if ch.address != address || ch.nodeID != responseID {
			t.Errorf("chunk[%d] did not preserve ChatAddress and responseID: %+v", i, ch)
		}
	}
	for _, chName := range emitter.channels {
		if chName != "aside" {
			t.Errorf("expected aside subgraph telemetry to route on 'aside' channel, got %q", chName)
		}
	}

	if len(ui.streamedNodes) != 1 || ui.streamedNodes[0].ID != responseID || ui.streamedNodes[0].Content != "Hello world" {
		t.Fatalf("Unexpected streamed final nodes: %+v", ui.streamedNodes)
	}

	timeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil || len(timeline) == 0 || timeline[len(timeline)-1].ID != responseID {
		t.Errorf("Expected persisted node ID to match responseID (err=%v)", err)
	}
}

func TestTurnExecutor_Execute_RoutesToToolWithoutOrphanShellNode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-thread")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-thread",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	client.responses = []llm.StreamChunk{
		{
			ToolCalls: []llm.ToolCall{{
				Name: "scaffold_thinkstate",
				Args: map[string]any{
					"target_think_state": "concept",
					"reasoning":          "Time to plan",
				},
			}},
		},
	}

	registry := tools.NewRegistry()
	registry.Register(tools.NewScaffoldThinkStateTool([]string{"concept"}))

	ui := &teTestUI{}
	signal, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{Name: "test-manager"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, registry, ui, ui, nil)
	if err != nil {
		t.Fatalf("Expected nil error, got %v", err)
	}

	tr, ok := signal.(*signals.SignalTransition)
	if !ok || tr.TargetThinkState != "concept" {
		t.Fatalf("Expected SignalTransition to concept, got %+v", signal)
	}
	if len(ui.streamedNodes) != 0 {
		t.Errorf("Expected zero streamed UI graph nodes on silent tool yield, got %d", len(ui.streamedNodes))
	}

	timeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil || len(timeline) != 0 {
		t.Errorf("Expected zero persisted nodes on direct tool intercept, got %d (err=%v)", len(timeline), err)
	}
}

func TestTurnExecutor_Execute_InTurnToolFeedbackAndFinalPassStripsReadOnlyScoutTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, _, client := setupExecutorTest(t, "golang", "test-unknown-tool")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-unknown-tool",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	sigBytes := []byte("sig-1")
	client.turns = [][]llm.StreamChunk{
		{{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "inspect_workspace", Args: map[string]any{"question": "Q1"}, ThoughtSignature: sigBytes}}}},
		{{ToolCalls: []llm.ToolCall{{ID: "c2", Name: "inspect_workspace", Args: map[string]any{"question": "Q2"}, ThoughtSignature: sigBytes}}}},
		{{ToolCalls: []llm.ToolCall{{ID: "c3", Name: "inspect_workspace", Args: map[string]any{"question": "Q3"}, ThoughtSignature: sigBytes}}}},
		{{ToolCalls: []llm.ToolCall{{ID: "c4", Name: "inspect_workspace", Args: map[string]any{"question": "Q4"}, ThoughtSignature: sigBytes}}}},
		{{Text: "Synthesized answer on final pass"}},
	}

	reg := tools.NewRegistry()
	reg.Register(tools.NewInspectWorkspaceTool(teStubInspector{reply: "Scout findings"}, []string{"concept"}))
	reg.Register(tools.NewProposeChangeTool())

	ui := &teTestUI{}
	signal, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{Name: "test-manager"}, false, &teTestThinkSpace{}, cognition.ThinkBundle{}, reg, ui, ui, nil)
	if err != nil {
		t.Fatalf("expected clean final synthesis pass rather than iteration crash, got error: %v", err)
	}
	if _, ok := signal.(*signals.SignalTerminal); !ok {
		t.Errorf("expected SignalTerminal, got %T", signal)
	}
	if len(client.capturedHasInsp) != 5 || !client.capturedHasInsp[0] || !client.capturedHasInsp[3] || client.capturedHasInsp[4] {
		t.Errorf("expected inspect_workspace stripped on final iteration, got %v", client.capturedHasInsp)
	}
	if len(client.capturedBundle.Trajectory.WorkingMemory) != 0 {
		t.Errorf("expected pre-catalyst WorkingMemory to stay clean, got %+v", client.capturedBundle.Trajectory.WorkingMemory)
	}
	inTurn := client.capturedBundle.Trajectory.InTurnEvents
	if len(inTurn) != 8 {
		t.Fatalf("expected 8 chronological InTurnEvents (4 tool calls + 4 tool responses), got %d", len(inTurn))
	}
	if inTurn[0].ToolCall == nil || inTurn[0].ToolCall.ID != "c1" || string(inTurn[0].ToolCall.ThoughtSignature) != "sig-1" {
		t.Errorf("expected structured ToolCall with ID and ThoughtSignature, got %+v", inTurn[0])
	}
	if inTurn[1].ToolResponse == nil || inTurn[1].ToolResponse.ID != "c1" {
		t.Errorf("expected structured ToolResponse with matching ID 'c1', got %+v", inTurn[1])
	}
}

func TestTurnExecutor_StampsAssignedTagsAndDowngradesOverlappingParallelProposeChangeToCompetitive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-tags-stamp")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-tags-stamp",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	promptEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Implement Bearer auth")
	promptEv.GraphID = address.GraphID
	if err := wsService.Dispatcher().AppendEvent(ctx, address, promptEv); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	client.responses = []llm.StreamChunk{
		{
			ToolCalls: []llm.ToolCall{{
				Name: "propose_change",
				Args: map[string]any{
					"intention":      "Add Bearer token authentication",
					"assigned_tags":  []any{"auth", "middleware"},
					"context_digest": "Auth context",
					"agent_count":    1,
					"agent_instructions": []any{
						map[string]any{
							"approach":    "middleware",
							"instruction": "Write Bearer middleware",
						},
					},
				},
			}},
		},
	}

	registry := tools.NewRegistry()
	registry.Register(tools.NewProposeChangeTool())

	ui := &teTestUI{}
	sig, err := executor.Execute(ctx, address, uuid.NewV7(), promptEv.ID, thinkstate.ModelSpec{Name: "test-manager"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, registry, ui, ui, nil)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	dispatchSig, ok := sig.(*signals.SignalDispatchFlow)
	if !ok || len(dispatchSig.Tags) != 2 || dispatchSig.Tags[0] != "auth" {
		t.Fatalf("expected SignalDispatchFlow with [auth middleware], got %+v", sig)
	}

	// Regression: 2 parallel propose_change calls targeting the SAME file must downgrade to ExecutionModeCompetitive
	client.callIndex = 0
	client.responses = []llm.StreamChunk{{
		ToolCalls: []llm.ToolCall{
			{
				ID:   "p1",
				Name: "propose_change",
				Args: map[string]any{
					"intention":      "Approach A",
					"assigned_tags":  []any{"server"},
					"context_digest": "ctx",
					"instruction":    "Edit server A",
					"target_files":   []any{"src/server.go"},
				},
			},
			{
				ID:   "p2",
				Name: "propose_change",
				Args: map[string]any{
					"intention":      "Approach B",
					"assigned_tags":  []any{"server"},
					"context_digest": "ctx",
					"instruction":    "Edit server B",
					"target_files":   []any{"src/server.go"},
				},
			},
		},
	}}
	overlapSig, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-carbon"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, registry, ui, ui, nil)
	if err != nil {
		t.Fatalf("Execute(parallel propose_change) failed: %v", err)
	}
	overlapDisp, ok := overlapSig.(*signals.SignalDispatchFlow)
	if !ok || len(overlapDisp.Tasks) != 2 || overlapDisp.ExecutionMode != flows.ExecutionModeCompetitive {
		t.Errorf("expected 2 overlapping parallel propose_change calls to resolve to ExecutionModeCompetitive, got %+v", overlapSig)
	}
}

type fallbackMockClient struct {
	failModel     string
	seenSpecs     []thinkstate.ModelSpec
	fallbackReply string
}

func (c *fallbackMockClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.seenSpecs = append(c.seenSpecs, model)
	return func(yield func(llm.StreamChunk, error) bool) {
		if model.Name == c.failModel {
			yield(llm.StreamChunk{}, errors.New("Error 503: high demand"))
			return
		}
		yield(llm.StreamChunk{Text: c.fallbackReply}, nil)
	}
}

func TestTurnExecutor_FallsBackToSecondaryModelOnPreChunkFailureAndRecordsActualModelInRecipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, wsService, _ := setupExecutorTest(t, "golang", "test-fallback")
	fbClient := &fallbackMockClient{
		failModel:     "gemini-4-neon",
		fallbackReply: "Answered cleanly by fallback model",
	}
	executor := turn.NewTurnExecutor(nil, fbClient, wsService)

	address := &thinkgraph.ChatAddress{
		ChatID:    "test-fallback",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := wsService.InitializeChat(ctx, address); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	specWithFallback := thinkstate.ModelSpec{
		Intention:        "simple_chat",
		Family:           "gemini",
		Name:             "gemini-4-neon",
		Thinking:         "low",
		FallbackFamily:   "gemini",
		FallbackName:     "gemini-4-helium",
		FallbackThinking: "low",
	}

	ui := &teTestUI{}
	respID := uuid.NewV7()
	_, err := executor.Execute(ctx, address, respID, uuid.Nil(), specWithFallback, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), ui, ui, nil)
	if err != nil {
		t.Fatalf("expected fallback model to rescue pre-chunk 503, got error: %v", err)
	}
	if len(fbClient.seenSpecs) != 2 || fbClient.seenSpecs[0].Name != "gemini-4-neon" || fbClient.seenSpecs[1].Name != "gemini-4-helium" {
		t.Fatalf("expected [gemini-4-neon -> gemini-4-helium], got %+v", fbClient.seenSpecs)
	}

	nodes, err := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	recID := nodes[0].Metadata["context_recipe_id"]
	loadedRecipe, err := wsService.RecipeStore(address).LoadRecipe(recID)
	if err != nil {
		t.Fatalf("LoadRecipe(%q) failed: %v", recID, err)
	}
	if loadedRecipe.Model != "gemini-4-helium" {
		t.Errorf("expected ContextRecipe to record actual fallback model 'gemini-4-helium', got %q", loadedRecipe.Model)
	}
}

func TestTurnExecutor_InteractiveModelFallbackGate_RetryPrimaryThenSwitchToFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, wsService, _ := setupExecutorTest(t, "golang", "test-interactive-fb")
	fbClient := &fallbackMockClient{
		failModel:     "gemini-4-carbon",
		fallbackReply: "Fallback model completed architect step",
	}
	executor := turn.NewTurnExecutor(nil, fbClient, wsService)

	address := &thinkgraph.ChatAddress{
		ChatID:    "test-interactive-fb",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := wsService.InitializeChat(ctx, address); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	spec := thinkstate.ModelSpec{
		Intention:        "architect",
		Family:           "gemini",
		Name:             "gemini-4-carbon",
		Thinking:         "high",
		FallbackFamily:   "gemini",
		FallbackName:     "gemini-4-helium",
		FallbackThinking: "high",
	}

	ui := &teInteractiveFallbackUI{
		decisions: []gate.ModelFallbackDecision{
			{Action: gate.ModelFallbackRetryPrimary, Scope: gate.FallbackScopeAsk},
			{Action: gate.ModelFallbackUseFallback, Scope: gate.FallbackScopeNextHour},
		},
	}

	respID := uuid.NewV7()
	_, err := executor.Execute(
		turn.WithRecipeMeta(ctx, cognition.RecipeTurnMeta{Role: "manager"}),
		address,
		respID,
		uuid.Nil(),
		spec,
		true,
		&teTestThinkSpace{},
		cognition.ThinkBundle{},
		tools.NewRegistry(),
		ui,
		ui,
		nil,
	)
	if err != nil {
		t.Fatalf("expected interactive retry -> fallback to succeed, got: %v", err)
	}

	if len(ui.capturedReqs) != 2 || ui.capturedReqs[0].PrimaryModel != "gemini-4-carbon" || ui.capturedReqs[0].FallbackModel != "gemini-4-helium" {
		t.Fatalf("expected 2 interactive fallback requests, got %+v", ui.capturedReqs)
	}
	if len(fbClient.seenSpecs) != 3 ||
		fbClient.seenSpecs[0].Name != "gemini-4-carbon" ||
		fbClient.seenSpecs[1].Name != "gemini-4-carbon" ||
		fbClient.seenSpecs[2].Name != "gemini-4-helium" {
		t.Fatalf("expected model attempts [carbon, carbon, helium], got %+v", fbClient.seenSpecs)
	}

	cancelUI := &teInteractiveFallbackUI{
		decisions: []gate.ModelFallbackDecision{{Action: gate.ModelFallbackCancel}},
	}
	if _, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), spec, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, tools.NewRegistry(), cancelUI, cancelUI, nil); err == nil {
		t.Errorf("expected error when user cancels at model fallback prompt")
	}
}

func TestTurnExecutor_RecordsUsageCachedTokensAndContextStrategyInSavedRecipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "golang", "test-cached-recipe")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-cached-recipe",
		ProjectID: "golang",
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	if err := wsService.InitializeChat(ctx, address); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	client.responses = []llm.StreamChunk{{
		Text: "Cached response",
		Usage: &llm.UsageMetadata{
			PromptTokens:    6400,
			CachedTokens:    5120,
			ThoughtsTokens:  220,
			CandidateTokens: 95,
			TotalTokens:     6715,
		},
	}}

	bundle := cognition.ThinkBundle{ContextStrategy: "long"}
	respID := uuid.NewV7()
	ui := &teTestUI{}
	if _, err := executor.Execute(ctx, address, respID, uuid.Nil(), thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-carbon", Thinking: "high"}, true, &teTestThinkSpace{}, bundle, tools.NewRegistry(), ui, ui, nil); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	nodes, err := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	rec, err := wsService.RecipeStore(address).LoadRecipe(nodes[0].Metadata["context_recipe_id"])
	if err != nil {
		t.Fatalf("LoadRecipe failed: %v", err)
	}
	if rec.ContextStrategy != "long" {
		t.Errorf("expected ContextStrategy 'long', got %q", rec.ContextStrategy)
	}
	if rec.TokenSummary.CachedTokens != 5120 || rec.TokenSummary.PromptTokens != 6400 || rec.TokenSummary.ThoughtsTokens != 220 || rec.TokenSummary.OutputTokens != 95 {
		t.Errorf("unexpected persisted TokenSummary metrics: %+v", rec.TokenSummary)
	}
}