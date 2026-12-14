package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dgraph-io/badger/v4"
	"google.golang.org/protobuf/encoding/protojson"
	"uuid"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestServer_RecoversOrphanedRunningFlowOnLoadHistoryAndResolvesOverWS(t *testing.T) {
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

	svcMgr := thinkspace.NewServiceManager(logger, baseRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svcMgr.SetInspectorFactory(func(repoRoot string) workbench.Inspector {
		return gitwb.NewGoGitInspector(repoRoot)
	})

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	if err := svcMgr.UpdateSpaceState(spaceID, func(s *thinkspace.SpaceState) { s.ThinkState = "golang" }); err != nil {
		t.Fatalf("UpdateSpaceState failed: %v", err)
	}
	meta, err := svcMgr.CreateChat(ctx, spaceID, "Orphan Recovery Chat")
	if err != nil {
		t.Fatalf("CreateChat failed: %v", err)
	}
	chatID := meta.ID

	turnMgr := session.NewManager(logger, reg, svcMgr, &mockModelClient{}, &dummyFlow{}, nil)
	chatSess, err := turnMgr.GetSession(ctx, spaceID, chatID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	mainAddr := chatSess.GetActiveAddress()
	svc := svcMgr.GetService(spaceID)

	// 1. Seed a live candidate branch in Git as if a flow paused before server restart
	candID := "cand-shuruppak-orphan"
	sb, err := svc.SpawnSandbox(ctx, chatID, candID)
	if err != nil {
		t.Fatalf("SpawnSandbox failed: %v", err)
	}
	if err := sb.WriteFile(ctx, "docs/part-1.md", []byte("# Shuruppak Part 1\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if err := sb.ApplyDraft(ctx, "feat: part 1"); err != nil {
		t.Fatalf("ApplyDraft failed: %v", err)
	}
	if err := sb.DeliverForReview(ctx); err != nil {
		t.Fatalf("DeliverForReview failed: %v", err)
	}
	_ = sb.TearDown(ctx)

	// 2. Seed a RUNNING flow_lifecycle node + durable manual-review gate node in BadgerDB
	flowUUID := uuid.NewV7()
	flowName := thinkgraph.FlowSubGraphName(flowUUID)
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph: thinkgraph.SubGraph{
			Name:    flowName,
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowUUID},
		},
	}
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	diamond := topology.NewDiamondObserver(logger, broadcaster, mainAddr, flowAddr, flowUUID)
	if err := diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{
		FlowID:      flowName,
		SpaceID:     spaceID,
		FlowSummary: "Shuruppak edition",
	}, nil); err != nil {
		t.Fatalf("StartFlow failed: %v", err)
	}
	if err := diamond.LifecycleNode().SetRunning(ctx, "Awaiting candidate branch review...", []flows.AgentRecord{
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
	if err := diamond.PromptManualReview(ctx, uuid.NewV7(), nil, candID); err != nil {
		t.Fatalf("PromptManualReview failed: %v", err)
	}

	// 3. Boot a fresh Server (simulating server restart with empty in-memory ChatBrokers)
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

	// Read initial availableSpaces handshake
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("reading handshake failed: %v", err)
	}

	// Send protojson LoadHistory
	loadHistBytes, _ := protojson.Marshal(&pb.WSEvent{
		Payload: &pb.WSEvent_LoadHistory{
			LoadHistory: &pb.LoadHistory{SpaceId: spaceID, ChatId: chatID, Limit: 20},
		},
	})
	if err := conn.Write(ctx, websocket.MessageText, loadHistBytes); err != nil {
		t.Fatalf("writing loadHistory failed: %v", err)
	}

	// Expect syncHistory + ChatRuntimeState transitions followed by automatic protojson requestReview
	var gotSyncHistory bool
	var gotReview *pb.RequestReview
	for i := 0; i < 12 && (!gotSyncHistory || gotReview == nil); i++ {
		_, raw, readErr := conn.Read(ctx)
		if readErr != nil {
			t.Fatalf("reading ws frame %d failed: %v", i, readErr)
		}
		var ev pb.WSEvent
		if err := strictProtoUnmarshaler.Unmarshal(raw, &ev); err != nil {
			t.Fatalf("strict protojson decode failed: %v\nraw: %s", err, string(raw))
		}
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

	// 4. Accept the recovered candidate over WebSocket and verify Git merge + COMPLETED flow update + turn_complete
	decisionBytes, _ := protojson.Marshal(&pb.WSEvent{
		Payload: &pb.WSEvent_ReviewDecision{
			ReviewDecision: &pb.ReviewDecision{
				Branch:   "candidate/" + candID,
				Accepted: true,
				Reason:   "Merge recovered Shuruppak draft",
			},
		},
	})
	if err := conn.Write(ctx, websocket.MessageText, decisionBytes); err != nil {
		t.Fatalf("writing reviewDecision failed: %v", err)
	}

	var completedFlow *pb.FlowExecution
	var gotTurnComplete bool
	for i := 0; i < 12 && (completedFlow == nil || !gotTurnComplete); i++ {
		_, raw, readErr := conn.Read(ctx)
		if readErr != nil {
			t.Fatalf("reading post-decision frame failed: %v", readErr)
		}
		var ev pb.WSEvent
		if err := strictProtoUnmarshaler.Unmarshal(raw, &ev); err != nil {
			t.Fatalf("strict protojson decode failed: %v", err)
		}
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

	mergedPath := filepath.Join(svc.WorkbenchDirectory(spaceID), "docs", "part-1.md")
	if _, err := os.Stat(mergedPath); err != nil {
		t.Errorf("expected merged file %s on main after accepting recovered candidate: %v", mergedPath, err)
	}

	st, err := svc.Explorer(spaceID).Status(ctx, "main")
	if err != nil || len(st.ActiveCandidates) != 0 {
		t.Errorf("expected 0 active candidate branches after recovery merge, got %+v (err=%v)", st.ActiveCandidates, err)
	}
}
