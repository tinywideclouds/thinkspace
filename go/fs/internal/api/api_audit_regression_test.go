package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func waitForPendingPrompt(t *testing.T, ctx context.Context, broker *api.ChatBroker) {
	t.Helper()
	for !broker.HasPendingPrompt() {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for broker to enter gate (HasPendingPrompt)")
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func TestChatBroker_ReviewEpicPlan_PreservesThinkStateAndRejectsInvalidTunedPlan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	broker := api.NewChatBroker(ctx, nil)
	origPlan := &flows.EpicGraphPlan{
		Goal: "Polyglot stack feature",
		Packages: []flows.WorkPackage{
			{
				ID:          "wp-backend",
				Title:       "Go Server",
				ThinkState:  "golang",
				Instruction: "Add endpoint",
				TargetFiles: []string{"go-server/src/api.go"},
				AgentCount:  1,
			},
			{
				ID:          "wp-frontend",
				Title:       "Angular View",
				ThinkState:  "angular",
				Instruction: "Add component",
				DependsOn:   []string{"wp-backend"},
				TargetFiles: []string{"angular-view/src/app.ts"},
				AgentCount:  1,
			},
		},
	}

	// 1. UI tunes AgentCount via protobuf round-trip (which omits ThinkState) -> ThinkState MUST be preserved!
	pbPlan := facade.MapEpicPlanToProto(origPlan)
	pbPlan.Packages[0].AgentCount = 2
	wireTuned := facade.MapEpicPlanFromProto(pbPlan)

	resCh := make(chan *flows.EpicGraphPlan, 1)
	go func() {
		_, merged, _ := broker.ReviewEpicPlan(origPlan)
		resCh <- merged
	}()
	waitForPendingPrompt(t, ctx, broker)
	broker.PushPlanReviewDecision(facade.PlanReviewDecision{
		Approved:  true,
		TunedPlan: wireTuned,
	})

	merged := <-resCh
	if merged == nil || merged.Packages[0].AgentCount != 2 {
		t.Fatalf("expected tuned AgentCount=2, got %+v", merged)
	}
	if merged.Packages[0].ThinkState != "golang" || merged.Packages[1].ThinkState != "angular" {
		t.Fatalf("ReviewEpicPlan lost ThinkState domain assignments after UI tuning: %+v", merged.Packages)
	}

	// 2. Malicious/invalid tunedPlan (path traversal or cycle) falls back safely to origPlan
	badTuned := origPlan.Clone()
	badTuned.Packages[0].TargetFiles = []string{"../../etc/passwd"}
	go func() {
		_, safeMerged, _ := broker.ReviewEpicPlan(origPlan)
		resCh <- safeMerged
	}()
	waitForPendingPrompt(t, ctx, broker)
	broker.PushPlanReviewDecision(facade.PlanReviewDecision{
		Approved:  true,
		TunedPlan: badTuned,
	})
	safeMerged := <-resCh
	if safeMerged == nil || safeMerged.Packages[0].TargetFiles[0] != "go-server/src/api.go" {
		t.Errorf("expected invalid tunedPlan to fall back to origPlan, got %+v", safeMerged)
	}
}

func TestContextRecipe_RoundTripsInTurnToolExchangesBitForBit(t *testing.T) {
	store := cognition.NewFileRecipeStore(t.TempDir())
	bundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{Persona: "Architect"},
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{ID: uuid.NewV7(), Role: "user", Content: "Inspect and plan"},
			InTurnEvents: []cognition.TrajectoryEvent{
				{
					Role:    "model",
					Content: "ToolCall inspect_workspace({\"paths\":[\"docs\"]})",
					ToolCall: &cognition.ToolCallRecord{
						ID:               "call-1",
						Name:             "inspect_workspace",
						Args:             map[string]any{"paths": []any{"docs"}},
						ThoughtSignature: []byte("encrypted-sig-bytes"),
					},
				},
				{
					Role:    "user",
					Content: "Found docs/spec.md",
					ToolResponse: &cognition.ToolResponseRecord{
						ID:     "call-1",
						Name:   "inspect_workspace",
						Output: "Found docs/spec.md",
					},
				},
			},
		},
	}

	rec, err := cognition.BuildRecipeFromBundle(store, cognition.RecipeTurnMeta{
		TargetNodeID: uuid.NewV7(),
		SubGraphName: "main",
		Role:         "manager",
		Model:        "gemini-4-carbon",
		Iteration:    1,
	}, bundle)
	if err != nil {
		t.Fatalf("BuildRecipeFromBundle failed: %v", err)
	}
	if rec.TokenSummary.InTurnTokens <= 0 {
		t.Errorf("expected positive InTurnTokens in RecipeTokenSummary, got %+v", rec.TokenSummary)
	}
	if err := store.SaveRecipe(rec); err != nil {
		t.Fatalf("SaveRecipe failed: %v", err)
	}

	loaded, err := store.LoadRecipe(rec.ID.String())
	if err != nil {
		t.Fatalf("LoadRecipe failed: %v", err)
	}
	reconstructed, err := cognition.ReconstructBundleFromRecipe(store, loaded)
	if err != nil {
		t.Fatalf("ReconstructBundleFromRecipe failed: %v", err)
	}
	if !reflect.DeepEqual(reconstructed.Trajectory.InTurnEvents, bundle.Trajectory.InTurnEvents) {
		t.Errorf("InTurnEvents mismatch after recipe reconstruction:\ngot:  %+v\nwant: %+v",
			reconstructed.Trajectory.InTurnEvents, bundle.Trajectory.InTurnEvents)
	}
}

