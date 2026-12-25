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
	"testing"

	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func setupTestServer(t *testing.T) (*http.ServeMux, string, *thinkspace.ServiceManager) {
	t.Helper()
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
	if err := os.WriteFile(filepath.Join(configsDir, "golang.yaml"), []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write dummy config: %v", err)
	}

	registry := config.NewRegistry()
	if err := registry.LoadDirectory(configsDir); err != nil {
		t.Fatalf("failed to load configs: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	manager := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return nil }, nil)

	mockClient := &mockModelClient{}
	digestManager := session.NewDigestManager(logger, mockClient, session.DigestConfig{})
	turnManager := session.NewManager(logger, registry, manager, mockClient, &dummyFlow{}, digestManager)

	mux := http.NewServeMux()
	mgmtAPI := api.NewManagementAPI(registry, manager, thinkspace.AppConfig{SupportedThinkStates: []string{"golang"}})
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

func TestServer_WebSocketAsideLifecycleGuardsAndSubGraphSync(t *testing.T) {
	client := newWSAsideModelClient(false)
	env := newWSTestEnv(t, wsTestOptions{
		chatTitle: "WS Aside Chat",
		client:    client,
	})
	ws := env.DialWS()

	// 1. Invalid fork_point UUID on start_aside must emit an aside error without creating a branch
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_StartAside{
			StartAside: &pb.StartAside{
				SpaceId:   env.spaceID,
				ChatId:    env.chatID,
				ForkPoint: "not-a-valid-uuid",
			},
		},
	})
	badForkFrame := ws.ReadNext()
	if badForkFrame.GetTelemetryEvent().GetChannel() != "aside" || badForkFrame.GetTelemetryEvent().GetEvent().GetType() != "error" {
		t.Fatalf("expected aside telemetry error on malformed fork_point, got %+v", badForkFrame)
	}

	// 2. Start a long-running primary turn on main
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_SubmitPrompt{
			SubmitPrompt: &pb.SubmitPrompt{
				SpaceId:      env.spaceID,
				ChatId:       env.chatID,
				RoleOverride: "manager",
				Text:         "WS_MAIN_DEEP: Architect storage layer",
			},
		},
	})
	<-client.mainStartedCh

	// 3. While primary is blocked, fork an Aside branch with an initial prompt
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_StartAside{
			StartAside: &pb.StartAside{
				SpaceId:       env.spaceID,
				ChatId:        env.chatID,
				InitialPrompt: "Quick side check on Badger keys",
			},
		},
	})

	var asideBranch string
	var gotAsideStreamChunk, gotAsideReply, gotAsideComplete bool
	for i := 0; i < 40 && (!gotAsideReply || !gotAsideStreamChunk || !gotAsideComplete || asideBranch == ""); i++ {
		ev := ws.ReadNext()
		if started := ev.GetAsideStarted(); started != nil {
			asideBranch = started.AsideBranch
		}
		if cs := ev.GetChatStream(); cs != nil && cs.Text == "WS_ASIDE_FAST_REPLY" {
			coord := cs.GetCoordinate()
			if coord == nil || coord.SpaceId != env.spaceID || coord.ChatId != env.chatID || !strings.HasPrefix(coord.ProjectionId, "aside-") {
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
		t.Fatalf("expected asideStarted + coordinate-tagged aside ChatStream + aside reply + aside_turn_complete while main turn was blocked, branch=%q gotChunk=%v gotReply=%v gotComplete=%v",
			asideBranch, gotAsideStreamChunk, gotAsideReply, gotAsideComplete)
	}

	// 4. Attempting rejoin_aside while primary turn is still running must emit an error and NOT join prematurely
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_RejoinAside{
			RejoinAside: &pb.RejoinAside{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				AsideBranch: asideBranch,
				Mode:        pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE,
			},
		},
	})
	var gotBusyRejoinErr bool
	for i := 0; i < 15 && !gotBusyRejoinErr; i++ {
		ev := ws.ReadNext()
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "error" {
			gotBusyRejoinErr = true
		}
	}
	if !gotBusyRejoinErr {
		t.Fatalf("expected aside error when attempting rejoin while primary turn is active")
	}

	// 5. Submit a slow follow-up on the Aside and cancel it via CancelAsideTurn without cancelling main
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_SubmitAsidePrompt{
			SubmitAsidePrompt: &pb.SubmitAsidePrompt{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				AsideBranch: asideBranch,
				Text:        "SLOW_ASIDE_TO_CANCEL",
			},
		},
	})
	<-client.asideStartedCh

	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_CancelAsideTurn{
			CancelAsideTurn: &pb.CancelAsideTurn{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				AsideBranch: asideBranch,
			},
		},
	})

	var gotAsideCancelled bool
	for i := 0; i < 20 && !gotAsideCancelled; i++ {
		ev := ws.ReadNext()
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "turn_cancelled" {
			gotAsideCancelled = true
		}
	}
	if !gotAsideCancelled {
		t.Fatalf("expected aside turn_cancelled telemetry event")
	}

	// 6. Regression: LoadSubGraph on unknown aside-* must NOT pollute ChatMeta.BranchGraphIDs
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadSubGraph{
			LoadSubGraph: &pb.LoadSubGraph{
				SpaceId: env.spaceID,
				ChatId:  env.chatID,
				GraphId: "aside-nonexistent-branch",
			},
		},
	})
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadSubGraph{
			LoadSubGraph: &pb.LoadSubGraph{
				SpaceId: env.spaceID,
				ChatId:  env.chatID,
				GraphId: asideBranch,
			},
		},
	})

	var syncedAside *pb.SyncSubGraph
	for i := 0; i < 15 && syncedAside == nil; i++ {
		ev := ws.ReadNext()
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

	persistedMeta, metaErr := env.svcMgr.GetChatMeta(env.spaceID, env.chatID)
	if metaErr != nil {
		t.Fatalf("GetChatMeta failed: %v", metaErr)
	}
	if _, leaked := persistedMeta.BranchGraphIDs["aside-nonexistent-branch"]; leaked {
		t.Errorf("load_sub_graph leaked nonexistent aside branch into ChatMeta.BranchGraphIDs: %+v", persistedMeta.BranchGraphIDs)
	}

	// 7. Unblock main turn and wait until main ChatStream + WS_MAIN_DEEP_REPLY + turn_complete flush
	close(client.blockMainCh)
	var gotMainStreamChunk, gotMainReply, gotMainTurnComplete bool
	for i := 0; i < 25 && (!gotMainReply || !gotMainStreamChunk || !gotMainTurnComplete); i++ {
		ev := ws.ReadNext()
		if cs := ev.GetChatStream(); cs != nil && cs.Text == "WS_MAIN_DEEP_REPLY" {
			coord := cs.GetCoordinate()
			if coord == nil || coord.SpaceId != env.spaceID || coord.ChatId != env.chatID || coord.ProjectionId != "main" {
				t.Errorf("expected main ChatStream.Coordinate {golang, %s, main}, got %+v", env.chatID, cs)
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
		t.Fatalf("expected main ChatStream + WS_MAIN_DEEP_REPLY + turn_complete after unblocking primary turn, chunk=%v reply=%v complete=%v",
			gotMainStreamChunk, gotMainReply, gotMainTurnComplete)
	}

	// 8. Rejoin aside into main via splice and verify both StreamedGraphEvent(BranchJoin) + AsideRejoined
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_RejoinAside{
			RejoinAside: &pb.RejoinAside{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				AsideBranch: asideBranch,
				Mode:        pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE,
			},
		},
	})

	var gotBranchJoinNode, gotAsideRejoined bool
	for i := 0; i < 20 && (!gotBranchJoinNode || !gotAsideRejoined); i++ {
		ev := ws.ReadNext()
		if sge := ev.GetStreamedGraphEvent(); sge != nil && sge.GetEvent().GetBranchJoin() != nil {
			bj := sge.GetEvent().GetBranchJoin()
			if bj.JoinedBranch == asideBranch && bj.Mode == pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE {
				gotBranchJoinNode = true
			}
		}
		if rej := ev.GetAsideRejoined(); rej != nil {
			if rej.AsideBranch == asideBranch && rej.Mode == pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE && rej.JoinNodeId != "" {
				gotAsideRejoined = true
			}
		}
	}
	if !gotBranchJoinNode || !gotAsideRejoined {
		t.Fatalf("expected both BranchJoin graph event and AsideRejoined envelope, gotNode=%v gotRejoined=%v", gotBranchJoinNode, gotAsideRejoined)
	}

	// 9. Duplicate rejoin_aside on the same aside branch must be rejected cleanly
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_RejoinAside{
			RejoinAside: &pb.RejoinAside{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				AsideBranch: asideBranch,
				Mode:        pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE,
			},
		},
	})
	var gotDupRejoinErr bool
	for i := 0; i < 10 && !gotDupRejoinErr; i++ {
		ev := ws.ReadNext()
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "error" {
			gotDupRejoinErr = true
		}
	}
	if !gotDupRejoinErr {
		t.Errorf("expected error telemetry on duplicate rejoin_aside")
	}
}

