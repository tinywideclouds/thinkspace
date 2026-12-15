package session_test

import (
	"context"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type seMockThinkSpace struct{}

func (s *seMockThinkSpace) Config() thinkstate.Config     { return thinkstate.Config{} }
func (s *seMockThinkSpace) Verifier() thinkstate.Verifier { return nil }
func (s *seMockThinkSpace) Mapbook() thinkstate.Mapbook   { return s }
func (s *seMockThinkSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (s *seMockThinkSpace) Patcher() workbench.Patcher                              { return nil }
func (s *seMockThinkSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *seMockThinkSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type seRecordingUI struct {
	testUI
	textChunks []string
}

func (ui *seRecordingUI) StreamTextChunk(_ *thinkgraph.ChatAddress, _ uuid.UUID, text string) {
	ui.textChunks = append(ui.textChunks, text)
}

type seMockEmitter struct {
	events []telemetry.Event
}

func (e *seMockEmitter) Emit(_ string, event telemetry.Event) {
	e.events = append(e.events, event)
}

func setupSystemEngineTest(t *testing.T) (*session.SystemEngine, *session.ChatSession, *thinkspace.Service, *config.Registry, string, string) {
	t.Helper()
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "sys-space"
	chatID := "sys-chat"
	graphDB := newInMemoryBadger(t)

	registry := config.NewRegistry()
	registry.RegisterThinkState("concept", &seMockThinkSpace{})
	registry.RegisterThinkState("golang", &seMockThinkSpace{})

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &mockVersioner{}
	}, graphDB)
	scaffoldChatMeta(t, workspaceRoot, spaceID, chatID)

	if err := svcManager.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "concept" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}

	chatSession, err := session.NewChatSession(ctx, logger, registry, svcManager, nil, nil, nil, spaceID, chatID)
	if err != nil {
		t.Fatalf("failed to open chat session: %v", err)
	}

	wsService := svcManager.GetService(spaceID)
	systemEngine := session.NewSystemEngine(logger, chatSession, registry, wsService)
	return systemEngine, chatSession, wsService, registry, spaceID, chatID
}

func TestSystemEngine_Execute_SuccessfulTransition(t *testing.T) {
	ctx := context.Background()
	systemEngine, chatSession, wsService, _, spaceID, chatID := setupSystemEngineTest(t)

	address := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	catalystEvent := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Let's write some code")
	if err := wsService.Dispatcher().AppendEvent(ctx, address, catalystEvent); err != nil {
		t.Fatalf("Failed to seed catalyst event: %v", err)
	}

	ui := &seRecordingUI{testUI: testUI{reviewApproved: true}}
	emitter := &seMockEmitter{}
	turnID := uuid.NewV7()
	catalystID := catalystEvent.ID

	resultSig, err := systemEngine.Execute(ctx, address, turnID, catalystID, &signals.SignalTransition{
		TargetThinkState: "golang",
	}, ui, ui, emitter)
	if err != nil {
		t.Fatalf("SystemEngine.Execute failed: %v", err)
	}
	if _, ok := resultSig.(*signals.SignalExecuteChat); !ok {
		t.Errorf("Expected SignalExecuteChat, got %T", resultSig)
	}
	if chatSession.ActiveThinkState() != "golang" {
		t.Errorf("Expected session ActiveThinkState to be 'golang', got '%s'", chatSession.ActiveThinkState())
	}

	sysAddr := chatSession.GetSystemAddress()
	if sysAddr.Name != "system" {
		t.Errorf("Expected system subgraph to be named 'system', got '%s'", sysAddr.Name)
	}

	sysTimeline, err := wsService.Graph().GetSubGraphTimeline(ctx, sysAddr, sysAddr.GraphID)
	if err != nil {
		t.Fatalf("Failed to fetch system timeline: %v", err)
	}
	foundSystemEvent := false
	for _, n := range sysTimeline {
		if n.Type == thinkgraph.EventSystem && strings.Contains(n.Content, "Workspace transitioned to golang") {
			foundSystemEvent = true
			break
		}
	}
	if !foundSystemEvent {
		t.Errorf("Expected transition EventSystem node to be written to 'system' subgraph")
	}

	mainTimeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil {
		t.Fatalf("Failed to fetch main timeline: %v", err)
	}
	for _, n := range mainTimeline {
		if n.Type == thinkgraph.EventSystem {
			t.Errorf("Forbidden EventSystem node found polluting main conversation timeline: %s", n.Content)
		}
		if n.ID == catalystID && n.Metadata["transitioned_to"] != "golang" {
			t.Errorf("Expected catalyst prompt to receive 'transitioned_to: golang' metadata badge, got: %v", n.Metadata)
		}
	}
}

func TestSystemEngine_Execute_InvalidTargetAndInvalidSignalType(t *testing.T) {
	ctx := context.Background()
	systemEngine, _, _, _, _, _ := setupSystemEngineTest(t)

	address := &thinkgraph.ChatAddress{
		ChatID:    "sys-chat",
		ProjectID: "sys-space",
		SubGraph:  thinkgraph.SubGraph{Name: "main"},
	}

	ui := &seRecordingUI{}
	resultSig, err := systemEngine.Execute(ctx, address, uuid.NewV7(), uuid.NewV7(), &signals.SignalTransition{
		TargetThinkState: "non-existent-domain",
	}, ui, ui, nil)
	if err == nil || resultSig != nil {
		t.Fatalf("Expected error and nil signal for non-existent think state transition, got sig=%T err=%v", resultSig, err)
	}
	if len(ui.textChunks) == 0 || !strings.Contains(ui.textChunks[0], "Think state 'non-existent-domain' does not exist") {
		t.Errorf("Expected UI to receive inline error chunk, got %v", ui.textChunks)
	}

	if _, err := systemEngine.Execute(ctx, address, uuid.NewV7(), uuid.NewV7(), &signals.SignalExecuteChat{}, ui, ui, nil); err == nil || !strings.Contains(err.Error(), "expected SignalTransition") {
		t.Errorf("Expected specific type error, got %v", err)
	}
}
