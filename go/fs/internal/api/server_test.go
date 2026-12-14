package api_test

import (
	"context"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dgraph-io/badger/v4"
	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type mockModelClient struct{}

func (m *mockModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {}
}

type dummyFlow struct{}

func (f *dummyFlow) Name() string  { return "dummy" }
func (f *dummyFlow) MaxSteps() int { return 1 }
func (f *dummyFlow) Next(state flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionFinish}
}

func setupTestServer(t *testing.T) (*http.ServeMux, string, *thinkspace.ServiceManager) {
	tempDir := t.TempDir()
	configsDir := filepath.Join(tempDir, "configs")
	baseRoot := filepath.Join(tempDir, "workspace")

	if err := os.MkdirAll(configsDir, 0755); err != nil {
		t.Fatalf("failed to create configs dir: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(baseRoot, "golang"), 0755); err != nil {
		t.Fatalf("failed to create golang workspace dir: %v", err)
	}

	yamlContent := `golang:
  type: thinkstate
  name: test-domain
  system_prompt: "You are a test assistant."
  roles:
    manager:
      model: "gemini-test-manager"
      system_prompt: "manager rules"
    worker:
      model: "gemini-test-worker"
      system_prompt: "worker rules"

fanout:
  type: flow
  name: FanOut Flow
  retry_prompt: "retry"
  review_prompt: "review"
  refine_prompt: "refine"
  synthesize_prompt: "synthesize"
  synthesis_review_prompt: "synthesis_review"
`
	configPath := filepath.Join(configsDir, "golang.yaml")
	if err := os.WriteFile(configPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write dummy config: %v", err)
	}

	registry := config.NewRegistry()
	if err := registry.LoadDirectory(configsDir); err != nil {
		t.Fatalf("failed to load configs: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	factory := func(repoRoot string) workbench.Versioner { return nil }
	manager := thinkspace.NewServiceManager(logger, baseRoot, factory, nil)

	mockClient := &mockModelClient{}
	dummyFlowInstance := &dummyFlow{}
	digestManager := session.NewDigestManager(logger, mockClient, session.DigestConfig{})

	turnManager := session.NewManager(logger, registry, manager, mockClient, dummyFlowInstance, digestManager)

	mux := http.NewServeMux()

	appConfig := thinkspace.AppConfig{SupportedThinkStates: []string{"golang"}}
	mgmtAPI := api.NewManagementAPI(registry, manager, appConfig)
	mgmtAPI.RegisterHandlers(mux)

	wsServer := api.NewServer(logger, registry, manager, turnManager)
	wsServer.RegisterHandlers(mux)

	return mux, "golang", manager
}

func TestServer_LegacyRoutes(t *testing.T) {
	mux, _, _ := setupTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/spaces", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Errorf("expected status 200 OK, got %d", rr.Code)
	}
}

type wsAsideModelClient struct {
	blockMainCh    chan struct{}
	mainStartedCh  chan struct{}
	mainOnce       sync.Once
	blockAsideCh   chan struct{}
	asideStartedCh chan struct{}
	asideOnce      sync.Once
}

func (c *wsAsideModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	prompt := b.Trajectory.Catalyst.Content
	return func(yield func(llm.StreamChunk, error) bool) {
		if model.Name == "gemini-4-carbon" && strings.Contains(prompt, "WS_MAIN_DEEP:") {
			c.mainOnce.Do(func() { close(c.mainStartedCh) })
			select {
			case <-c.blockMainCh:
			case <-ctx.Done():
				yield(llm.StreamChunk{}, ctx.Err())
				return
			}
			yield(llm.StreamChunk{Text: "WS_MAIN_DEEP_REPLY"}, nil)
			return
		}
		if strings.Contains(prompt, "SLOW_ASIDE_TO_CANCEL") {
			c.asideOnce.Do(func() { close(c.asideStartedCh) })
			select {
			case <-c.blockAsideCh:
			case <-ctx.Done():
				yield(llm.StreamChunk{}, ctx.Err())
				return
			}
			yield(llm.StreamChunk{Text: "WS_SLOW_ASIDE_REPLY"}, nil)
			return
		}
		yield(llm.StreamChunk{Text: "WS_ASIDE_FAST_REPLY"}, nil)
	}
}

func TestServer_WebSocketAsideLifecycleGuardsAndSubGraphSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()
	spaceID := "golang"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	t.Cleanup(func() { _ = graphDB.Close() })

	svcMgr := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner {
		return &wbTestVersioner{}
	}, graphDB)
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	if err := svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}
	meta, err := svcMgr.CreateChat(ctx, spaceID, "WS Aside Chat")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	chatID := meta.ID

	client := &wsAsideModelClient{
		blockMainCh:    make(chan struct{}),
		mainStartedCh:  make(chan struct{}),
		blockAsideCh:   make(chan struct{}),
		asideStartedCh: make(chan struct{}),
	}
	turnMgr := session.NewManager(logger, reg, svcMgr, client, &dummyFlow{}, nil)

	mux := http.NewServeMux()
	wsServer := api.NewServer(logger, reg, svcMgr, turnMgr)
	wsServer.RegisterHandlers(mux)
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)

	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("reading handshake failed: %v", err)
	}

	sendEvent := func(ev *pb.WSEvent) {
		t.Helper()
		b, mErr := protojson.Marshal(ev)
		if mErr != nil {
			t.Fatalf("protojson.Marshal failed: %v", mErr)
		}
		if wErr := conn.Write(ctx, websocket.MessageText, b); wErr != nil {
			t.Fatalf("conn.Write failed: %v", wErr)
		}
	}

	readNext := func() *pb.WSEvent {
		t.Helper()
		_, raw, readErr := conn.Read(ctx)
		if readErr != nil {
			t.Fatalf("reading ws frame failed: %v", readErr)
		}
		var ev pb.WSEvent
		if uErr := strictProtoUnmarshaler.Unmarshal(raw, &ev); uErr != nil {
			t.Fatalf("strict protojson decode failed: %v\nraw: %s", uErr, string(raw))
		}
		return &ev
	}

	// 1. Invalid fork_point UUID on start_aside must emit an aside error without creating a branch
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_StartAside{
			StartAside: &pb.StartAside{
				SpaceId:   spaceID,
				ChatId:    chatID,
				ForkPoint: "not-a-valid-uuid",
			},
		},
	})
	badForkFrame := readNext()
	if badForkFrame.GetTelemetryEvent().GetChannel() != "aside" || badForkFrame.GetTelemetryEvent().GetEvent().GetType() != "error" {
		t.Fatalf("expected aside telemetry error on malformed fork_point, got %+v", badForkFrame)
	}

	// 2. Start a long-running primary turn on main
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_SubmitPrompt{
			SubmitPrompt: &pb.SubmitPrompt{
				SpaceId:      spaceID,
				ChatId:       chatID,
				RoleOverride: "manager",
				Text:         "WS_MAIN_DEEP: Architect storage layer",
			},
		},
	})
	<-client.mainStartedCh

	// 3. While primary is blocked, fork an Aside branch with an initial prompt
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_StartAside{
			StartAside: &pb.StartAside{
				SpaceId:       spaceID,
				ChatId:        chatID,
				InitialPrompt: "Quick side check on Badger keys",
			},
		},
	})

	var asideBranch string
	var gotAsideStreamChunk bool
	var gotAsideReply bool
	var gotAsideComplete bool
	for i := 0; i < 40 && (!gotAsideReply || !gotAsideStreamChunk || !gotAsideComplete || asideBranch == ""); i++ {
		ev := readNext()
		if started := ev.GetAsideStarted(); started != nil {
			asideBranch = started.AsideBranch
		}
		if cs := ev.GetChatStream(); cs != nil && cs.Text == "WS_ASIDE_FAST_REPLY" {
			coord := cs.GetCoordinate()
			if coord == nil || coord.SpaceId != spaceID || coord.ChatId != chatID || !strings.HasPrefix(coord.ProjectionId, "aside-") {
				t.Errorf("expected ChatStream.Coordinate tagged with 3-tier aside coordinate, got %+v", cs)
			}
			gotAsideStreamChunk = true
		}
		if sge := ev.GetStreamedGraphEvent(); sge != nil {
			if msg := sge.GetEvent().GetMessage(); msg != nil && msg.Text == "WS_ASIDE_FAST_REPLY" {
				if !strings.HasPrefix(sge.ProjectionId, "aside-") {
					t.Errorf("expected aside reply on aside-* projection, got %q", sge.ProjectionId)
				}
				gotAsideReply = true
			}
		}
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "aside_turn_complete" {
			gotAsideComplete = true
		}
	}
	if asideBranch == "" || !gotAsideStreamChunk || !gotAsideReply || !gotAsideComplete {
		t.Fatalf("expected asideStarted + coordinate-tagged aside ChatStream + aside reply + aside_turn_complete while main turn was blocked, branch=%q gotChunk=%v gotReply=%v gotComplete=%v", asideBranch, gotAsideStreamChunk, gotAsideReply, gotAsideComplete)
	}

	// 4. Attempting rejoin_aside while primary turn is still running must emit an error and NOT join prematurely
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_RejoinAside{
			RejoinAside: &pb.RejoinAside{
				SpaceId:     spaceID,
				ChatId:      chatID,
				AsideBranch: asideBranch,
				Mode:        "splice",
			},
		},
	})
	var gotBusyRejoinErr bool
	for i := 0; i < 15 && !gotBusyRejoinErr; i++ {
		ev := readNext()
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "error" {
			gotBusyRejoinErr = true
		}
	}
	if !gotBusyRejoinErr {
		t.Fatalf("expected aside error when attempting rejoin while primary turn is active")
	}

	// 5. Submit a slow follow-up on the Aside and cancel it via CancelAsideTurn without cancelling main
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_SubmitAsidePrompt{
			SubmitAsidePrompt: &pb.SubmitAsidePrompt{
				SpaceId:     spaceID,
				ChatId:      chatID,
				AsideBranch: asideBranch,
				Text:        "SLOW_ASIDE_TO_CANCEL",
			},
		},
	})
	<-client.asideStartedCh

	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_CancelAsideTurn{
			CancelAsideTurn: &pb.CancelAsideTurn{
				SpaceId:     spaceID,
				ChatId:      chatID,
				AsideBranch: asideBranch,
			},
		},
	})

	var gotAsideCancelled bool
	for i := 0; i < 20 && !gotAsideCancelled; i++ {
		ev := readNext()
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "turn_cancelled" {
			gotAsideCancelled = true
		}
	}
	if !gotAsideCancelled {
		t.Fatalf("expected aside turn_cancelled telemetry event")
	}

	// 6. LoadSubGraph on the existing aside branch returns SyncSubGraph; unknown aside-* does NOT pollute ChatMeta
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadSubGraph{
			LoadSubGraph: &pb.LoadSubGraph{
				SpaceId: spaceID,
				ChatId:  chatID,
				GraphId: "aside-nonexistent-branch",
			},
		},
	})
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadSubGraph{
			LoadSubGraph: &pb.LoadSubGraph{
				SpaceId: spaceID,
				ChatId:  chatID,
				GraphId: asideBranch,
			},
		},
	})

	var syncedAside *pb.SyncSubGraph
	for i := 0; i < 15 && syncedAside == nil; i++ {
		ev := readNext()
		if ssg := ev.GetSyncSubGraph(); ssg != nil && ssg.ProjectionId == asideBranch {
			syncedAside = ssg
		}
	}
	if syncedAside == nil || len(syncedAside.Events) < 2 {
		t.Fatalf("expected SyncSubGraph for %s with projected aside events, got %+v", asideBranch, syncedAside)
	}
	for _, projected := range syncedAside.Events {
		if strings.Contains(projected.GetMessage().GetText(), "WS_MAIN_DEEP:") ||
			strings.Contains(projected.GetMessage().GetText(), "Branched from main") {
			t.Errorf("unanswered main prompt or internal EventBranchAnchor leaked into SyncSubGraph: %+v", projected)
		}
	}

	persistedMeta, metaErr := svcMgr.GetChatMeta(spaceID, chatID)
	if metaErr != nil {
		t.Fatalf("GetChatMeta failed: %v", metaErr)
	}
	if _, leaked := persistedMeta.BranchGraphIDs["aside-nonexistent-branch"]; leaked {
		t.Errorf("load_sub_graph leaked nonexistent aside branch into ChatMeta.BranchGraphIDs: %+v", persistedMeta.BranchGraphIDs)
	}

	// 7. Unblock main turn and wait until main ChatStream + WS_MAIN_DEEP_REPLY + turn_complete have all flushed
	close(client.blockMainCh)
	var gotMainStreamChunk bool
	var gotMainReply bool
	var gotMainTurnComplete bool
	for i := 0; i < 25 && (!gotMainReply || !gotMainStreamChunk || !gotMainTurnComplete); i++ {
		ev := readNext()
		if cs := ev.GetChatStream(); cs != nil && cs.Text == "WS_MAIN_DEEP_REPLY" {
			coord := cs.GetCoordinate()
			if coord == nil || coord.SpaceId != spaceID || coord.ChatId != chatID || coord.ProjectionId != "main" {
				t.Errorf("expected main ChatStream.Coordinate {golang, %s, main}, got %+v", chatID, cs)
			}
			gotMainStreamChunk = true
		}
		if sge := ev.GetStreamedGraphEvent(); sge != nil {
			if msg := sge.GetEvent().GetMessage(); msg != nil && msg.Text == "WS_MAIN_DEEP_REPLY" {
				gotMainReply = true
			}
		}
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "manager" && te.GetEvent().GetType() == "turn_complete" {
			gotMainTurnComplete = true
		}
	}
	if !gotMainStreamChunk || !gotMainReply || !gotMainTurnComplete {
		t.Fatalf("expected main ChatStream + WS_MAIN_DEEP_REPLY + turn_complete after unblocking primary turn, chunk=%v reply=%v complete=%v", gotMainStreamChunk, gotMainReply, gotMainTurnComplete)
	}

	// 8. Rejoin aside into main via splice and verify both StreamedGraphEvent(BranchJoin) + AsideRejoined
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_RejoinAside{
			RejoinAside: &pb.RejoinAside{
				SpaceId:     spaceID,
				ChatId:      chatID,
				AsideBranch: asideBranch,
				Mode:        "splice",
			},
		},
	})

	var gotBranchJoinNode bool
	var gotAsideRejoined bool
	for i := 0; i < 20 && (!gotBranchJoinNode || !gotAsideRejoined); i++ {
		ev := readNext()
		if sge := ev.GetStreamedGraphEvent(); sge != nil && sge.GetEvent().GetBranchJoin() != nil {
			bj := sge.GetEvent().GetBranchJoin()
			if bj.JoinedBranch == asideBranch && bj.Mode == "splice" {
				gotBranchJoinNode = true
			}
		}
		if rej := ev.GetAsideRejoined(); rej != nil {
			if rej.AsideBranch == asideBranch && rej.Mode == "splice" && rej.JoinNodeId != "" {
				gotAsideRejoined = true
			}
		}
	}
	if !gotBranchJoinNode || !gotAsideRejoined {
		t.Fatalf("expected both BranchJoin graph event and AsideRejoined envelope, gotNode=%v gotRejoined=%v", gotBranchJoinNode, gotAsideRejoined)
	}

	// 9. Duplicate rejoin_aside on the same aside branch must be rejected cleanly
	sendEvent(&pb.WSEvent{
		Payload: &pb.WSEvent_RejoinAside{
			RejoinAside: &pb.RejoinAside{
				SpaceId:     spaceID,
				ChatId:      chatID,
				AsideBranch: asideBranch,
				Mode:        "splice",
			},
		},
	})
	var gotDupRejoinErr bool
	for i := 0; i < 10 && !gotDupRejoinErr; i++ {
		ev := readNext()
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "error" {
			gotDupRejoinErr = true
		}
	}
	if !gotDupRejoinErr {
		t.Errorf("expected error telemetry on duplicate rejoin_aside")
	}
}