func TestServer_UnrejoinedAsideAndMainForkPersistAcrossLoadHistoryAndShowBothDirections(t *testing.T) {
	env := newWSTestEnv(t, wsTestOptions{
		chatTitle: "Fork Topology Chat",
		client:    newWSAsideModelClient(true),
	})
	ws := env.DialWS()

	// 1. Seed a completed Turn 1 on main
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_SubmitPrompt{
			SubmitPrompt: &pb.SubmitPrompt{SpaceId: env.spaceID, ChatId: env.chatID, Text: "Turn 1 on main"},
		},
	})
	var turn1ReplyID string
	for turn1ReplyID == "" {
		ev := ws.ReadNext()
		if sge := ev.GetStreamedGraphEvent(); sge != nil && sge.ProjectionId == "main" {
			if sge.GetEvent().GetMessage().GetType() == pb.MessageType_MODEL && sge.GetEvent().GetMessage().GetText() != "" {
				turn1ReplyID = sge.GetEvent().GetId()
			}
		}
	}

	// 2. Start an UNREJOINED aside at Turn 1
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_StartAside{
			StartAside: &pb.StartAside{SpaceId: env.spaceID, ChatId: env.chatID, InitialPrompt: "Unrejoined side tangent"},
		},
	})
	var asideBranch string
	var gotAsideReply bool
	for asideBranch == "" || !gotAsideReply {
		ev := ws.ReadNext()
		if st := ev.GetAsideStarted(); st != nil {
			asideBranch = st.AsideBranch
		}
		if sge := ev.GetStreamedGraphEvent(); sge != nil && strings.HasPrefix(sge.ProjectionId, "aside-") {
			if sge.GetEvent().GetMessage().GetType() == pb.MessageType_MODEL && sge.GetEvent().GetMessage().GetText() != "" {
				gotAsideReply = true
			}
		}
	}

	// 3. Reload main via LoadHistory -> must contain BranchFork(kind=BRANCH_FORK_KIND_ASIDE)
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadHistory{
			LoadHistory: &pb.LoadHistory{SpaceId: env.spaceID, ChatId: env.chatID, Limit: 20},
		},
	})
	var mainSync *pb.SyncHistory
	for mainSync == nil {
		if sh := ws.ReadNext().GetSyncHistory(); sh != nil && sh.ProjectionId == "main" {
			mainSync = sh
		}
	}

	var foundAsideFork *pb.BranchFork
	for _, ge := range mainSync.RecentEvents {
		if bf := ge.GetBranchFork(); bf != nil && bf.ForkedBranch == asideBranch {
			foundAsideFork = bf
		}
	}
	if foundAsideFork == nil ||
		foundAsideFork.Kind != pb.BranchForkKind_BRANCH_FORK_KIND_ASIDE ||
		foundAsideFork.ForkPoint != turn1ReplyID {
		t.Fatalf("expected unrejoined aside BranchFork on main SyncHistory after reload, got %+v", foundAsideFork)
	}

	// 4. Fork a new primary chat track from Turn 1 -> projects BRANCH_FORK_KIND_ORIGIN pointing back to "main"
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_ForkChat{
			ForkChat: &pb.ForkChat{SpaceId: env.spaceID, ChatId: env.chatID, TargetEventId: turn1ReplyID},
		},
	})
	var forkedSync *pb.SyncHistory
	for forkedSync == nil {
		if sh := ws.ReadNext().GetSyncHistory(); sh != nil && strings.HasPrefix(sh.ProjectionId, "main-") {
			forkedSync = sh
		}
	}
	forkedTrack := forkedSync.ProjectionId

	var foundOriginOnFork *pb.BranchFork
	for _, ge := range forkedSync.RecentEvents {
		if bf := ge.GetBranchFork(); bf != nil && bf.Kind == pb.BranchForkKind_BRANCH_FORK_KIND_ORIGIN {
			foundOriginOnFork = bf
		}
	}
	if foundOriginOnFork == nil || foundOriginOnFork.ParentBranch != "main" || foundOriginOnFork.ForkPoint != turn1ReplyID {
		t.Fatalf("expected origin BranchFork pointing back to main on %s, got %+v", forkedTrack, foundOriginOnFork)
	}

	// 5. Switch back to "main" -> surfaces BOTH the unrejoined aside fork AND the outbound main-* track fork
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_SwitchBranch{
			SwitchBranch: &pb.SwitchBranch{SpaceId: env.spaceID, ChatId: env.chatID, TargetBranch: "main"},
		},
	})
	var switchedMainSync *pb.SyncHistory
	for switchedMainSync == nil {
		if sh := ws.ReadNext().GetSyncHistory(); sh != nil && sh.ProjectionId == "main" {
			switchedMainSync = sh
		}
	}

	var sawAsideOnMain, sawMainForkOnMain bool
	for _, ge := range switchedMainSync.RecentEvents {
		if bf := ge.GetBranchFork(); bf != nil {
			if bf.ForkedBranch == asideBranch && bf.Kind == pb.BranchForkKind_BRANCH_FORK_KIND_ASIDE {
				sawAsideOnMain = true
			}
			if bf.ForkedBranch == forkedTrack && bf.Kind == pb.BranchForkKind_BRANCH_FORK_KIND_MAIN {
				sawMainForkOnMain = true
			}
		}
	}
	if !sawAsideOnMain || !sawMainForkOnMain {
		t.Fatalf("expected main timeline to surface both aside fork (%v) and main-* fork (%v)", sawAsideOnMain, sawMainForkOnMain)
	}
}

