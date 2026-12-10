package steps_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type failingSnapshotVersioner struct {
	ctMockVersioner
}

func (f *failingSnapshotVersioner) Snapshot(context.Context, string, string) (string, error) {
	return "", errors.New("git index locked")
}

func TestResolutionStep_LogsPreMergeCheckpointFailureWithoutAbortingWave(t *testing.T) {
	ctx := context.Background()
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	ver := &failingSnapshotVersioner{}
	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return ver
	}, graphDB)
	svc := svcMgr.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-res-warn",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	_ = svc.InitializeChat(ctx, chatAddr)

	tracker := candidate.NewCandidateTracker(svc, chatAddr)
	tracker.RegisterCandidate(flows.Candidate{ID: "cand-1", Passed: true})

	step := steps.NewResolutionStepWithLogger(logger, tracker, svc)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: chatAddr,
		State: flows.FlowState{
			WaveIndex: 1,
			EpicPlan:  &flows.EpicGraphPlan{Goal: "Test"},
		},
	}, flows.FlowDirective{
		StepID: "res",
		Action: flows.ActionResolve,
		Resolution: &flows.ResolutionSpec{
			CandidateIDs: []string{"cand-1"},
			Accept:       true,
			Reason:       "Merge wave",
		},
	})
	if err != nil || !out.Resolved {
		t.Fatalf("expected ResolutionStep to succeed while logging checkpoint warning, out=%+v err=%v", out, err)
	}
	if !strings.Contains(logBuf.String(), "pre-merge checkpoint on epic staging branch skipped or failed") {
		t.Errorf("expected checkpoint warning log, got:\n%s", logBuf.String())
	}
}

func TestChallengeStep_LogsWarningWhenArbitratorOmitsAdjudicateTool(t *testing.T) {
	ctx := context.Background()
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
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
		ChatID:    "chat-chal-fallback-log",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	_ = svc.InitializeChat(ctx, parentAddr)

	wbDir := svc.WorkbenchDirectory("golang")
	_ = os.MkdirAll(filepath.Join(wbDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module [example.com/chal](https://example.com/chal)\n\ngo 1.27\n"), 0644)
	_, _ = svc.Checkpoint(ctx, parentAddr, "seed")

	ver := &scriptedChallengeVerifier{
		failOnCall: map[int]string{1: "FAIL: panic on nil"},
	}
	goCfg := thinkstate.Config{
		Name:    "golang",
		Options: map[string]any{"format_imports": false},
		Roles: thinkstate.RolesConfig{
			Manager:      thinkstate.ManagerConfig{Model: "gemini-4-carbon"},
			WaveReviewer: thinkstate.RoleConfig{Model: "gemini-4-carbon"},
			Challenger:   thinkstate.RoleConfig{Model: "gemini-4-hydrogen"},
			Worker:       thinkstate.WorkerConfig{Model: "gemini-4-hydrogen", PatchFormat: "ast_json"},
		},
		Challenge: thinkstate.ChallengeConfig{Enabled: true},
	}
	goCfg.ApplyDefaults()
	goSpace := &scriptedChallengerSpace{ThinkState: golang.New(goCfg), ver: ver}

	reg := config.NewRegistry()
	reg.RegisterConfig("golang", goCfg)
	reg.RegisterThinkState("golang", goSpace)

	advPatch, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{{
			"file":   "src/calc/calc_adversarial_test.go",
			"action": "full_replace",
			"code":   "package calc_test\n",
		}},
	})
	repairPatch, _ := json.Marshal(map[string]any{
		"patches": []map[string]string{{
			"file":   "src/calc/calc.go",
			"action": "full_replace",
			"code":   "package calc\nfunc Sum() int { return 0 }\n",
		}},
	})

	// Turn 2 (arbitrator) returns plain prose instead of calling `adjudicate_challenge`
	client := &chalSequenceModelClient{
		turns: [][]llm.StreamChunk{
			{{Text: string(advPatch)}},
			{{Text: "Plain text without tool call"}},
			{{Text: string(repairPatch)}},
		},
	}

	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)
	turnExec := turn.NewTurnExecutor(logger, client, svc)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)
	tracker := candidate.NewCandidateTracker(svc, parentAddr)
	cand := flows.Candidate{
		ID:      "cand-1",
		AgentID: "agent-1",
		Passed:  true,
		Files:   map[string]string{"src/calc/calc.go": "package calc\n"},
	}
	tracker.RegisterCandidate(cand)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-chal-fallback-log",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)

	step := steps.NewChallengeStep(logger, &chalSessionState{activeState: "golang"}, reg, svc, assembler, turnExec, broadcaster, tracker, diamond, nil, nil)
	_, err = step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State:         flows.FlowState{Candidates: []flows.Candidate{cand}},
	}, flows.FlowDirective{StepID: "chal", Action: flows.ActionChallenge})
	if err != nil {
		t.Fatalf("ChallengeStep failed: %v", err)
	}

	if !strings.Contains(logBuf.String(), "challenge arbitrator completed without invoking adjudicate_challenge") {
		t.Errorf("expected arbitrator missing-tool warning in logs, got:\n%s", logBuf.String())
	}
}
