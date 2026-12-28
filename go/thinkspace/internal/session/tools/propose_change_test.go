package tools_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestProposeChangeTool_Execute_DistinctAgentInstructionsAndActionThinkState(t *testing.T) {
	tool := tools.NewProposeChangeToolWithStates([]string{"golang", "concept"})
	emitter := &mockToolEmitter{}

	rawArgs := map[string]any{
		tools.Intention:        "Compare iterative vs recursive traversal performance",
		tools.AssignedTags:     []any{"Auth", "#middleware", "auth"},
		tools.ActionThinkState: "golang",
		tools.AgentCount:       float64(2),
		tools.ContextDigest:    "Testing context",
		tools.TargetFiles:      []any{"src/main.go"},
		tools.AgentInstructions: []any{
			map[string]any{
				tools.Approach:    "iterative",
				tools.Instruction: "Implement using an iterative loop",
			},
			map[string]any{
				tools.Approach:    "recursive",
				tools.Instruction: "Implement using tail recursion",
			},
		},
	}

	result, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: rawArgs,
		Bundle:       &cognition.ThinkBundle{},
		Gate:         &mockTransitionGate{confirmResult: true},
		Emitter:      emitter,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	signal, ok := result.Signal.(*signals.SignalDispatchFlow)
	if !ok {
		t.Fatalf("expected SignalDispatchFlow, got %T", result.Signal)
	}
	if signal.ExecutionMode != flows.ExecutionModeCompetitive {
		t.Errorf("expected overlapping target_files across 2 agents to resolve to %q, got %q", flows.ExecutionModeCompetitive, signal.ExecutionMode)
	}
	if signal.Intention != "Compare iterative vs recursive traversal performance" {
		t.Errorf("expected SignalDispatchFlow.Intention to be preserved, got %q", signal.Intention)
	}
	if len(signal.Tags) != 2 || signal.Tags[0] != "auth" || signal.Tags[1] != "middleware" {
		t.Errorf("expected normalized deduplicated tags [auth middleware], got %v", signal.Tags)
	}
	if len(signal.Tasks) != 2 {
		t.Fatalf("expected 2 distinct agent tasks, got %d", len(signal.Tasks))
	}
	if signal.Tasks[0].ThinkState != "golang" || signal.Tasks[1].ThinkState != "golang" {
		t.Errorf("expected explicit action think_state 'golang' propagated to tasks, got %+v", signal.Tasks)
	}
	if signal.Tasks[0].AgentID != "agent-1" || !strings.Contains(signal.Tasks[0].Instruction, "iterative loop") {
		t.Errorf("expected agent-1 to receive iterative instruction, got %+v", signal.Tasks[0])
	}
	if signal.Tasks[1].AgentID != "agent-2" || !strings.Contains(signal.Tasks[1].Instruction, "tail recursion") {
		t.Errorf("expected agent-2 to receive recursive instruction, got %+v", signal.Tasks[1])
	}

	// Unknown think_state self-corrects cleanly into WorkingMemory.
	badBundle := &cognition.ThinkBundle{}
	resBad, err := tool.Execute(context.Background(), tools.ExecutionContext{
		Bundle: badBundle,
		RawArguments: map[string]any{
			tools.Intention:        "Write Rust",
			tools.AssignedTags:     []any{"rust"},
			tools.ActionThinkState: "rust",
			tools.Instruction:      "Build crate",
		},
	})
	if err != nil || resBad.Signal != nil || len(badBundle.Trajectory.WorkingMemory) != 1 {
		t.Errorf("expected self-correction message on unknown think_state, res=%+v err=%v mem=%+v", resBad, err, badBundle.Trajectory.WorkingMemory)
	}
}