func TestManagementAPI_ColdBootJITLedgerSyncAndPathSegmentGuards(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()

	// Write an event ONLY to FileLedger on disk
	diskLedger := thinkgraph.NewFileLedger(100, baseRoot)
	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	addr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "cold-chat",
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: mainGID},
	}
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Cold boot disk-only prompt")
	ev.GraphID = mainGID
	if err := diskLedger.AppendEvent(ctx, addr, ev); err != nil {
		t.Fatalf("diskLedger.AppendEvent failed: %v", err)
	}

	// Boot ManagementAPI with an EMPTY in-memory BadgerDB
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	coldGraph, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer coldGraph.Close()

	mgr := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return nil }, coldGraph)
	_ = mgr.UpdateChatMeta("golang", "cold-chat", func(m *thinkspace.ChatMeta) {})
	meta, _ := mgr.CreateChat(ctx, "golang", "temp")
	_ = meta
	_ = os.WriteFile(baseRoot+"/golang/chats/cold-chat/meta.json", []byte(`{"id":"cold-chat","name":"Cold","active_branch":"main","branch_graph_ids":{"main":"`+mainGID.String()+`"}}`), 0644)

	reg, _ := config.NewDefaultRegistry()
	mgmt := api.NewManagementAPI(reg, mgr, thinkspace.AppConfig{SupportedThinkStates: []string{"golang"}})
	mux := http.NewServeMux()
	mgmt.RegisterHandlers(mux)

	// 1. Cold-boot REST GET /events must JIT-sync from disk and return the prompt!
	req := httptest.NewRequest(http.MethodGet, "/api/spaces/golang/chats/cold-chat/events", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%s)", rr.Code, rr.Body.String())
	}
	var evList pb.GraphEventList
	if err := strictProtoUnmarshaler.Unmarshal(rr.Body.Bytes(), &evList); err != nil {
		t.Fatalf("decode GraphEventList failed: %v", err)
	}
	if len(evList.Events) != 1 || evList.Events[0].Id != ev.ID.String() {
		t.Errorf("expected cold-boot REST GET /events to JIT-sync disk event %s, got %+v", ev.ID, evList.Events)
	}

	// 2. Reserved or escaping chat_id must return 400 Bad Request
	badReq := httptest.NewRequest(http.MethodGet, "/api/spaces/golang/chats/configs/events", nil)
	badRR := httptest.NewRecorder()
	mux.ServeHTTP(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Errorf("expected 400 Bad Request for reserved chat_id 'configs', got %d", badRR.Code)
	}
}
