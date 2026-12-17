package steps_test

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	gitwb "github.com/tinywideclouds.com/thinkspace/internal/gitfs/workbench"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/concept"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestChallengeStep_SafeLocalSkipsUnsafeChallengeAndRecordsGraphSkippedNode(t *testing.T) {
	ctx := thinkstate.WithSafeLocal(context.Background(), true)
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svc := svcMgr.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-chal-safe-skip",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	_ = svc.InitializeChat(ctx, parentAddr)

	goCfg := thinkstate.Config{
		Name: "golang",
		Challenge: thinkstate.ChallengeConfig{
			Enabled: true,
			Verify: []thinkstate.VerifyCommand{
				{Cmd: "go test -race -count=1 ./...", UnsafeLocal: true},
			},
		},
	}
	goCfg.ApplyDefaults()

	reg := config.NewRegistry()
	reg.RegisterConfig("golang", goCfg)
	reg.RegisterThinkState("golang", golang.New(goCfg))

	client := &chalSequenceModelClient{}
	turnExec := turn.NewTurnExecutor(logger, client, svc)
	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-chal-safe-skip",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.FlowSubGraphName(flowID), GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID}},
	}

	step := steps.NewChallengeStep(logger, &chalSessionState{activeState: "golang"}, reg, svc, assembler, turnExec, broadcaster, nil, nil, nil, nil)
	out, err := step.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State:         flows.FlowState{Candidates: []flows.Candidate{{ID: "cand-1", Passed: true}}},
	}, flows.FlowDirective{StepID: "chal_skip", Action: flows.ActionChallenge})
	if err != nil {
		t.Fatalf("ChallengeStep(safe local skip) failed: %v", err)
	}
	if client.callIdx != 0 {
		t.Fatalf("expected 0 Challenger LLM calls when challenge is skipped in Safe Local mode, got %d", client.callIdx)
	}
	if !out.ChallengeDone || out.ChallengeDecision == nil || string(out.ChallengeDecision.Verdict) != "skipped" || out.NodeID == uuid.Nil() {
		t.Fatalf("expected ChallengeDone=true with verdict='skipped' and non-nil NodeID, got %+v", out)
	}

	flowTimeline, err := graphDB.GetSubGraphTimeline(ctx, flowAddr, flowAddr.GraphID)
	if err != nil || len(flowTimeline) != 1 {
		t.Fatalf("expected 1 skipped EventSystem node on flow subgraph, got %d (err=%v)", len(flowTimeline), err)
	}
	if flowTimeline[0].Type != thinkgraph.EventSystem || flowTimeline[0].Metadata["challenge_status"] != "skipped" {
		t.Errorf("unexpected skipped challenge graph node: %+v", flowTimeline[0])
	}
}

