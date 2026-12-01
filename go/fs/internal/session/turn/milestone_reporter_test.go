package turn_test

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestExecuteParentMilestoneSummary_StreamsOnMainAndStripsWorkerConstraints(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &teTestChatEngine{}
	}, graphDB)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-milestone",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	cfg := thinkstate.Config{
		Name:         "golang",
		SystemPrompt: "Base Go rules.",
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{
				Model:        "carbon-architect",
				SystemPrompt: "You are the Lead Architect.",
			},
			Worker: thinkstate.WorkerConfig{
				Model:               "worker-flash",
				PatcherInstructions: "STRICT WORKER JSON PATCH INSTRUCTIONS",
			},
		},
	}
	cfg.ApplyDefaults()
	space := golang.New(cfg)

	client := &teTestModelClient{
		responses: []llm.StreamChunk{
			{Text: "Phase 1 (`wp-core`) complete: extracted interfaces and verified tests."},
		},
	}
	executor := turn.NewTurnExecutor(logger, client, svc)
	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), config.NewRegistry(), workspaceRoot)
	ui := &teTestUI{}
	parentID := uuid.NewV7()

	nodeID, summaryText, err := turn.ExecuteParentMilestoneSummary(ctx, assembler, executor, turn.ParentMilestoneSummaryRequest{
		ParentAddress:  parentAddr,
		ParentNodeID:   parentID,
		CatalystNodeID: uuid.NewV7(),
		RecipeRole:     "milestone_summary",
		ThinkStateName: "golang",
		Space:          space,
		Provenance:     config.ConfigProvenance{Scope: config.ConfigScopeSpace, RawYAML: "golang: {}"},
		ContextDigest:  "Epic Goal: Clean architecture",
		Prompt:         "Summarize Phase 1 completion and preview Phase 2.",
		Sink:           ui,
		Gatekeeper:     ui,
	})
	if err != nil {
		t.Fatalf("ExecuteParentMilestoneSummary failed: %v", err)
	}
	if nodeID == uuid.Nil() || !strings.Contains(summaryText, "Phase 1 (`wp-core`) complete") {
		t.Errorf("unexpected milestone output: id=%s text=%q", nodeID, summaryText)
	}
	if client.capturedModel != "carbon-architect" {
		t.Errorf("expected Manager model 'carbon-architect', got %q", client.capturedModel)
	}
	if client.capturedBundle.Rules.FormattingConstraints != "" {
		t.Errorf("expected worker FormattingConstraints to be stripped on milestone summary, got %q", client.capturedBundle.Rules.FormattingConstraints)
	}

	timeline, err := graphDB.GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
	if err != nil || len(timeline) != 1 {
		t.Fatalf("expected 1 persisted milestone EventModel node on main timeline, got %d (err=%v)", len(timeline), err)
	}
	if timeline[0].ID != nodeID || timeline[0].Edges["parent_id"] != parentID.String() {
		t.Errorf("unexpected persisted milestone node: %+v", timeline[0])
	}
}
