package steps_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type scoutSessionWithSysAddr struct {
	*stubSessionState
	sysAddr *thinkgraph.ChatAddress
}

func (s *scoutSessionWithSysAddr) GetSystemAddress() *thinkgraph.ChatAddress {
	return s.sysAddr
}

func TestWorkspaceScout_MissingPathFastReturnIgnoredAndBinaryFilesAndCanonicalSystemSubGraph(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &teTestChatEngine{}
	}, graphDB)
	svc := svcMgr.GetService("epic-nodes")

	parentAddr := &thinkgraph.ChatAddress{
		ProjectID: "epic-nodes",
		ChatID:    "chat-scout-1",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	sysAddr := &thinkgraph.ChatAddress{
		ProjectID: "epic-nodes",
		ChatID:    "chat-scout-1",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.SystemSubGraphName, GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixSystem)},
	}
	if err := svc.InitializeChat(ctx, parentAddr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}
	_ = svc.AppendUserPrompt(ctx, parentAddr, "Inspect workspace")

	wbDir := svc.WorkbenchDirectory("epic-nodes")
	seedFiles := map[string][]byte{
		"docs/hittites/song-of-release/deer.md": []byte("# The Greedy Deer\n"),
		"assets/logo.png":                       {0x89, 0x50, 0x4e, 0x47, 0x00, 0x0d, 0x0a},
		".env":                                  []byte("SECRET_ENV=never-read"),
		".git/config":                           []byte("SECRET_GIT=never-read"),
		"chats/chat-scout-1/meta.json":          []byte(`{"secret":"never-read"}`),
	}
	for rel, content := range seedFiles {
		full := filepath.Join(wbDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		if err := os.WriteFile(full, content, 0644); err != nil {
			t.Fatalf("WriteFile(%s) failed: %v", rel, err)
		}
	}

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	// 1. Missing path ("docs/hurrians") returns deterministic directory hint WITHOUT calling the Scout LLM
	zeroScoutClient := &toolInspectingModelClient{
		responses: []llm.StreamChunk{
			{
				ToolCalls: []llm.ToolCall{{
					Name: "inspect_workspace",
					Args: map[string]any{
						"question": "Does docs/hurrians exist?",
						"paths":    []any{"docs/hurrians"},
					},
				}},
			},
			{Text: "No docs/hurrians folder exists yet; only docs/hittites/song-of-release."},
		},
	}

	turnExec1 := turn.NewTurnExecutor(logger, zeroScoutClient, svc)
	assembler := bundle.NewBundleAssemblerWithWorkspaceFS(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot, svc.WorkspaceFS)
	sess := &scoutSessionWithSysAddr{
		stubSessionState: &stubSessionState{thinkState: "intake", branch: "main"},
		sysAddr:          sysAddr,
	}

	step1 := steps.NewCognitionStep(logger, sess, reg, svc, assembler, nil, nil, turnExec1, nil, nil)
	out1, err := step1.Execute(ctx, &flows.ExecutionContext{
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
		t.Fatalf("CognitionStep(missing scout path) failed: %v", err)
	}
	if len(zeroScoutClient.capturedBundles) != 2 {
		t.Fatalf("expected exactly 2 LLM calls (0 scout LLM calls on missing path), got %d", len(zeroScoutClient.capturedBundles))
	}
	inTurn := zeroScoutClient.capturedBundles[1].Trajectory.InTurnEvents
	if len(inTurn) < 2 || !strings.Contains(inTurn[len(inTurn)-1].Content, "docs/hittites/song-of-release") {
		t.Errorf("expected deterministic existing directories hint in InTurnEvents, got %+v", inTurn)
	}
	if !strings.Contains(out1.Text, "No docs/hurrians folder") {
		t.Errorf("unexpected manager output: %q", out1.Text)
	}

	// 2. Root "." inspection filters out binary .png, .env, .git/, and chats/ AND writes audit node to logs/system
	dotClient := &toolInspectingModelClient{
		responses: []llm.StreamChunk{
			{
				ToolCalls: []llm.ToolCall{{
					Name: "inspect_workspace",
					Args: map[string]any{
						"question": "What tales are saved?",
						"paths":    []any{"."},
					},
				}},
			},
			{Text: "Found docs/hittites/song-of-release/deer.md."},
			{Text: "Only The Greedy Deer is saved so far."},
		},
	}

	turnExec2 := turn.NewTurnExecutor(logger, dotClient, svc)
	step2 := steps.NewCognitionStep(logger, sess, reg, svc, assembler, nil, nil, turnExec2, nil, nil)
	if _, err := step2.Execute(ctx, &flows.ExecutionContext{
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
	}); err != nil {
		t.Fatalf("CognitionStep(root scout) failed: %v", err)
	}

	if len(dotClient.capturedBundles) != 3 {
		t.Fatalf("expected 3 LLM calls (manager -> scout -> manager), got %d", len(dotClient.capturedBundles))
	}
	scoutWorkbench := dotClient.capturedBundles[1].Workbench
	if len(scoutWorkbench) != 1 || scoutWorkbench[0].Path != "docs/hittites/song-of-release/deer.md" {
		t.Errorf("expected only visible text deer.md materialized (excluding binary logo.png, .env, .git, chats/), got %+v", scoutWorkbench)
	}

	logsRoot := filepath.Join(workspaceRoot, "epic-nodes", "chats", "chat-scout-1", "ledger", "logs")
	logDirs, err := os.ReadDir(logsRoot)
	if err != nil {
		t.Fatalf("ReadDir(logsRoot) failed: %v", err)
	}
	for _, entry := range logDirs {
		if strings.HasPrefix(entry.Name(), "scout-") {
			t.Errorf("unexpected orphan scout ledger directory created on disk: %s", entry.Name())
		}
	}
}