func TestChallengeStep_NeutralityBlindfoldArbitrationAndRetention(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svc := svcMgr.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-chal",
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
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module example.com/chal\n\ngo 1.27\n"), 0644); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}
	if _, err := svc.Checkpoint(ctx, parentAddr, "seed go.mod"); err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}

	ver := &scriptedChallengeVerifier{
		failOnCall: map[int]string{
			1: "FAIL: TestNilInput panicked on xs[0]",
			3: "FAIL: expected HTTP 422 instead of 400",
		},
	}
	goCfg := thinkstate.Config{
		Name:    "golang",
		Options: map[string]any{"format_imports": false},
		Roles: thinkstate.RolesConfig{
			Manager:      thinkstate.ManagerConfig{Family: "gemini", Model: "gemini-4-carbon", Thinking: "high"},
			WaveReviewer: thinkstate.RoleConfig{Family: "gemini", Model: "gemini-4-carbon", Thinking: "high", SystemPrompt: "Arbitrate failures."},
			Challenger:   thinkstate.RoleConfig{Family: "gemini", Model: "gemini-4-hydrogen", Thinking: "high", SystemPrompt: "Break public surface."},
			Worker:       thinkstate.WorkerConfig{Family: "gemini", Model: "gemini-4-hydrogen", Thinking: "medium", PatchFormat: "ast_json"},
		},
		Challenge: thinkstate.ChallengeConfig{
			Enabled:          true,
			DefaultTrigger:   thinkstate.ChallengeTriggerOnDemand,
			DefaultRetention: thinkstate.ChallengeRetentionEphemeral,
			Verify:           []thinkstate.VerifyCommand{{Cmd: "go test -race -count=1 ./...", UnsafeLocal: true}},
			TimeoutSeconds:   10,
		},
	}
	goCfg.ApplyDefaults()
	goSpace := &scriptedChallengerSpace{ThinkState: golang.New(goCfg), ver: ver}

	reg := config.NewRegistry()
	reg.RegisterConfig("golang", goCfg)
	reg.RegisterThinkState("golang", goSpace)
	reg.RegisterConfig("concept", thinkstate.Config{Name: "concept"})
	reg.RegisterThinkState("concept", concept.New(thinkstate.Config{Name: "concept"}))

	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-chal",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.FlowSubGraphName(flowID),
			GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
		},
	}
	diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)
	_ = diamond.StartFlow(ctx, uuid.NewV7(), flows.FlowContext{FlowID: flowAddr.SubGraph.Name}, nil)

	conceptStep := steps.NewChallengeStep(logger, &chalSessionState{activeState: "concept"}, reg, svc, assembler, nil, broadcaster, nil, diamond, nil, nil)
	neutralOut, err := conceptStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		State:         flows.FlowState{Candidates: []flows.Candidate{{ID: "cand-1", Passed: true}}},
	}, flows.FlowDirective{StepID: "chal", Action: flows.ActionChallenge})
	if err != nil || !neutralOut.ChallengeDone || !strings.Contains(neutralOut.Text, "not enabled") {
		t.Fatalf("expected concept ThinkState to skip challenge cleanly, got out=%+v err=%v", neutralOut, err)
	}

	advPatchJSON, _ := json.Marshal(map[string]any{
		"thought": "Attack nil slice boundary",
		"patches": []map[string]string{{
			"file":   "src/calc/calc_adversarial_test.go",
			"action": "full_replace",
			"code":   "package calc_test\n\nimport \"testing\"\n\nfunc TestNilInput(t *testing.T) {}\n",
		}},
	})
	repairPatchJSON, _ := json.Marshal(map[string]any{
		"thought": "Guard empty/nil slice and add local regression test",
		"patches": []map[string]string{
			{
				"file":   "src/calc/calc.go",
				"action": "full_replace",
				"code":   "package calc\n\nfunc Sum(xs []int) int {\n\ttotal := 0\n\tfor _, x := range xs {\n\t\ttotal += x\n\t}\n\treturn total\n}\n",
			},
			{
				"file":   "src/calc/calc_test.go",
				"action": "full_replace",
				"code":   "package calc\n\nimport \"testing\"\n\nfunc TestSumNil(t *testing.T) {\n\tif Sum(nil) != 0 {\n\t\tt.Fatal(\"expected 0\")\n\t}\n}\n",
			},
		},
	})

	client := &chalSequenceModelClient{
		turns: [][]llm.StreamChunk{
			{{Text: string(advPatchJSON)}},
			{{
				ToolCalls: []llm.ToolCall{{
					Name: string(tools.AdjudicateChallenge),
					Args: map[string]any{
						"verdict":      "real_bug",
						"rationale":    "Sum indexes xs[0] unconditionally and panics on nil/empty slices.",
						"bug_critique": "Iterate safely over xs in Sum and add TestSumNil in src/calc/calc_test.go.",
						"summary":      "Caught and repaired nil-slice panic in Sum.",
					},
				}},
			}},
			{{Text: string(repairPatchJSON)}},
			{{Text: string(advPatchJSON)}},
			{{
				ToolCalls: []llm.ToolCall{{
					Name: string(tools.AdjudicateChallenge),
					Args: map[string]any{
						"verdict":   "spec_ambiguity",
						"rationale": "Test demanded 422 when spec allowed any 4xx.",
						"summary":   "Discarded over-opinionated status code test.",
					},
				}},
			}},
			{{Text: string(advPatchJSON)}},
		},
	}

	turnExec := turn.NewTurnExecutor(logger, client, svc)
	tracker := candidate.NewCandidateTracker(svc, parentAddr)
	candBase := flows.Candidate{
		ID:      "cand-base",
		AgentID: "agent-1",
		Passed:  true,
		Files: map[string]string{
			"src/calc/calc.go":      "package calc\n\nconst secretImplMarker = \"DO_NOT_LEAK\"\n\nfunc Sum(xs []int) int { return xs[0] }\n",
			"src/calc/calc_test.go": "package calc\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {}\n",
		},
	}
	tracker.RegisterCandidate(candBase)

	sessState := &chalSessionState{activeState: "golang"}
	chalStep := steps.NewChallengeStep(logger, sessState, reg, svc, assembler, turnExec, broadcaster, tracker, diamond, nil, nil)
	resOut, err := chalStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Prompt:     "Implement Sum(xs []int) int",
			Candidates: []flows.Candidate{candBase},
		},
	}, flows.FlowDirective{
		StepID:    "challenge_1",
		Action:    flows.ActionChallenge,
		Challenge: &flows.ChallengeSpec{CandidateID: "cand-base", Retention: "ephemeral"},
	})
	if err != nil {
		t.Fatalf("ChallengeStep(real_bug + ephemeral) failed: %v", err)
	}

	chalBundle := client.capturedBundles[0]
	if len(chalBundle.Workbench) != 0 {
		t.Errorf("expected Challenger bundle to have 0 raw Workbench files, got %d", len(chalBundle.Workbench))
	}
	joinedMem := strings.Join(chalBundle.Trajectory.LongTermMemory, "\n")
	if !strings.Contains(joinedMem, "func Sum(xs []int) int") {
		t.Errorf("expected Challenger memory to contain exported signature, got:\n%s", joinedMem)
	}
	if strings.Contains(joinedMem, "DO_NOT_LEAK") || strings.Contains(joinedMem, "xs[0]") {
		t.Errorf("private implementation leaked into Challenger memory:\n%s", joinedMem)
	}

	if !resOut.ChallengeDone || resOut.ChallengeDecision == nil || resOut.ChallengeDecision.Verdict != flows.ChallengeVerdictRealBug {
		t.Fatalf("expected real_bug ChallengeDecision, got %+v", resOut)
	}
	if len(resOut.Candidates) != 1 || !resOut.Candidates[0].Passed {
		t.Fatalf("expected repaired candidate in outcome, got %+v", resOut.Candidates)
	}
	if _, hasAdv := resOut.Candidates[0].Files["src/calc/calc_adversarial_test.go"]; hasAdv {
		t.Errorf("expected ephemeral retention to strip *_adversarial_test.go from delivered candidate")
	}
	if !strings.Contains(resOut.Candidates[0].Files["src/calc/calc_test.go"], "TestSumNil") {
		t.Errorf("expected local calc_test.go to retain folded regression test, got:\n%s", resOut.Candidates[0].Files["src/calc/calc_test.go"])
	}

	ambigOut, err := chalStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Prompt:     "Implement Sum(xs []int) int",
			Candidates: resOut.Candidates,
		},
	}, flows.FlowDirective{
		StepID:    "challenge_2",
		Action:    flows.ActionChallenge,
		Challenge: &flows.ChallengeSpec{Retention: "keep_on_fix"},
	})
	if err != nil {
		t.Fatalf("ChallengeStep(spec_ambiguity) failed: %v", err)
	}
	if ambigOut.ChallengeDecision == nil || ambigOut.ChallengeDecision.Verdict != flows.ChallengeVerdictSpecAmbiguity {
		t.Errorf("expected spec_ambiguity verdict, got %+v", ambigOut.ChallengeDecision)
	}
	if len(ambigOut.Candidates) != 0 || client.callIdx != 5 {
		t.Errorf("expected spec_ambiguity to leave candidate untouched with 5 total LLM calls, cands=%d calls=%d", len(ambigOut.Candidates), client.callIdx)
	}

	sessState.retention = thinkstate.ChallengeRetentionKeepAlways
	passOut, err := chalStep.Execute(ctx, &flows.ExecutionContext{
		ParentAddress: parentAddr,
		FlowAddress:   flowAddr,
		TurnID:        uuid.NewV7(),
		State: flows.FlowState{
			Prompt:     "Implement Sum(xs []int) int",
			Candidates: resOut.Candidates,
		},
	}, flows.FlowDirective{
		StepID: "challenge_3_pass",
		Action: flows.ActionChallenge,
	})
	if err != nil {
		t.Fatalf("ChallengeStep(clean pass + keep_always) failed: %v", err)
	}
	if passOut.ChallengeDecision == nil || string(passOut.ChallengeDecision.Verdict) != "passed" {
		t.Errorf("expected distinct 'passed' verdict on clean adversarial pass, got %+v", passOut.ChallengeDecision)
	}
	if passOut.ChallengeRetention != "keep_always" || len(passOut.Candidates) != 1 {
		t.Errorf("expected keep_always retention from session provider to deliver retained suite candidate, got %+v", passOut)
	}
}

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