func TestProposeChangeTool_DeterministicToolchainGateInterceptsUninitializedAndSkipsConcept(t *testing.T) {
	ctx := context.Background()
	tool := tools.NewProposeChangeToolWithStates([]string{"concept", "typescript"}).
		WithToolchainGate(
			"intake",
			func(target string) bool { return target == "typescript" },
			func(_ context.Context, target string) thinkspace.ScaffoldSpec {
				return thinkspace.ScaffoldSpec{
					ThinkState:             target,
					HasToolchain:           true,
					RecommendedRuntime:     thinkstate.RuntimeContainer,
					RecommendedLocalVerify: thinkstate.VerifyLevelSafe,
				}
			},
		)

	// 1. Non-toolchain "concept" bypasses scaffold gate completely -> direct SignalDispatchFlow
	conceptGate := &spyDetailedProvisioningGate{
		decision: tools.ScaffoldApprovalDecision{Approved: false},
	}
	conceptRes, err := tool.Execute(ctx, tools.ExecutionContext{
		Gate: conceptGate,
		RawArguments: map[string]any{
			tools.Intention:        "Save notes",
			tools.AssignedTags:     []any{"notes"},
			tools.ActionThinkState: "concept",
			tools.ContextDigest:    "Notes",
			tools.Instruction:      "Write docs/notes.md",
		},
	})
	if err != nil {
		t.Fatalf("Execute(concept) failed: %v", err)
	}
	if _, ok := conceptRes.Signal.(*signals.SignalDispatchFlow); !ok {
		t.Fatalf("expected direct SignalDispatchFlow for non-toolchain concept state, got %T", conceptRes.Signal)
	}
	if conceptGate.capturedReq.Spec.ThinkState != "" {
		t.Errorf("expected concept not to invoke scaffold gate, got %+v", conceptGate.capturedReq)
	}

	// 2. Uninitialized "typescript" triggers scaffold gate; on approval, returns SignalTransition carrying PendingDispatch!
	approveGate := &spyDetailedProvisioningGate{
		decision: tools.ScaffoldApprovalDecision{
			Approved:        true,
			SelectedRuntime: thinkstate.RuntimeContainer,
		},
	}
	tsRes, err := tool.Execute(ctx, tools.ExecutionContext{
		Gate: approveGate,
		RawArguments: map[string]any{
			tools.Intention:        "Create RingBuffer and spec",
			tools.AssignedTags:     []any{"typescript", "ring-buffer"},
			tools.ActionThinkState: "typescript",
			tools.ContextDigest:    "RingBuffer contract",
			tools.AgentInstructions: []any{
				map[string]any{
					tools.Approach:    "impl",
					tools.Instruction: "Write src/ring-buffer.ts",
					tools.TargetFiles: []any{"src/ring-buffer.ts"},
				},
				map[string]any{
					tools.Approach:    "spec",
					tools.Instruction: "Write src/ring-buffer.spec.ts",
					tools.TargetFiles: []any{"src/ring-buffer.spec.ts"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Execute(typescript approved) failed: %v", err)
	}
	transSig, ok := tsRes.Signal.(*signals.SignalTransition)
	if !ok {
		t.Fatalf("expected *signals.SignalTransition with PendingDispatch, got %T", tsRes.Signal)
	}
	if transSig.TargetThinkState != "typescript" || transSig.SelectedRuntime != thinkstate.RuntimeContainer {
		t.Errorf("unexpected SignalTransition fields: %+v", transSig)
	}
	if transSig.PendingDispatch == nil ||
		len(transSig.PendingDispatch.Tasks) != 2 ||
		transSig.PendingDispatch.ExecutionMode != flows.ExecutionModeCollaborative {
		t.Fatalf("expected PendingDispatch with 2 collaborative tasks preserved, got %+v", transSig.PendingDispatch)
	}

	// 3. Denied scaffold gate returns nil Signal and injects denial guidance into WorkingMemory
	denyBundle := &cognition.ThinkBundle{}
	denyGate := &spyDetailedProvisioningGate{
		decision: tools.ScaffoldApprovalDecision{Approved: false},
	}
	denyRes, err := tool.Execute(ctx, tools.ExecutionContext{
		Gate:   denyGate,
		Bundle: denyBundle,
		RawArguments: map[string]any{
			tools.Intention:        "Create RingBuffer",
			tools.AssignedTags:     []any{"typescript"},
			tools.ActionThinkState: "typescript",
			tools.ContextDigest:    "Contract",
			tools.Instruction:      "Write src/ring-buffer.ts",
		},
	})
	if err != nil {
		t.Fatalf("Execute(typescript denied) failed: %v", err)
	}
	if denyRes.Signal != nil || denyRes.Payload != nil {
		t.Errorf("expected nil Signal and nil Payload when scaffold is denied, got %+v", denyRes)
	}
	if len(denyBundle.Trajectory.WorkingMemory) != 1 || !strings.Contains(denyBundle.Trajectory.WorkingMemory[0].Content, "denied by user") {
		t.Errorf("expected denial guidance injected into WorkingMemory, got %+v", denyBundle.Trajectory.WorkingMemory)
	}
}

func TestProposeChangeTool_ExecutionModesAndMaxAgentsGuardrail(t *testing.T) {
	ctx := context.Background()

	t.Run("Disjoint Per-Task TargetFiles Resolves To Collaborative Mode", func(t *testing.T) {
		tool := tools.NewProposeChangeToolWithStates([]string{"concept"})
		res, err := tool.Execute(ctx, tools.ExecutionContext{
			RawArguments: map[string]any{
				tools.Intention:        "Write two independent Hurrian parables",
				tools.AssignedTags:     []any{"hittites"},
				tools.ActionThinkState: "concept",
				tools.ContextDigest:    "Bilingual parables",
				tools.AgentInstructions: []any{
					map[string]any{
						tools.Approach:    "deer",
						tools.Instruction: "Write deer parable",
						tools.TargetFiles: []any{"song-of-release/deer.md"},
					},
					map[string]any{
						tools.Approach:    "tower",
						tools.Instruction: "Write tower parable",
						tools.TargetFiles: []any{"song-of-release/tower.md"},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		sig := res.Signal.(*signals.SignalDispatchFlow)
		if sig.ExecutionMode != flows.ExecutionModeCollaborative {
			t.Errorf("expected ExecutionModeCollaborative for disjoint target_files, got %q", sig.ExecutionMode)
		}
		if !strings.HasPrefix(res.Content, "Collaborating across 2 file tasks:") {
			t.Errorf("unexpected collaborative summary: %q", res.Content)
		}
	})

	t.Run("Explicit Collaborative With Overlapping TargetFiles Downgrades Safely To Competitive", func(t *testing.T) {
		tool := tools.NewProposeChangeTool()
		res, err := tool.Execute(ctx, tools.ExecutionContext{
			RawArguments: map[string]any{
				tools.Intention:        "Edit same file",
				tools.ExecutionModeArg: "collaborative",
				tools.ContextDigest:    "Context",
				tools.AgentInstructions: []any{
					map[string]any{
						tools.Approach:    "a",
						tools.Instruction: "Edit server",
						tools.TargetFiles: []any{"src/server.go"},
					},
					map[string]any{
						tools.Approach:    "b",
						tools.Instruction: "Also edit server",
						tools.TargetFiles: []any{"src/server.go"},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		sig := res.Signal.(*signals.SignalDispatchFlow)
		if sig.ExecutionMode != flows.ExecutionModeCompetitive {
			t.Errorf("expected overlapping collaborative request to fall back to %q, got %q", flows.ExecutionModeCompetitive, sig.ExecutionMode)
		}
	})

	t.Run("MaxAgents=1 Collapses Multi-Agent Instructions Into Single Direct Task", func(t *testing.T) {
		intakeTool := tools.NewProposeChangeToolWithStates([]string{"concept"}).WithMaxAgents(1)
		res, err := intakeTool.Execute(ctx, tools.ExecutionContext{
			RawArguments: map[string]any{
				tools.Intention:        "Save three Song of Release parables",
				tools.AssignedTags:     []any{"hittites"},
				tools.ActionThinkState: "concept",
				tools.AgentCount:       float64(3),
				tools.ContextDigest:    "Exact translations",
				tools.AgentInstructions: []any{
					map[string]any{tools.Approach: "Mountain & Deer", tools.Instruction: "Write song-of-release/deer.md"},
					map[string]any{tools.Approach: "Coppersmith", tools.Instruction: "Write song-of-release/coppersmith.md"},
					map[string]any{tools.Approach: "Builder", tools.Instruction: "Write song-of-release/tower.md"},
				},
			},
		})
		if err != nil {
			t.Fatalf("Execute(maxAgents=1) failed: %v", err)
		}
		sig := res.Signal.(*signals.SignalDispatchFlow)
		if len(sig.Tasks) != 1 || sig.ExecutionMode != flows.ExecutionModeDirect {
			t.Fatalf("expected 1 direct task when maxAgents=1, got mode=%q tasks=%d", sig.ExecutionMode, len(sig.Tasks))
		}
		for _, want := range []string{"deer.md", "coppersmith.md", "tower.md"} {
			if !strings.Contains(sig.Tasks[0].Instruction, want) {
				t.Errorf("expected combined instruction to preserve %q, got:\n%s", want, sig.Tasks[0].Instruction)
			}
		}
	})
}

func TestProposeChangeTool_Execute_AgentInstructionsAuthoritative(t *testing.T) {
	tool := tools.NewProposeChangeTool()
	result, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.AgentCount:    float64(2),
			tools.ContextDigest: "Testing context",
			tools.TargetFiles:   []any{"src/main.go"},
			tools.AgentInstructions: []any{
				map[string]any{
					tools.Approach:    "iterative",
					tools.Instruction: "Implement using an iterative loop",
				},
			},
		},
		Bundle:  &cognition.ThinkBundle{},
		Gate:    &mockTransitionGate{confirmResult: true},
		Emitter: &mockToolEmitter{},
	})
	if err != nil {
		t.Fatalf("expected agent_instructions length to be authoritative without erroring, got: %v", err)
	}
	signal, ok := result.Signal.(*signals.SignalDispatchFlow)
	if !ok || len(signal.Tasks) != 1 || signal.ExecutionMode != flows.ExecutionModeDirect {
		t.Fatalf("expected 1 direct task matching len(agent_instructions), got %+v", result.Signal)
	}
}

func TestProposeChangeTool_ValidationPathTraversalAndMultiByteUTF8Truncation(t *testing.T) {
	ctx := context.Background()
	tool := tools.NewProposeChangeTool()

	// 1. Empty instruction fails validation.
	resEmpty, err := tool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{tools.Instruction: ""},
		Gate:         &mockTransitionGate{confirmResult: true},
		Emitter:      &mockToolEmitter{},
	})
	if err == nil || resEmpty.Signal != nil {
		t.Fatalf("expected error and nil signal on empty instruction, got res=%+v err=%v", resEmpty, err)
	}

	// 2. Regression: Path traversal in target_files must be rejected.
	if _, err := tool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.Intention:   "Escape workspace",
			tools.Instruction: "Read secret",
			tools.TargetFiles: []any{"../../etc/passwd"},
		},
	}); err == nil {
		t.Errorf("expected propose_change to reject '../' path traversal in target_files")
	}

	// 3. Regression: Multi-byte cuneiform UTF-8 truncation preserves valid runes.
	longCuneiform := strings.Repeat("𒀭𒉀𒍠𒊩", 60)
	resUTF8, err := tool.Execute(ctx, tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.Intention:   longCuneiform,
			tools.Instruction: "Translate",
		},
	})
	if err != nil {
		t.Fatalf("propose_change UTF-8 execute failed: %v", err)
	}
	if !utf8.ValidString(resUTF8.Content) || !strings.HasSuffix(resUTF8.Content, "...") {
		t.Errorf("expected valid truncated UTF-8 content on propose_change, got %q", resUTF8.Content)
	}
}

func TestProposeChangeTool_BlocksOfflinePluginInIntakeAndBlocksSmugglingCodeIntoConcept(t *testing.T) {
	ctx := context.Background()

	// Simulate the exact alpha bug: activeThinkState == "intake", typescript plugin daemon is offline
	// (validStates contains only ["concept", "golang"]), and Architect attempts to write .ts files.
	tool := tools.NewProposeChangeToolWithStates([]string{"concept", "golang"}).
		WithToolchainGate("intake", nil, nil)

	// 1. Omitted think_state in intake with .ts target_files -> intercepted with offline-plugin guidance!
	offlineBundle := &cognition.ThinkBundle{}
	res1, err := tool.Execute(ctx, tools.ExecutionContext{
		Bundle: offlineBundle,
		RawArguments: map[string]any{
			tools.Intention:     "Create RingBuffer in TypeScript",
			tools.AssignedTags:  []any{"typescript"},
			tools.ContextDigest: "RingBuffer contract",
			tools.AgentInstructions: []any{
				map[string]any{
					tools.Approach:    "impl",
					tools.Instruction: "Write src/ring-buffer.ts",
					tools.TargetFiles: []any{"src/ring-buffer.ts"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res1.Signal != nil {
		t.Fatalf("expected nil Signal when typescript plugin is offline, got %T", res1.Signal)
	}
	if len(offlineBundle.Trajectory.WorkingMemory) != 1 ||
		!strings.Contains(offlineBundle.Trajectory.WorkingMemory[0].Content, "'typescript' plugin daemon is offline") {
		t.Fatalf("expected offline typescript plugin guidance in WorkingMemory, got %+v", offlineBundle.Trajectory.WorkingMemory)
	}

	// 2. Attempting to smuggle .ts files into think_state: "concept" -> blocked!
	smuggleBundle := &cognition.ThinkBundle{}
	res2, err := tool.Execute(ctx, tools.ExecutionContext{
		Bundle: smuggleBundle,
		RawArguments: map[string]any{
			tools.Intention:        "Smuggle TS into concept",
			tools.AssignedTags:     []any{"typescript"},
			tools.ActionThinkState: "concept",
			tools.ContextDigest:    "Contract",
			tools.Instruction:      "Write src/ring-buffer.ts",
			tools.TargetFiles:      []any{"src/ring-buffer.ts"},
		},
	})
	if err != nil || res2.Signal != nil {
		t.Fatalf("expected smuggling .ts into 'concept' to be intercepted, res=%+v err=%v", res2, err)
	}
	if len(smuggleBundle.Trajectory.WorkingMemory) != 1 ||
		!strings.Contains(smuggleBundle.Trajectory.WorkingMemory[0].Content, "strictly for Markdown (.md)") {
		t.Fatalf("expected concept Markdown-only rejection in WorkingMemory, got %+v", smuggleBundle.Trajectory.WorkingMemory)
	}

	// 3. When typescript IS registered, omitted think_state in intake auto-infers "typescript" from .ts target_files!
	onlineGate := &spyDetailedProvisioningGate{
		decision: tools.ScaffoldApprovalDecision{
			Approved:        true,
			SelectedRuntime: thinkstate.RuntimeLocal,
			LocalVerify:     thinkstate.VerifyLevelNone,
		},
	}
	onlineTool := tools.NewProposeChangeToolWithStates([]string{"concept", "golang", "typescript"}).
		WithToolchainGate(
			"intake",
			func(target string) bool { return target == "typescript" },
			func(_ context.Context, target string) thinkspace.ScaffoldSpec {
				return thinkspace.ScaffoldSpec{ThinkState: target, HasToolchain: true}
			},
		)
	res3, err := onlineTool.Execute(ctx, tools.ExecutionContext{
		Gate: onlineGate,
		RawArguments: map[string]any{
			tools.Intention:     "Create RingBuffer",
			tools.AssignedTags:  []any{"typescript"},
			tools.ContextDigest: "Contract",
			tools.Instruction:   "Write src/ring-buffer.ts",
			tools.TargetFiles:   []any{"src/ring-buffer.ts"},
		},
	})
	if err != nil {
		t.Fatalf("online Execute failed: %v", err)
	}
	transSig, ok := res3.Signal.(*signals.SignalTransition)
	if !ok || transSig.TargetThinkState != "typescript" || transSig.PendingDispatch == nil {
		t.Fatalf("expected auto-inferred SignalTransition(typescript) with PendingDispatch, got %+v", res3.Signal)
	}
}