type wsDigestingClient struct{}

func (wsDigestingClient) GenerateContentStream(
	_ context.Context,
	_ thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		if strings.Contains(b.Rules.Persona, "[FORMATTING]: You MUST reply with ONLY a JSON object") {
			if strings.Contains(b.Trajectory.Catalyst.Content, "ASIDE_NOTE_Q") {
				yield(llm.StreamChunk{
					Text: `{"thought":"Aside","digests":[{"topic_name":"Aside Note","tags":["aside"],"summary":"Aside summary"}]}`,
				}, nil)
				return
			}
			yield(llm.StreamChunk{
				Text: `{"thought":"Main","digests":[{"topic_name":"Ur III Administration","tags":["sumerian"],"summary":"Main digest body"}]}`,
			}, nil)
			return
		}
		yield(llm.StreamChunk{Text: "Model reply"}, nil)
	}
}

func TestServer_StreamsDigestsUpsertedInlineAndExcludesAsideDigestsFromSyncHistory(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	dm := session.NewDigestManager(logger, wsDigestingClient{}, session.DigestConfig{
		BackgroundPrompt: "Tags: {{.ExistingTags}}\nEvents:\n{{.TargetWindow}}",
	})
	env := newWSTestEnv(t, wsTestOptions{
		chatTitle: "Live Digest Stream Chat",
		client:    wsDigestingClient{},
		digestMgr: dm,
	})
	ws := env.DialWS()

	var liveUpserted *pb.DigestsUpserted
	for turnIdx := 1; turnIdx <= 6; turnIdx++ {
		ws.Send(&pb.WSEvent{
			Payload: &pb.WSEvent_SubmitPrompt{
				SubmitPrompt: &pb.SubmitPrompt{
					SpaceId: env.spaceID,
					ChatId:  env.chatID,
					Text:    "Turn prompt",
				},
			},
		})
		turnDone := false
		for !turnDone {
			ev := ws.ReadNext()
			if up := ev.GetDigestsUpserted(); up != nil {
				liveUpserted = up
			}
			if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "manager" && te.GetEvent().GetType() == "turn_complete" {
				turnDone = true
			}
		}
	}

	for liveUpserted == nil {
		if up := ws.ReadNext().GetDigestsUpserted(); up != nil {
			liveUpserted = up
		}
	}

	if len(liveUpserted.Digests) != 1 ||
		liveUpserted.Digests[0].Title != "Ur III Administration" ||
		liveUpserted.Digests[0].Kind != pb.DigestKind_DIGEST_KIND_MAIN {
		t.Fatalf("expected inline DigestsUpserted with DIGEST_KIND_MAIN, got %+v", liveUpserted)
	}

	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_StartAside{
			StartAside: &pb.StartAside{SpaceId: env.spaceID, ChatId: env.chatID, InitialPrompt: "ASIDE_NOTE_Q"},
		},
	})
	var asideBranch string
	var asideTurnDone bool
	for asideBranch == "" || !asideTurnDone {
		ev := ws.ReadNext()
		if st := ev.GetAsideStarted(); st != nil {
			asideBranch = st.AsideBranch
		}
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "aside" && te.GetEvent().GetType() == "aside_turn_complete" {
			asideTurnDone = true
		}
	}

	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_RejoinAside{
			RejoinAside: &pb.RejoinAside{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				AsideBranch: asideBranch,
				Mode:        pb.BranchJoinMode_BRANCH_JOIN_MODE_ASIDE_DIGEST,
			},
		},
	})
	var rejoined *pb.AsideRejoined
	for rejoined == nil {
		if r := ws.ReadNext().GetAsideRejoined(); r != nil {
			rejoined = r
		}
	}
	if len(rejoined.Digests) != 1 || rejoined.Digests[0].Kind != pb.DigestKind_DIGEST_KIND_ASIDE {
		t.Fatalf("expected AsideRejoined digest to carry DIGEST_KIND_ASIDE, got %+v", rejoined.Digests)
	}

	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadHistory{
			LoadHistory: &pb.LoadHistory{SpaceId: env.spaceID, ChatId: env.chatID, Limit: 20},
		},
	})
	var hist *pb.SyncHistory
	for hist == nil {
		if sh := ws.ReadNext().GetSyncHistory(); sh != nil {
			hist = sh
		}
	}
	if len(hist.Digests) != 1 {
		t.Fatalf("expected SyncHistory.Digests to exclude 'aside' digests and contain 1 'main' digest, got %+v", hist.Digests)
	}
	for _, d := range hist.Digests {
		if d.Kind != pb.DigestKind_DIGEST_KIND_MAIN || d.Title == "Aside Note" {
			t.Errorf("unexpected aside digest leaked into SyncHistory.Digests: %+v", d)
		}
	}
}

