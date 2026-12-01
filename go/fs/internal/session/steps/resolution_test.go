package steps_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestResolutionStep_AcceptRejectAndFinalizeRest(t *testing.T) {
	ctx := context.Background()
	versioner := &ctMockVersioner{}
	svc := newTestWorkspaceService(t, versioner, "golang")
	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "c1",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	tracker := candidate.NewCandidateTracker(svc, chatAddr)
	tracker.RegisterCandidate(flows.Candidate{ID: "cand-winner"})
	tracker.RegisterCandidate(flows.Candidate{ID: "cand-loser"})

	step := steps.NewResolutionStep(tracker)
	if step.Action() != flows.ActionResolve {
		t.Fatalf("expected ActionResolve, got %s", step.Action())
	}

	out, err := step.Execute(ctx, &flows.ExecutionContext{}, flows.FlowDirective{
		StepID: "resolve-step",
		Action: flows.ActionResolve,
		Resolution: &flows.ResolutionSpec{
			CandidateIDs: []string{"cand-winner"},
			Accept:       true,
			Reason:       "Selected winner",
			FinalizeRest: true,
		},
	})
	if err != nil {
		t.Fatalf("ResolutionStep.Execute failed: %v", err)
	}
	if !out.Resolved {
		t.Errorf("expected StepOutcome.Resolved to be true")
	}
	if len(versioner.accepted) != 1 || versioner.accepted[0] != "cand-winner" {
		t.Errorf("expected cand-winner to be accepted, got %v", versioner.accepted)
	}
	if versioner.rejected["cand-loser"] != "Flow finalized" {
		t.Errorf("expected cand-loser to be finalized/rejected, got %+v", versioner.rejected)
	}
}

func TestResolutionStep_MergesDisjointMultiCandidateWaveOnGoGitEngine(t *testing.T) {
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

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-wave-merge",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, chatAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	sb1, err := svc.SpawnSandbox(ctx, chatAddr.ChatID, "cand-wp-1")
	if err != nil {
		t.Fatalf("SpawnSandbox(cand-wp-1) failed: %v", err)
	}
	_ = sb1.WriteFile(ctx, "src/pkg1/a.go", []byte("package pkg1\nfunc A() {}\n"))
	_ = sb1.ApplyDraft(ctx, "feat: wp-1")
	_ = sb1.DeliverForReview(ctx)
	_ = sb1.TearDown(ctx)

	sb2, err := svc.SpawnSandbox(ctx, chatAddr.ChatID, "cand-wp-2")
	if err != nil {
		t.Fatalf("SpawnSandbox(cand-wp-2) failed: %v", err)
	}
	_ = sb2.WriteFile(ctx, "src/pkg2/b.go", []byte("package pkg2\nfunc B() {}\n"))
	_ = sb2.ApplyDraft(ctx, "feat: wp-2")
	_ = sb2.DeliverForReview(ctx)
	_ = sb2.TearDown(ctx)

	tracker := candidate.NewCandidateTracker(svc, chatAddr)
	tracker.RegisterCandidate(flows.Candidate{
		ID:      "cand-wp-1",
		AgentID: "wp-1",
		Passed:  true,
		Files:   map[string]string{"src/pkg1/a.go": "package pkg1\nfunc A() {}\n"},
	})
	tracker.RegisterCandidate(flows.Candidate{
		ID:      "cand-wp-2",
		AgentID: "wp-2",
		Passed:  true,
		Files:   map[string]string{"src/pkg2/b.go": "package pkg2\nfunc B() {}\n"},
	})

	step := steps.NewResolutionStepWithService(tracker, svc)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: chatAddr,
		State:         flows.FlowState{WaveIndex: 0},
	}, flows.FlowDirective{
		StepID: "resolve_wave_0",
		Action: flows.ActionResolve,
		Resolution: &flows.ResolutionSpec{
			CandidateIDs: []string{"cand-wp-1", "cand-wp-2"},
			Accept:       true,
			Reason:       "Merged wave 1",
		},
	})
	if err != nil {
		t.Fatalf("ResolutionStep(multi-candidate wave) failed: %v", err)
	}
	if !out.Resolved {
		t.Errorf("expected Resolved=true")
	}

	wbDir := svc.WorkbenchDirectory("golang")
	if _, err := os.Stat(filepath.Join(wbDir, "src", "pkg1", "a.go")); err != nil {
		t.Errorf("expected src/pkg1/a.go from cand-wp-1 to be preserved on main: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wbDir, "src", "pkg2", "b.go")); err != nil {
		t.Errorf("expected src/pkg2/b.go from cand-wp-2 to be preserved on main: %v", err)
	}
}