func TestChallengeStep_ArbitratorFallbackLogAndDetachedSandboxTeardownOnCancel(t *testing.T) {
	ctx := context.Background()
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	svcMgr := thinkspace.NewServiceManager(logger, workspaceRoot, func(repoRoot string) workbench.Versioner {
		return gitwb.NewGoGitEngine(repoRoot, true)
	}, graphDB)
	svc := svcMgr.GetService("golang")

	parentAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-chal-edge",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	_ = svc.InitializeChat(ctx, parentAddr)

	wbDir := svc.WorkbenchDirectory("golang")
	_ = os.MkdirAll(filepath.Join(wbDir, "src"), 0755)
	_ = os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module example.com/chal\n\ngo 1.24\n"), 0644)
	_, _ = svc.Checkpoint(ctx, parentAddr, "seed")

	ver := &scriptedChallengeVerifier{failOnCall: map[int]string{1: "FAIL: panic on nil"}}
	goCfg := thinkstate.Config{
		Name:    "golang",
		Options: map[string]any{"format_imports": false},
		Roles: thinkstate.RolesConfig{
			Manager:      thinkstate.ManagerConfig{Model: "gemini-4-carbon"},
			WaveReviewer: thinkstate.RoleConfig{Model: "gemini-4-carbon"},
			Challenger:   thinkstate.RoleConfig{Model: "gemini-4-hydrogen"},
			Worker:       thinkstate.WorkerConfig{Model: "gemini-4-hydrogen", PatchFormat: "ast_json"},
		},
		Challenge: thinkstate.ChallengeConfig{
			Enabled: true,
			Verify:  []thinkstate.VerifyCommand{{Cmd: "go test -race -count=1 ./...", UnsafeLocal: true}},
		},
	}
	goCfg.ApplyDefaults()
	goSpace := &scriptedChallengerSpace{ThinkState: golang.New(goCfg), ver: ver}

	reg := config.NewRegistry()
	reg.RegisterConfig("golang", goCfg)
	reg.RegisterThinkState("golang", goSpace)

	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)
	broadcaster := topology.NewBroadcasterFromService(logger, svc)

	t.Run("LogsWarningWhenArbitratorOmitsAdjudicateTool", func(t *testing.T) {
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
		client := &chalSequenceModelClient{
			turns: [][]llm.StreamChunk{
				{{Text: string(advPatch)}},
				{{Text: "Plain text without tool call"}},
				{{Text: string(repairPatch)}},
			},
		}

		turnExec := turn.NewTurnExecutor(logger, client, svc)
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
			ChatID:    "chat-chal-edge",
			SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.FlowSubGraphName(flowID), GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID}},
		}
		diamond := topology.NewDiamondObserver(logger, broadcaster, parentAddr, flowAddr, flowID)

		step := steps.NewChallengeStep(logger, &chalSessionState{activeState: "golang"}, reg, svc, assembler, turnExec, broadcaster, tracker, diamond, nil, nil)
		if _, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			FlowAddress:   flowAddr,
			TurnID:        uuid.NewV7(),
			State:         flows.FlowState{Candidates: []flows.Candidate{cand}},
		}, flows.FlowDirective{StepID: "chal", Action: flows.ActionChallenge}); err != nil {
			t.Fatalf("ChallengeStep failed: %v", err)
		}
		if !strings.Contains(logBuf.String(), "challenge arbitrator completed without invoking adjudicate_challenge") {
			t.Errorf("expected arbitrator missing-tool warning in logs, got:\n%s", logBuf.String())
		}
	})

	t.Run("DetachedTeardownRemovesSandboxAfterContextCancellation", func(t *testing.T) {
		turnCtx, cancelFn := context.WithCancel(ctx)
		cancelExec := turn.NewTurnExecutor(logger, &cancelingDuringLLMClient{cancelFn: cancelFn}, svc)

		step := steps.NewChallengeStep(logger, &chalSessionState{activeState: "golang"}, reg, svc, assembler, cancelExec, nil, nil, nil, nil, nil)
		_, cErr := step.Execute(turnCtx, &flows.ExecutionContext{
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

		sandboxesDir := filepath.Join(wbDir, ".sandboxes")
		if entries, readErr := os.ReadDir(sandboxesDir); readErr == nil && len(entries) > 0 {
			t.Errorf("expected detached TearDown to remove temporary challenge sandbox even after context cancellation, leftover: %v", entries)
		}
	})
}
