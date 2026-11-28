package turn_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestWaveReviewStep_MechanicalMergeCherryPickReworkAndMainTimelineMilestone(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svc := svcManager.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-wave-rev",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	wbDir := svc.WorkbenchDirectory("golang")
	if err := os.MkdirAll(filepath.Join(wbDir, "src"), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	goMod := strings.Join([]string{"module example.com/waverev", "", "go 1.24", ""}, "\n")
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte(goMod), 0644); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}
	if _, err := svc.Checkpoint(ctx, parentAddr, "seed go.mod"); err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}

	cfg := thinkstate.Config{
		Name: "golang",
		Toolchain: thinkstate.ToolchainConfig{
			MarkerFiles: []string{"go.mod"},
			Verify:      []string{"go build ./...", "go test ./..."},
		},
		Roles: thinkstate.RolesConfig{
			Manager:      thinkstate.ManagerConfig{Family: "gemini", Model: "gemini-4-carbon", Thinking: "high"},
			WaveReviewer: thinkstate.RoleConfig{Family: "gemini", Model: "gemini-4-carbon", Thinking: "high", SystemPrompt: "Audit wave."},
			Worker:       thinkstate.WorkerConfig{Family: "gemini", Model: "gemini-4-hydrogen", Thinking: "medium"},
		},
	}
	cfg.ApplyDefaults()
	goSpace := golang.New(cfg)

	registry := config.NewRegistry()
	registry.RegisterThinkState("golang", goSpace)
	registry.RegisterConfig("golang", cfg)

	// Spawn 2 real Git candidate branches: cand-1101 (clean tasks pkg) and cand-2013 (flawed broker pkg)
	tasksCode := strings.Join([]string{"package tasks", "", "func Ready() bool { return true }", ""}, "\n")
	sb1, _ := svc.SpawnSandbox(ctx, parentAddr.ChatID, "cand-1101")
	_ = sb1.WriteFile(ctx, "src/tasks/tasks.go", []byte(tasksCode))
	_ = sb1.ApplyDraft(ctx, "feat: tasks")
	_ = sb1.DeliverForReview(ctx)
	_ = sb1.TearDown(ctx)

	brokerCode := strings.Join([]string{"package broker", "", "func BadCoupling() {}", ""}, "\n")
	sb2, _ := svc.SpawnSandbox(ctx, parentAddr.ChatID, "cand-2013")
	_ = sb2.WriteFile(ctx, "src/broker/broker.go", []byte(brokerCode))
	_ = sb2.ApplyDraft(ctx, "feat: broker")
	_ = sb2.DeliverForReview(ctx)
	_ = sb2.TearDown(ctx)

	cand1 := flows.Candidate{
		ID:      "cand-1101",
		AgentID: "wp-tasks",
		Passed:  true,
		Files:   map[string]string{"src/tasks/tasks.go": tasksCode},
	}
	cand2 := flows.Candidate{
		ID:      "cand-2013",
		AgentID: "wp-broker",
		Passed:  true,
		Files:   map[string]string{"src/broker/broker.go": brokerCode},
	}

	tracker := turn.NewCandidateTracker(svc, parentAddr)
	tracker.RegisterCandidate(cand1)
	tracker.RegisterCandidate(cand2)

	// Carbon wave_reviewer calls adjudicate_wave: cherry-picks cand-1101 and flags wp-broker for rework!
	client := &toolInspectingModelClient{
		responses: []llm.StreamChunk{
			{
				ToolCalls: []llm.ToolCall{{
					Name: "adjudicate_wave",
					Args: map[string]any{
						"rationale":         "cand-1101 is idiomatic and verified; cand-2013 violated facade boundaries.",
						"milestone_summary": "Phase 1 merged `wp-tasks`; `wp-broker` sent back for facade decoupling.",
						"file_selections": []any{
							map[string]any{
								"candidate_id": "cand-1101",
								"paths":        []any{"src/tasks/tasks.go"},
							},
						},
						"rework_packages": []any{
							map[string]any{
								"package_id":        "wp-broker",
								"base_candidate_id": "cand-2013",
								"critique":          "Decouple broker from transport types.",
							},
						},
					},
				}},
			},
		},
	}

	turnExecutor := turn.NewTurnExecutor(logger, client, svc)
	assembler := turn.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
	sess := &stubSessionState{thinkState: "golang", branch: "main"}
	ui := &teTestUI{}

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-wave-rev",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.EpicSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixEpic, UUID: flowID},
		},
	}

	step := turn.NewWaveReviewStep(logger, sess, registry, svc, assembler, turnExecutor, nil, tracker, nil, ui, ui)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Candidates: []flows.Candidate{cand1, cand2},
			EpicPlan: &flows.EpicGraphPlan{
				Goal: "Tasks & Broker",
				Packages: []flows.WorkPackage{
					{ID: "wp-tasks", Title: "Tasks", Instruction: "Write tasks", Status: flows.WorkPackageCompleted},
					{ID: "wp-broker", Title: "Broker", Instruction: "Write broker", Status: flows.WorkPackageCompleted},
				},
			},
		},
	}, flows.FlowDirective{
		StepID: "review_wave_0",
		Action: flows.ActionReviewWave,
		WaveReview: &flows.WaveReviewSpec{
			WaveIndex:              1,
			CompletedPackageIDs:    []string{"wp-tasks", "wp-broker"},
			CandidateIDs:           []string{"cand-1101", "cand-2013"},
			Prompt:                 "Review Phase 1 and summarize.",
			StreamMilestoneSummary: true,
		},
	})
	if err != nil {
		t.Fatalf("WaveReviewStep.Execute failed: %v", err)
	}

	if client.capturedSpecs[0].Name != "gemini-4-carbon" || client.capturedSpecs[0].Thinking != "high" {
		t.Errorf("expected wave_reviewer ModelSpec gemini-4-carbon (high), got %+v", client.capturedSpecs[0])
	}
	if out.AssembledCandidate == nil || !out.AssembledCandidate.Passed {
		t.Fatalf("expected verified cherry-picked AssembledCandidate, got %+v", out.AssembledCandidate)
	}
	if out.WaveReview == nil || len(out.WaveReview.ReworkPackages) != 1 || out.WaveReview.ReworkPackages[0].PackageID != "wp-broker" {
		t.Fatalf("expected wp-broker rework verdict, got %+v", out.WaveReview)
	}
	if out.NodeID == uuid.Nil() {
		t.Fatalf("expected main-timeline milestone NodeID to be returned")
	}

	// Accept the adjudicated branch via ResolutionStep -> only src/tasks/tasks.go lands on main!
	resStep := turn.NewResolutionStepWithService(tracker, svc)
	if _, err := resStep.Execute(ctx, &flows.ExecutionContext{ParentAddress: parentAddr}, flows.FlowDirective{
		StepID: "resolve_wave_0",
		Action: flows.ActionResolve,
		Resolution: &flows.ResolutionSpec{
			CandidateIDs: []string{out.AssembledCandidate.ID},
			Accept:       true,
			Reason:       "Merge adjudicated wave 1",
		},
	}); err != nil {
		t.Fatalf("ResolutionStep failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(wbDir, "src", "tasks", "tasks.go")); err != nil {
		t.Errorf("expected cherry-picked src/tasks/tasks.go on main: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wbDir, "src", "broker", "broker.go")); !os.IsNotExist(err) {
		t.Errorf("expected reworked src/broker/broker.go NOT to land on main")
	}

	mainTimeline, err := graphDB.GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
	if err != nil {
		t.Fatalf("GetSubGraphTimeline failed: %v", err)
	}
	foundSummary := false
	for _, n := range mainTimeline {
		if n.ID == out.NodeID && n.Type == thinkgraph.EventModel && strings.Contains(n.Content, "Phase 1 merged `wp-tasks`") {
			foundSummary = true
			break
		}
	}
	if !foundSummary {
		t.Errorf("expected wave_reviewer milestone conclusion persisted on main timeline")
	}
}
