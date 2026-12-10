package steps_test

import (
	"context"
	"iter"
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
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type cancelingDuringLLMClient struct {
	cancelFn context.CancelFunc
}

func (c *cancelingDuringLLMClient) GenerateContentStream(
	ctx context.Context,
	_ thinkstate.ModelSpec,
	_ cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	return func(yield func(llm.StreamChunk, error) bool) {
		if c.cancelFn != nil {
			c.cancelFn()
		}
		yield(llm.StreamChunk{}, ctx.Err())
	}
}

func TestStepsAudit_NilExecCtxGateSkipsBinaryInScoutAndTeardownSurvivesCanceledCtx(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svc := svcMgr.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-steps-audit",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}
	if err := svc.AppendUserPrompt(ctx, parentAddr, "Audit step edge cases"); err != nil {
		t.Fatalf("AppendUserPrompt failed: %v", err)
	}

	// 1. GateStep with nil execCtx must not panic.
	gateStep := steps.NewGateStep(flows.ActionGate, nil, nil, nil, nil, &spyGatekeeper{transitionAccept: true})
	if out, gErr := gateStep.Execute(ctx, nil, flows.FlowDirective{
		StepID: "gate-nil-ctx",
		Action: flows.ActionGate,
		Gate:   &flows.GateSpec{Kind: flows.GateKindApproval, Prompt: "Approve?"},
	}); gErr != nil || out.Approved == nil || !*out.Approved {
		t.Fatalf("expected GateStep with nil execCtx to succeed, out=%+v err=%v", out, gErr)
	}

	// 2. Binary file in workspace must be skipped by Scout while text file is materialized.
	wbDir := svc.WorkbenchDirectory("golang")
	if err := os.MkdirAll(filepath.Join(wbDir, "assets"), 0755); err != nil {
		t.Fatalf("MkdirAll(assets) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wbDir, "assets", "logo.png"), []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x0d, 0x0a}, 0644); err != nil {
		t.Fatalf("WriteFile(logo.png) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wbDir, "assets", "notes.txt"), []byte("Readable asset note\n"), 0644); err != nil {
		t.Fatalf("WriteFile(notes.txt) failed: %v", err)
	}
	if _, err := svc.Checkpoint(ctx, parentAddr, "seed binary and text assets"); err != nil {
		t.Fatalf("Checkpoint(assets) failed: %v", err)
	}

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	goCfg := thinkstate.Config{
		Name: "golang",
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{
				Model: "gemini-4-carbon",
				Tools: thinkstate.ToolsConfig{
					InspectWorkspace: thinkstate.ToolInspectWorkspaceConfig{Description: "Inspect workspace files"},
				},
			},
			Scout:      thinkstate.RoleConfig{Model: "gemini-4-neon"},
			Challenger: thinkstate.RoleConfig{Model: "gemini-4-hydrogen"},
			Worker:     thinkstate.WorkerConfig{Model: "gemini-4-hydrogen", PatchFormat: "ast_json"},
		},
		Challenge: thinkstate.ChallengeConfig{Enabled: true},
	}
	goCfg.ApplyDefaults()
	reg.RegisterConfig("golang", goCfg)
	reg.RegisterThinkState("golang", golang.New(goCfg))

	capClient := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{
				ToolCalls: []llm.ToolCall{{
					ID:   "call-scout-assets",
					Name: "inspect_workspace",
					Args: map[string]any{"question": "What readable notes are in assets?", "paths": []any{"assets"}},
				}},
			},
			{Text: "assets/notes.txt contains 'Readable asset note'."},
			{Text: "Verified: only notes.txt is readable text under assets/."},
		},
	}

	turnExec := turn.NewTurnExecutor(logger, capClient, svc)
	assembler := bundle.NewBundleAssemblerWithWorkspaceFS(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot, svc.WorkspaceFS)
	cogStep := steps.NewCognitionStep(logger, &stubSessionState{thinkState: "golang", branch: "main"}, reg, svc, assembler, nil, nil, turnExec, nil, nil)

	cogOut, err := cogStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		TurnID:        uuid.NewV7(),
	}, flows.FlowDirective{
		StepID: "mgr",
		Action: flows.ActionRunLLM,
		Cognition: &flows.CognitionSpec{
			Role:               "manager",
			TargetSubGraph:     "parent",
			AnticipateResponse: true,
			AllowTools:         true,
		},
	})
	if err != nil {
		t.Fatalf("CognitionStep(Scout binary filter) failed: %v", err)
	}
	if !strings.Contains(cogOut.Text, "notes.txt") {
		t.Errorf("unexpected manager output: %q", cogOut.Text)
	}
	if len(capClient.capturedBundles) != 3 {
		t.Fatalf("expected 3 LLM calls (manager -> scout -> manager), got %d", len(capClient.capturedBundles))
	}
	scoutWB := capClient.capturedBundles[1].Workbench
	if len(scoutWB) != 1 || scoutWB[0].Path != "assets/notes.txt" {
		t.Fatalf("expected Scout bundle to include ONLY text file assets/notes.txt (excluding binary logo.png), got %+v", scoutWB)
	}

	// 3. ChallengeStep cancelled mid-LLM call must still tear down its temporary sandbox via detached context.
	turnCtx, cancelFn := context.WithCancel(ctx)
	cancelExec := turn.NewTurnExecutor(logger, &cancelingDuringLLMClient{cancelFn: cancelFn}, svc)

	chalSpace := &scriptedChallengerSpace{
		ThinkState: golang.New(goCfg),
		ver:        &scriptedChallengeVerifier{},
	}
	reg.RegisterThinkState("golang", chalSpace)

	chalStep := steps.NewChallengeStep(logger, &chalSessionState{activeState: "golang"}, reg, svc, assembler, cancelExec, nil, nil, nil, nil, nil)
	_, cErr := chalStep.Execute(turnCtx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Candidates: []flows.Candidate{{
				ID:     "cand-cancel-cleanup",
				Passed: true,
				Files:  map[string]string{"src/pkg/x.go": "package pkg\nfunc X() int { return 1 }\n"},
			}},
		},
	}, flows.FlowDirective{StepID: "chal-cancel", Action: flows.ActionChallenge})
	if cErr == nil {
		t.Fatalf("expected error when ChallengeStep context is cancelled mid-execution")
	}

	// Ensure no leftover sandbox directories remain under .sandboxes/
	sandboxesDir := filepath.Join(wbDir, ".sandboxes")
	if entries, readErr := os.ReadDir(sandboxesDir); readErr == nil && len(entries) > 0 {
		t.Errorf("expected detached TearDown to remove temporary challenge sandbox even after context cancellation, leftover: %v", entries)
	}
}