func TestServer_RecoversOrphanedRunningFlowOnLoadHistoryAndResolvesOverWS(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	env := newWSTestEnv(t, wsTestOptions{
		chatTitle: "Orphan Recovery Chat",
		versionerFactory: func(repoRoot string) workbench.Versioner {
			return gitwb.NewGoGitEngine(repoRoot, true)
		},
		inspectorFactory: func(repoRoot string) workbench.Inspector {
			return gitwb.NewGoGitInspector(repoRoot)
		},
	})

	chatSess, err := env.turnMgr.GetSession(env.ctx, env.spaceID, env.chatID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	mainAddr := chatSess.GetActiveAddress()
	svc := env.svcMgr.GetService(env.spaceID)

	// 1. Seed a live candidate branch in Git as if a flow paused before server restart
	candID := "cand-shuruppak-orphan"
	sb, err := svc.SpawnSandbox(env.ctx, env.chatID, candID)
	if err != nil {
		t.Fatalf("SpawnSandbox failed: %v", err)
	}
	if err := sb.WriteFile(env.ctx, "docs/part-1.md", []byte("# Shuruppak Part 1\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sb.ApplyDraft(env.ctx, "feat: part 1"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb.DeliverForReview(env.ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	_ = sb.TearDown(env.ctx)

	// 2. Seed a RUNNING flow_lifecycle node + durable manual-review gate node in BadgerDB
	flowUUID := uuid.NewV7()
	flowName := thinkgraph.FlowSubGraphName(flowUUID)
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: env.spaceID,
		ChatID:    env.chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    flowName,
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowUUID},
		},
	}
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	diamond := topology.NewDiamondObserver(logger, broadcaster, mainAddr, flowAddr, flowUUID)
	if err := diamond.StartFlow(env.ctx, uuid.NewV7(), flows.FlowContext{
		FlowID:      flowName,
		SpaceID:     env.spaceID,
		FlowSummary: "Shuruppak edition",
	}, nil); err != nil {
		t.Fatalf("StartFlow failed: %v", err)
	}
	if err := diamond.LifecycleNode().SetRunning(env.ctx, "Awaiting candidate branch review...", []flows.AgentRecord{
		{
			AgentID:     "agent-1",
			CandidateID: candID,
			Passed:      true,
			BaseRef:     "main",
			TargetRef:   "candidate/" + candID,
		},
	}, nil); err != nil {
		t.Fatalf("SetRunning failed: %v", err)
	}
	if err := diamond.PromptManualReview(env.ctx, uuid.NewV7(), nil, candID); err != nil {
		t.Fatalf("PromptManualReview failed: %v", err)
	}

	// 3. Connect fresh WS client and send LoadHistory -> must recover and prompt RequestReview
	ws := env.DialWS()
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadHistory{
			LoadHistory: &pb.LoadHistory{SpaceId: env.spaceID, ChatId: env.chatID, Limit: 20},
		},
	})

	var gotSyncHistory bool
	var gotReview *pb.RequestReview
	for i := 0; i < 12 && (!gotSyncHistory || gotReview == nil); i++ {
		ev := ws.ReadNext()
		if ev.GetSyncHistory() != nil {
			gotSyncHistory = true
		}
		if rr := ev.GetRequestReview(); rr != nil {
			gotReview = rr
		}
	}
	if !gotSyncHistory || gotReview == nil || len(gotReview.Candidates) != 1 || gotReview.Candidates[0].CandidateId != candID {
		t.Fatalf("expected SyncHistory and recovered RequestReview for %s, gotSync=%v review=%+v", candID, gotSyncHistory, gotReview)
	}

	// 4. Accept the recovered candidate over WebSocket and verify Git merge + COMPLETED flow update
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_ReviewDecision{
			ReviewDecision: &pb.ReviewDecision{
				Branch:   "candidate/" + candID,
				Accepted: true,
				Reason:   "Merge recovered Shuruppak draft",
			},
		},
	})

	var completedFlow *pb.FlowExecution
	var gotTurnComplete bool
	for i := 0; i < 12 && (completedFlow == nil || !gotTurnComplete); i++ {
		ev := ws.ReadNext()
		if sge := ev.GetStreamedGraphEvent(); sge != nil {
			if fe := sge.GetEvent().GetFlowExecution(); fe != nil && fe.Status == pb.FlowStatus_FLOW_STATUS_COMPLETED {
				completedFlow = fe
			}
		}
		if te := ev.GetTelemetryEvent(); te != nil && te.GetEvent().GetType() == "turn_complete" {
			gotTurnComplete = true
		}
	}
	if completedFlow == nil {
		t.Fatalf("expected streamed COMPLETED FlowExecution after accepting recovered candidate")
	}

	mergedPath := filepath.Join(svc.WorkbenchDirectory(env.spaceID), "docs", "part-1.md")
	if _, err := os.Stat(mergedPath); err != nil {
		t.Errorf("expected merged file %s on main after accepting recovered candidate: %v", mergedPath, err)
	}

	st, err := svc.Explorer(env.spaceID).Status(env.ctx, "main")
	if err != nil || len(st.ActiveCandidates) != 0 {
		t.Errorf("expected 0 active candidate branches after recovery merge, got %+v (err=%v)", st.ActiveCandidates, err)
	}
}

