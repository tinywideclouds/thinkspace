package session_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type seMockChatEngine struct{}

func (e *seMockChatEngine) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (e *seMockChatEngine) Snapshot(ctx context.Context, chatID, message string) (string, error) {
	return "mock-sha", nil
}
func (e *seMockChatEngine) SpawnCandidateSandbox(ctx context.Context, chatID, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (e *seMockChatEngine) PreviewCandidate(ctx context.Context, chatID, candidateID string) error {
	return nil
}
func (e *seMockChatEngine) Accept(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (e *seMockChatEngine) Reject(ctx context.Context, chatID, candidateID, reason string) error {
	return nil
}
func (e *seMockChatEngine) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "", nil
}

type seMockThinkSpace struct{}

func (s *seMockThinkSpace) Config() thinkstate.Config     { return thinkstate.Config{} }
func (s *seMockThinkSpace) Verifier() thinkstate.Verifier { return nil }
func (s *seMockThinkSpace) Mapbook() thinkstate.Mapbook   { return s }
func (s *seMockThinkSpace) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (s *seMockThinkSpace) Patcher() workbench.Patcher { return nil }
func (s *seMockThinkSpace) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return nil
}
func (s *seMockThinkSpace) EnrichBundle(ctx context.Context, b *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

type seMockUI struct {
	textChunks []string
}

func (ui *seMockUI) OnTextChunk(chunk thinkspace.NodeChunk) {
	ui.textChunks = append(ui.textChunks, chunk.Text)
}
func (ui *seMockUI) StreamGraphEvent(address *thinkgraph.ChatAddress, node thinkgraph.Node) {}
func (ui *seMockUI) ReviewContext(turnContext gate.TurnContext) gate.ContextApprovalDecision {
	return gate.ContextApprovalDecision{Approved: true}
}
func (u *seMockUI) ChooseNextStep() (flows.FlowStrategy, bool) { return flows.StrategyRefine, true }
func (u *seMockUI) ReviewCandidateRoster(prompt string, options []gate.CandidateReviewOption) gate.CandidateReviewSelection {
	return gate.CandidateReviewSelection{Accepted: false}
}
func (ui *seMockUI) ConfirmTransition(targetThinkState string, reasoning string) bool { return true }
func (ui *seMockUI) GetChunkChannel() chan<- thinkspace.NodeChunk                     { return nil }

type seMockEmitter struct {
	events []telemetry.Event
}

func (e *seMockEmitter) Emit(channel string, event telemetry.Event) {
	e.events = append(e.events, event)
}

func setupSystemEngineTest(t *testing.T) (*session.SystemEngine, *session.ChatSession, *thinkspace.Service, *config.Registry, string, string) {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "sys-space"
	chatID := "sys-chat"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := graphDB.Close(); closeErr != nil {
			t.Errorf("failed closing badger graph: %v", closeErr)
		}
	})

	registry := config.NewRegistry()
	registry.RegisterThinkState("concept", &seMockThinkSpace{})
	registry.RegisterThinkState("golang", &seMockThinkSpace{})

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &seMockChatEngine{} }, graphDB)

	chatDir := filepath.Join(workspaceRoot, spaceID, "chats", chatID)
	if err := os.MkdirAll(chatDir, 0755); err != nil {
		t.Fatalf("failed creating chat dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chatDir, "meta.json"), []byte(`{"id":"`+chatID+`", "name":"Sys Chat", "active_branch": "main"}`), 0644); err != nil {
		t.Fatalf("failed writing meta.json: %v", err)
	}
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

	ui := &seMockUI{}
	emitter := &seMockEmitter{}
	turnID := uuid.NewV7()
	catalystID := catalystEvent.ID

	signal := &signals.SignalTransition{
		TargetThinkState: "golang",
	}

	resultSig, err := systemEngine.Execute(ctx, address, turnID, catalystID, signal, ui, ui, emitter)
	if err != nil {
		t.Fatalf("SystemEngine.Execute failed: %v", err)
	}

	if _, ok := resultSig.(*signals.SignalExecuteChat); !ok {
		t.Errorf("Expected SignalExecuteChat, got %T", resultSig)
	}

	chatSession.Mu().RLock()
	activeThinkState := chatSession.Meta.ActiveThinkState
	chatSession.Mu().RUnlock()

	if activeThinkState != "golang" {
		t.Errorf("Expected session ActiveThinkState to be 'golang', got '%s'", activeThinkState)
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
		t.Errorf("Expected transition EventSystem node to be dual-written to 'system' subgraph")
	}

	mainTimeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil {
		t.Fatalf("Failed to fetch main timeline: %v", err)
	}

	for _, n := range mainTimeline {
		if n.Type == thinkgraph.EventSystem {
			t.Errorf("Forbidden EventSystem node found polluting main conversation timeline: %s", n.Content)
		}
		if n.ID == catalystID {
			if n.Metadata["transitioned_to"] != "golang" {
				t.Errorf("Expected catalyst prompt to receive 'transitioned_to: golang' metadata badge, got: %v", n.Metadata)
			}
		}
	}
}

func TestSystemEngine_Execute_InvalidTarget(t *testing.T) {
	ctx := context.Background()
	systemEngine, _, _, _, _, _ := setupSystemEngineTest(t)

	address := &thinkgraph.ChatAddress{
		ChatID:    "sys-chat",
		ProjectID: "sys-space",
		SubGraph: thinkgraph.SubGraph{
			Name: "main",
		},
	}

	ui := &seMockUI{}
	signal := &signals.SignalTransition{
		TargetThinkState: "non-existent-domain",
	}

	resultSig, err := systemEngine.Execute(ctx, address, uuid.NewV7(), uuid.NewV7(), signal, ui, ui, nil)

	if err == nil {
		t.Fatalf("Expected error for non-existent think state transition")
	}
	if resultSig != nil {
		t.Errorf("Expected nil signal on error, got %T", resultSig)
	}

	if len(ui.textChunks) == 0 || !strings.Contains(ui.textChunks[0], "Think state 'non-existent-domain' does not exist") {
		t.Errorf("Expected UI to receive inline error chunk, got %v", ui.textChunks)
	}
}

func TestSystemEngine_Execute_InvalidSignalType(t *testing.T) {
	ctx := context.Background()
	systemEngine, _, _, _, _, _ := setupSystemEngineTest(t)

	address := &thinkgraph.ChatAddress{}

	wrongSignal := &signals.SignalExecuteChat{}
	ui := &seMockUI{}
	_, err := systemEngine.Execute(ctx, address, uuid.NewV7(), uuid.NewV7(), wrongSignal, ui, ui, nil)

	if err == nil || !strings.Contains(err.Error(), "expected SignalTransition") {
		t.Errorf("Expected specific type error, got %v", err)
	}
}
