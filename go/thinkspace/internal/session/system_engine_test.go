package session_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

type seMockThinkSpace struct {
	cfg        thinkstate.Config
	initCalled bool
}

func (s *seMockThinkSpace) Config() thinkstate.Config     { return s.cfg }
func (s *seMockThinkSpace) Verifier() thinkstate.Verifier { return nil }
func (s *seMockThinkSpace) Mapbook() thinkstate.Mapbook   { return s }
func (s *seMockThinkSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	return map[thinkstate.MapbookLayer]string{}, nil
}
func (s *seMockThinkSpace) Patcher() workbench.Patcher { return nil }
func (s *seMockThinkSpace) Initialize(context.Context, workbench.WorkspaceFS) error {
	s.initCalled = true
	return nil
}
func (s *seMockThinkSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type seMockChallengerSpace struct {
	*seMockThinkSpace
}

func (s *seMockChallengerSpace) ExtractPublicSurface(context.Context, workbench.FileReader, []string) (string, error) {
	return "", nil
}
func (s *seMockChallengerSpace) ChallengePatcher(string) workbench.Patcher              { return nil }
func (s *seMockChallengerSpace) LockedRepairPatcher(string, []string) workbench.Patcher { return nil }
func (s *seMockChallengerSpace) IsChallengeFile(path string) bool {
	return strings.HasSuffix(path, ".adversarial.spec.ts")
}
func (s *seMockChallengerSpace) ChallengeVerifier() thinkstate.Verifier { return nil }

type seRecordingUI struct {
	testUI
	textChunks    []string
	streamedNodes []thinkgraph.Node
}

func (ui *seRecordingUI) StreamTextChunk(_ *thinkgraph.ChatAddress, _ uuid.UUID, text string) {
	ui.textChunks = append(ui.textChunks, text)
}

func (ui *seRecordingUI) StreamGraphEvent(_ *thinkgraph.ChatAddress, node thinkgraph.Node) {
	ui.streamedNodes = append(ui.streamedNodes, node)
}

type seMockEmitter struct {
	events []telemetry.Event
}

func (e *seMockEmitter) Emit(_ string, event telemetry.Event) {
	e.events = append(e.events, event)
}

func setupSystemEngineTest(t *testing.T) (*session.SystemEngine, *session.ChatSession, *thinkspace.Service, *thinkspace.ServiceManager, *config.Registry, string, string) {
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
	return systemEngine, chatSession, wsService, svcManager, registry, spaceID, chatID
}

func TestSystemEngine_Execute_SuccessfulTransitionPersistsPillWithoutOrphanTextChunks(t *testing.T) {
	ctx := context.Background()
	systemEngine, chatSession, wsService, _, _, spaceID, chatID := setupSystemEngineTest(t)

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
	if len(ui.textChunks) != 0 {
		t.Errorf("Expected zero ephemeral StreamTextChunk calls during transition, got %v", ui.textChunks)
	}

	sysAddr := chatSession.GetSystemAddress()
	sysTimeline, err := wsService.Graph().GetSubGraphTimeline(ctx, sysAddr, sysAddr.GraphID)
	if err != nil {
		t.Fatalf("Failed to fetch system timeline: %v", err)
	}
	var sysEventID uuid.UUID
	for _, n := range sysTimeline {
		if n.Type == thinkgraph.EventSystem && strings.Contains(n.Content, "Workspace transitioned to golang") {
			sysEventID = n.ID
			break
		}
	}
	if sysEventID == uuid.Nil() {
		t.Fatalf("Expected transition EventSystem node to be written to 'system' subgraph")
	}

	mainTimeline, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil {
		t.Fatalf("Failed to fetch main timeline: %v", err)
	}
	var foundTransitionPill bool
	for _, n := range mainTimeline {
		if n.Type == thinkgraph.EventSystem {
			t.Errorf("Forbidden generic EventSystem node found polluting main conversation timeline: %s", n.Content)
		}
		if n.ID == catalystID && n.Metadata["transitioned_to"] != "golang" {
			t.Errorf("Expected catalyst prompt to receive 'transitioned_to: golang' metadata badge, got: %v", n.Metadata)
		}
		if n.Type == thinkgraph.EventThinkStateTransition {
			foundTransitionPill = true
			var pill thinkgraph.ThinkStateTransition
			if err := json.Unmarshal(n.Data, &pill); err != nil {
				t.Fatalf("unmarshaling ThinkStateTransition payload failed: %v", err)
			}
			if pill.FromThinkState != "concept" || pill.ToThinkState != "golang" || pill.SystemEventID != sysEventID {
				t.Errorf("unexpected ThinkStateTransition payload: %+v (want sysEventID=%s)", pill, sysEventID)
			}
			if n.Edges["parent_id"] != catalystID.String() {
				t.Errorf("expected transition pill parent_id=%s, got %+v", catalystID, n.Edges)
			}
		}
	}
	if !foundTransitionPill {
		t.Errorf("Expected durable EventThinkStateTransition pill persisted on main timeline")
	}
}

func TestSystemEngine_Execute_LazilyScaffoldsPluginYAMLPersistsLocalVerifyAndPeeksChallenge(t *testing.T) {
	ctx := context.Background()
	systemEngine, chatSession, wsService, svcMgr, registry, spaceID, chatID := setupSystemEngineTest(t)

	var builtFromSpaceYAML *seMockChallengerSpace
	registry.RegisterThinkStateFactory("plugin", func(cfg thinkstate.Config) thinkstate.ThinkState {
		builtFromSpaceYAML = &seMockChallengerSpace{seMockThinkSpace: &seMockThinkSpace{cfg: cfg}}
		return builtFromSpaceYAML
	})

	_, err := registry.RegisterAdvertisedPluginYAML([]byte(`
typescript:
  version: 5
  type: "thinkstate"
  driver: "plugin"
  runtime: "container"
  local_verify: "safe"
  name: "typescript"
  scaffold_directories:
    - "src"
    - "docs"
  system_prompt: "TypeScript rules."
  challenge:
    enabled: true
    default_trigger: "on_demand"
    verify:
      - cmd: "npx --no-install tsc --noEmit"
        safe_local: true
      - cmd: "npx --no-install vitest run"
  roles:
    manager:
      model: "gemini-4-carbon"
    worker:
      model: "gemini-4-helium"
`), "127.0.0.1:50099", ".adversarial.spec.ts")
	if err != nil {
		t.Fatalf("RegisterAdvertisedPluginYAML failed: %v", err)
	}

	expectedYAMLPath := filepath.Join(wsService.WorkspaceRoot(), spaceID, "chats", "configs", "typescript.yaml")
	address := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	ui := &seRecordingUI{testUI: testUI{reviewApproved: true}}
	emitter := &seMockEmitter{}

	if _, err := systemEngine.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), &signals.SignalTransition{
		TargetThinkState: "typescript",
		SelectedRuntime:  thinkstate.RuntimeLocal,
		LocalVerify:      thinkstate.VerifyLevelSafe,
	}, ui, ui, emitter); err != nil {
		t.Fatalf("Execute(typescript) failed: %v", err)
	}

	if len(ui.textChunks) != 0 {
		t.Errorf("expected zero ephemeral StreamTextChunk calls when scaffolding plugin YAML, got %v", ui.textChunks)
	}
	if _, statErr := os.Stat(expectedYAMLPath); statErr != nil {
		t.Fatalf("expected lazy transition to materialize %s: %v", expectedYAMLPath, statErr)
	}
	if builtFromSpaceYAML == nil || !builtFromSpaceYAML.initCalled || builtFromSpaceYAML.cfg.Plugin.Endpoint != "127.0.0.1:50099" {
		t.Errorf("expected plugin ThinkState rebuilt from space YAML with preserved live endpoint 127.0.0.1:50099, got %+v", builtFromSpaceYAML)
	}

	mainNodes, err := wsService.Graph().GetSubGraphTimeline(ctx, address, address.GraphID)
	if err != nil || len(mainNodes) != 1 || mainNodes[0].Type != thinkgraph.EventThinkStateTransition {
		t.Fatalf("expected 1 EventThinkStateTransition pill on main timeline, got %+v (err=%v)", mainNodes, err)
	}
	var pill thinkgraph.ThinkStateTransition
	if err := json.Unmarshal(mainNodes[0].Data, &pill); err != nil {
		t.Fatalf("unmarshal pill failed: %v", err)
	}
	if pill.ToThinkState != "typescript" ||
		pill.Runtime != "local" ||
		pill.LocalVerify != "safe" ||
		pill.ConfigAction != "created" ||
		pill.ConfigPath != filepath.ToSlash(expectedYAMLPath) {
		t.Errorf("unexpected persisted transition pill fields: %+v", pill)
	}

	st, err := svcMgr.GetSpaceState(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceState failed: %v", err)
	}
	mainRoot, ok := st.Root("main")
	if !ok || mainRoot.Runtime != thinkstate.RuntimeLocal {
		t.Fatalf("expected main root Runtime=local, got %+v (ok=%v)", mainRoot, ok)
	}
	tsVerify, persisted := st.ThinkStateLocalVerify("typescript", thinkstate.VerifyLevelUnspecified)
	if !persisted || tsVerify != thinkstate.VerifyLevelSafe {
		t.Fatalf("expected ThinkStates['typescript'].LocalVerify='safe' persisted in space.json, got level=%q persisted=%v", tsVerify, persisted)
	}

	if chatSession.CanChallenge(address) {
		t.Errorf("expected ChatSession.CanChallenge to return false when typescript is at VerifyLevelSafe and vitest is untrusted")
	}

	_, _ = svcMgr.UpdateRoot(spaceID, "main", func(r *thinkspace.SourceRoot) {
		r.Runtime = thinkstate.RuntimeContainer
	})
	if !chatSession.CanChallenge(address) {
		t.Errorf("expected ChatSession.CanChallenge to return true when 'main' root switches to container runtime")
	}
}

func TestSystemEngine_Execute_InvalidTargetAndInvalidSignalType(t *testing.T) {
	ctx := context.Background()
	systemEngine, _, _, _, _, _, _ := setupSystemEngineTest(t)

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
	if len(ui.textChunks) != 0 {
		t.Errorf("Expected zero orphan StreamTextChunk calls on failed transition, got %v", ui.textChunks)
	}

	if _, err := systemEngine.Execute(ctx, address, uuid.NewV7(), uuid.NewV7(), &signals.SignalExecuteChat{}, ui, ui, nil); err == nil || !strings.Contains(err.Error(), "expected SignalTransition") {
		t.Errorf("Expected specific type error, got %v", err)
	}
}