type wsOverrideCapturingClient struct {
	capturedSpecs   []thinkstate.ModelSpec
	capturedBundles []cognition.ThinkBundle
}

func (c *wsOverrideCapturingClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	b cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedBundles = append(c.capturedBundles, b)
	return func(yield func(llm.StreamChunk, error) bool) {
		yield(llm.StreamChunk{Text: "Override reply"}, nil)
	}
}

func TestServer_WebSocketSubmitPromptThreadsContextStrategyModelOverrideAndDigestApproval(t *testing.T) {
	client := &wsOverrideCapturingClient{}
	env := newWSTestEnv(t, wsTestOptions{
		chatTitle: "WS Strategy Override Chat",
		client:    client,
	})

	// Enable pre-flight context review gate + seed a sticky digest so RetainedDigestIndices can prune it
	if err := env.svcMgr.UpdateSpaceSettings(env.spaceID, func(s *thinkspace.SpaceSettings) {
		s.ReviewPolicy.Active = true
		s.ReviewPolicy.MinTokens = 1
		s.ReviewPolicy.IncludePersona = true
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}
	svc := env.svcMgr.GetService(env.spaceID)
	chatAddr := &thinkgraph.ChatAddress{ProjectID: env.spaceID, ChatID: env.chatID}
	if err := svc.Dispatcher().SaveDigest(env.ctx, chatAddr, thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Prunable sticky digest",
		IsSticky: true,
	}); err != nil {
		t.Fatalf("SaveDigest failed: %v", err)
	}

	ws := env.DialWS()
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_SubmitPrompt{
			SubmitPrompt: &pb.SubmitPrompt{
				SpaceId:          env.spaceID,
				ChatId:           env.chatID,
				RoleOverride:     "chat",
				ContextStrategy:  pb.ContextStrategy_CONTEXT_STRATEGY_SHORT,
				ModelOverride:    "gemini-4-carbon",
				ThinkingOverride: "max",
				Text:             "Verify strategy + digest gate over WS",
			},
		},
	})

	var gotPreview *pb.PreviewContext
	for i := 0; i < 15 && gotPreview == nil; i++ {
		if pc := ws.ReadNext().GetPreviewContext(); pc != nil {
			gotPreview = pc
		}
	}
	if gotPreview == nil || len(gotPreview.LongTermMemory) < 2 {
		t.Fatalf("expected PreviewContext with >=2 LongTermMemory entries, got %+v", gotPreview)
	}

	// Retain ONLY index 1 (horizon metadata), dropping index 0 ("Prunable sticky digest")
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_ApproveContext{
			ApproveContext: &pb.ApproveContext{
				Approved:              true,
				RetainedDigestIndices: []int32{1},
			},
		},
	})

	turnComplete := false
	for i := 0; i < 20 && !turnComplete; i++ {
		ev := ws.ReadNext()
		if te := ev.GetTelemetryEvent(); te != nil && te.Channel == "manager" && te.GetEvent().GetType() == "turn_complete" {
			turnComplete = true
		}
	}
	if !turnComplete {
		t.Fatalf("timed out waiting for turn_complete")
	}

	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0].Name != "gemini-4-carbon" || client.capturedSpecs[0].Thinking != "max" {
		t.Fatalf("expected ModelOverride gemini-4-carbon (max), got %+v", client.capturedSpecs)
	}
	if client.capturedBundles[0].ContextStrategy != "short" {
		t.Errorf("expected ContextStrategy 'short', got %q", client.capturedBundles[0].ContextStrategy)
	}
	if len(client.capturedBundles[0].Trajectory.StableMemory) != 0 {
		t.Errorf("expected index-0 sticky digest pruned via RetainedDigestIndices, got %v", client.capturedBundles[0].Trajectory.StableMemory)
	}
}

func TestServer_LoadHistoryBindsBrokerUpfrontAndStreamsColdHydrationTelemetry(t *testing.T) {
	env := newWSTestEnv(t, wsTestOptions{
		chatTitle: "Cold Startup Telemetry Chat",
	})

	// Seed an event directly onto disk FileLedger and wipe BadgerDB to simulate a cold server boot.
	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	if err := env.svcMgr.UpdateChatMeta(env.spaceID, env.chatID, func(m *thinkspace.ChatMeta) {
		m.BranchGraphIDs = map[string]string{thinkgraph.MainSubGraphName: mainGID.String()}
	}); err != nil {
		t.Fatalf("UpdateChatMeta failed: %v", err)
	}
	addr := &thinkgraph.ChatAddress{
		ProjectID: env.spaceID,
		ChatID:    env.chatID,
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}
	diskLedger := thinkgraph.NewFileLedger(100, env.svcMgr.WorkspaceRoot())
	seedEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Cold disk prompt")
	seedEv.GraphID = mainGID
	if err := diskLedger.AppendEvent(env.ctx, addr, seedEv); err != nil {
		t.Fatalf("diskLedger.AppendEvent failed: %v", err)
	}
	if err := env.svcMgr.GraphRepository().ClearChatGraph(env.ctx, addr); err != nil {
		t.Fatalf("ClearChatGraph failed: %v", err)
	}

	ws := env.DialWS()
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadHistory{
			LoadHistory: &pb.LoadHistory{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				Limit:       20,
				DigestLimit: 10,
			},
		},
	})

	var frameOrder []string
	var synced *pb.SyncHistory
	for i := 0; i < 6 && synced == nil; i++ {
		ev := ws.ReadNext()
		switch {
		case ev.GetChatRuntimeState() != nil:
			frameOrder = append(frameOrder, "runtime_state")
		case ev.GetTelemetryEvent() != nil:
			frameOrder = append(frameOrder, "telemetry:"+ev.GetTelemetryEvent().GetEvent().GetType())
		case ev.GetSyncHistory() != nil:
			frameOrder = append(frameOrder, "sync_history")
			synced = ev.GetSyncHistory()
		}
	}

	if synced == nil || len(synced.RecentEvents) != 1 || synced.RecentEvents[0].Id != seedEv.ID.String() {
		t.Fatalf("expected cold-hydrated SyncHistory with seeded event, got %+v", synced)
	}
	wantOrder := []string{"runtime_state", "telemetry:session_hydrating", "sync_history"}
	if strings.Join(frameOrder, ",") != strings.Join(wantOrder, ",") {
		t.Errorf("expected cold activation frame order %v, got %v", wantOrder, frameOrder)
	}

	// Second load_history on warm BadgerDB emits zero session_hydrating telemetry.
	ws.Send(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadHistory{
			LoadHistory: &pb.LoadHistory{
				SpaceId:     env.spaceID,
				ChatId:      env.chatID,
				Limit:       20,
				DigestLimit: 10,
			},
		},
	})
	warmEv := ws.ReadNext()
	if warmEv.GetSyncHistory() == nil {
		t.Errorf("expected immediate SyncHistory without hydration telemetry on warm repeat, got %+v", warmEv)
	}
}