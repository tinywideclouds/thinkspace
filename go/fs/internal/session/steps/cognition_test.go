package steps_test

import (
	"context"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/steps"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/golang"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubSessionState struct {
	thinkState       string
	horizon          uuid.UUID
	branch           string
	allowGuidedEpic  bool
	allowAgenticEpic bool
	gk               gate.Gatekeeper
	evicted          []string
}

func (s *stubSessionState) ActiveThinkState() string    { return s.thinkState }
func (s *stubSessionState) DigestionHorizon() uuid.UUID { return s.horizon }
func (s *stubSessionState) ActiveBranch() string        { return s.branch }
func (s *stubSessionState) AllowGuidedEpic() bool       { return s.allowGuidedEpic }
func (s *stubSessionState) AllowAgenticEpic() bool      { return s.allowAgenticEpic }
func (s *stubSessionState) WrapPolicyGatekeeper(g gate.Gatekeeper) gate.Gatekeeper {
	if s.gk != nil {
		return s.gk
	}
	return g
}
func (s *stubSessionState) EvictSubGraph(branch string) {
	s.evicted = append(s.evicted, branch)
}

type spyDigestionTrigger struct {
	calls int
}

func (s *spyDigestionTrigger) EvaluateAndTrigger(context.Context, *thinkgraph.ChatAddress, thinkstate.MemoryConfig) {
	s.calls++
}

type toolInspectingModelClient struct {
	responses       []llm.StreamChunk
	idx             int
	capturedSpecs   []thinkstate.ModelSpec
	capturedModels  []string
	capturedTools   [][]string
	capturedBundles []cognition.ThinkBundle
}

func (c *toolInspectingModelClient) GenerateContentStream(
	ctx context.Context,
	model thinkstate.ModelSpec,
	thinkBundle cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedModels = append(c.capturedModels, model.Name)
	c.capturedBundles = append(c.capturedBundles, thinkBundle)

	var names []string
	if registry != nil {
		for _, candidateTool := range []tools.ToolName{
			tools.ScaffoldThinkState,
			tools.EscalateToArchitect,
			tools.ProposeChange,
			tools.ProposeGuidedEpic,
			tools.ProposeEpic,
			tools.InspectWorkspace,
			tools.QueryLens,
			tools.CreateDigest,
		} {
			if _, ok := registry.Get(string(candidateTool)); ok {
				names = append(names, string(candidateTool))
			}
		}
	}
	c.capturedTools = append(c.capturedTools, names)

	return func(yield func(llm.StreamChunk, error) bool) {
		if c.idx < len(c.responses) {
			resp := c.responses[c.idx]
			c.idx++
			yield(resp, nil)
		}
	}
}

func TestCognitionStep_DirectResponseAndToolYield(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner { return &teTestChatEngine{} }, graphDB)
	svc := svcManager.GetService("golang")

	registry := config.NewRegistry()
	space := &teTestThinkSpace{}
	registry.RegisterThinkState("golang", space)
	registry.RegisterConfig("golang", space.Config())

	parentAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-cog",
		ProjectID: "golang",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	_ = svc.InitializeChat(ctx, parentAddr)
	_ = svc.AppendUserPrompt(ctx, parentAddr, "Hello")

	t.Run("Direct Text Completion", func(t *testing.T) {
		client := &teTestModelClient{
			responses: []llm.StreamChunk{{Text: "Hi there!"}},
		}
		executor := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}

		step := steps.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, nil)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
			State:         flows.FlowState{Prompt: "Hello"},
		}, flows.FlowDirective{StepID: "mgr", Action: flows.ActionRunLLM})
		if err != nil {
			t.Fatalf("CognitionStep.Execute failed: %v", err)
		}
		if out.Text != "Hi there!" || out.ToolYielded {
			t.Errorf("unexpected CognitionStep outcome: %+v", out)
		}
	})

	t.Run("Yields Scaffold Signal From Manager", func(t *testing.T) {
		client := &teTestModelClient{
			responses: []llm.StreamChunk{{
				ToolCalls: []llm.ToolCall{{
					Name: "scaffold_thinkstate",
					Args: map[string]any{"target_think_state": "golang", "reasoning": "Initialize Go module"},
				}},
			}},
		}
		executor := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}
		gk := &spyGatekeeper{
			reviewDecision:   gate.ContextApprovalDecision{Approved: true},
			transitionAccept: true,
		}

		step := steps.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, gk)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
			State:         flows.FlowState{Prompt: "Scaffold Go"},
		}, flows.FlowDirective{StepID: "mgr", Action: flows.ActionRunLLM})
		if err != nil {
			t.Fatalf("CognitionStep.Execute failed: %v", err)
		}
		if !out.ToolYielded || out.YieldedKind != "transition" {
			t.Fatalf("expected transition tool yield from scaffold_thinkstate, got %+v", out)
		}
		if _, ok := out.YieldedData.(*signals.SignalTransition); !ok {
			t.Errorf("expected *signals.SignalTransition, got %T", out.YieldedData)
		}
	})

	t.Run("Executes Explicit Planner Role With Thinking Spec And Parent Trajectory On Flow SubGraph", func(t *testing.T) {
		cfg := thinkstate.Config{
			Name:         "golang",
			SystemPrompt: "Base Go rules.",
			Roles: thinkstate.RolesConfig{
				Manager: thinkstate.ManagerConfig{Model: "gemini-4-neon", Thinking: "low"},
				Planner: thinkstate.RoleConfig{
					Family:       "gemini",
					Model:        "gemini-4-carbon",
					Thinking:     "high",
					SystemPrompt: "You compile epic DAGs.",
				},
				Worker: thinkstate.WorkerConfig{Model: "gemini-4-hydrogen", PatcherInstructions: "JSON patches"},
			},
		}
		cfg.ApplyDefaults()
		goSpace := golang.New(cfg)
		registry.RegisterThinkState("golang", goSpace)
		registry.RegisterConfig("golang", cfg)

		flowID := uuid.NewV7()
		flowAddr := &thinkgraph.ChatAddress{
			ChatID:    "chat-cog",
			ProjectID: "golang",
			SubGraph: thinkgraph.SubGraph{
				Name:    thinkgraph.FlowSubGraphName(flowID),
				GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID},
			},
		}

		client := &teTestModelClient{
			responses: []llm.StreamChunk{{Text: `{"nodes":[]}`}},
		}
		executor := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}

		step := steps.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, nil)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			FlowAddress:   flowAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID: "plan_epic",
			Action: flows.ActionRunLLM,
			Cognition: &flows.CognitionSpec{
				Role:                 "planner",
				Prompt:               "Generate epic DAG",
				TargetSubGraph:       "flow",
				IncludeParentContext: true,
			},
		})
		if err != nil {
			t.Fatalf("CognitionStep(planner) failed: %v", err)
		}
		if out.Text != `{"nodes":[]}` {
			t.Errorf("unexpected planner output: %q", out.Text)
		}
		if client.capturedSpec.Name != "gemini-4-carbon" || client.capturedSpec.Thinking != "high" {
			t.Errorf("expected planner ModelSpec gemini-4-carbon (high), got %+v", client.capturedSpec)
		}
		if !strings.Contains(client.capturedBundle.Rules.Persona, "You compile epic DAGs.") {
			t.Errorf("expected planner system prompt in bundle persona, got %q", client.capturedBundle.Rules.Persona)
		}
		if client.capturedBundle.Rules.FormattingConstraints != "" {
			t.Errorf("expected non-worker role to omit worker patcher formatting constraints")
		}
		if len(client.capturedBundle.Trajectory.WorkingMemory) == 0 {
			t.Errorf("expected IncludeParentContext to include prior main conversation history")
		}
	})

	t.Run("Enforces Chat Vs Manager Tool Isolation Including Scaffold Exclusion On Chat", func(t *testing.T) {
		cfg := thinkstate.Config{
			Name:         "golang",
			SystemPrompt: "Base Go rules.",
			Roles: thinkstate.RolesConfig{
				Chat: thinkstate.ChatConfig{
					Family:       "gemini",
					Model:        "gemini-4-neon",
					Thinking:     "low",
					SystemPrompt: "Fast ideation partner.",
					Tools: thinkstate.ToolsConfig{
						EscalateToArchitect: thinkstate.ToolEscalateConfig{Description: "Escalate"},
					},
				},
				Manager: thinkstate.ManagerConfig{
					Family:       "gemini",
					Model:        "gemini-4-carbon",
					Thinking:     "high",
					SystemPrompt: "Lead Architect.",
					Tools: thinkstate.ToolsConfig{
						ProposeChange:     thinkstate.ToolProposeChangeConfig{Description: "Propose change"},
						ProposeGuidedEpic: thinkstate.ToolProposeEpicConfig{Description: "Propose guided epic"},
						ProposeEpic:       thinkstate.ToolProposeEpicConfig{Description: "Propose autonomous epic"},
						InspectWorkspace:  thinkstate.ToolInspectWorkspaceConfig{Description: "Inspect workspace"},
						QueryLens:         thinkstate.ToolQueryLensConfig{Description: "Query lens"},
					},
				},
				Worker: thinkstate.WorkerConfig{Model: "gemini-4-hydrogen"},
			},
		}
		cfg.ApplyDefaults()
		goSpace := golang.New(cfg)
		registry.RegisterThinkState("golang", goSpace)
		registry.RegisterConfig("golang", cfg)

		client := &toolInspectingModelClient{
			responses: []llm.StreamChunk{
				{
					ToolCalls: []llm.ToolCall{{
						Name: "escalate_to_architect",
						Args: map[string]any{
							"objective":        "Draft a refactor plan",
							"assigned_tags":    []any{"refactor"},
							"context_brief":    "Split models and helpers",
							"recommended_flow": "guided_epic",
						},
					}},
				},
				{
					Text: "Architect plan summary",
				},
			},
		}
		executor := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{
			thinkState:       "golang",
			branch:           "main",
			allowGuidedEpic:  true,
			allowAgenticEpic: false,
		}

		step := steps.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, nil)

		chatOut, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID: "chat",
			Action: flows.ActionRunLLM,
			Cognition: &flows.CognitionSpec{
				Role:               "chat",
				TargetSubGraph:     "parent",
				AnticipateResponse: true,
				AllowTools:         true,
			},
		})
		if err != nil {
			t.Fatalf("CognitionStep(chat) failed: %v", err)
		}
		if !chatOut.ToolYielded || chatOut.YieldedKind != "escalate" {
			t.Fatalf("expected escalate yield from chat role, got %+v", chatOut)
		}
		if client.capturedSpecs[0].Name != "gemini-4-neon" || client.capturedSpecs[0].Thinking != "low" {
			t.Errorf("expected chat ModelSpec gemini-4-neon (low), got %+v", client.capturedSpecs[0])
		}
		chatTools := client.capturedTools[0]
		if !slices.Contains(chatTools, "escalate_to_architect") ||
			!slices.Contains(chatTools, "inspect_workspace") ||
			!slices.Contains(chatTools, "query_lens") {
			t.Errorf("expected chat tools to include escalate_to_architect, inspect_workspace, and query_lens, got %v", chatTools)
		}
		if slices.Contains(chatTools, "scaffold_thinkstate") ||
			slices.Contains(chatTools, "propose_change") ||
			slices.Contains(chatTools, "propose_guided_epic") ||
			slices.Contains(chatTools, "propose_epic") {
			t.Errorf("chat role must never receive scaffold_thinkstate or propose_* tools, got %v", chatTools)
		}

		_, err = step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID: "manager",
			Action: flows.ActionRunLLM,
			Cognition: &flows.CognitionSpec{
				Role:               "manager",
				ContextDigest:      "[Escalation Brief]: Split models and helpers",
				TargetSubGraph:     "parent",
				AnticipateResponse: true,
				AllowTools:         true,
			},
		})
		if err != nil {
			t.Fatalf("CognitionStep(manager) failed: %v", err)
		}
		if client.capturedSpecs[1].Name != "gemini-4-carbon" || client.capturedSpecs[1].Thinking != "high" {
			t.Errorf("expected manager ModelSpec gemini-4-carbon (high), got %+v", client.capturedSpecs[1])
		}
		mgrTools := client.capturedTools[1]
		if !slices.Contains(mgrTools, "scaffold_thinkstate") ||
			!slices.Contains(mgrTools, "propose_change") ||
			!slices.Contains(mgrTools, "propose_guided_epic") ||
			!slices.Contains(mgrTools, "inspect_workspace") {
			t.Errorf("expected manager tools to include scaffold_thinkstate, propose_change, propose_guided_epic, and inspect_workspace, got %v", mgrTools)
		}
		if slices.Contains(mgrTools, "propose_epic") || slices.Contains(mgrTools, "escalate_to_architect") {
			t.Errorf("expected autonomous propose_epic and escalate_to_architect to be withheld on manager when AllowAgenticEpic=false, got %v", mgrTools)
		}
	})

	t.Run("AsideLaneEnforcesReadOnlyToolsDowngradesHighThinkingDelegatesContextGateAndSkipsDigestion", func(t *testing.T) {
		cfg := thinkstate.Config{
			Name:         "golang",
			SystemPrompt: "Base Go rules.",
			Roles: thinkstate.RolesConfig{
				Manager: thinkstate.ManagerConfig{
					Family:   "gemini",
					Model:    "gemini-4-carbon",
					Thinking: "high",
					Tools: thinkstate.ToolsConfig{
						ProposeChange:     thinkstate.ToolProposeChangeConfig{Description: "Propose change"},
						ProposeGuidedEpic: thinkstate.ToolProposeEpicConfig{Description: "Propose guided epic"},
						InspectWorkspace:  thinkstate.ToolInspectWorkspaceConfig{Description: "Inspect"},
						QueryLens:         thinkstate.ToolQueryLensConfig{Description: "Query lens"},
					},
				},
				Worker: thinkstate.WorkerConfig{Model: "gemini-4-hydrogen"},
			},
		}
		cfg.ApplyDefaults()
		goSpace := golang.New(cfg)
		registry.RegisterThinkState("golang", goSpace)
		registry.RegisterConfig("golang", cfg)

		asideUUID := uuid.NewV7()
		asideAddr := &thinkgraph.ChatAddress{
			ChatID:    "chat-cog",
			ProjectID: "golang",
			SubGraph: thinkgraph.SubGraph{
				Name:    thinkgraph.AsideSubGraphName(asideUUID),
				GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID},
			},
		}
		_ = svc.AppendUserPrompt(ctx, asideAddr, "Quick aside question")

		client := &toolInspectingModelClient{
			responses: []llm.StreamChunk{{Text: "Fast aside answer"}},
		}
		executor := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		digestionSpy := &spyDigestionTrigger{}
		approvingGK := &spyGatekeeper{reviewDecision: gate.ContextApprovalDecision{Approved: true}}
		sess := &stubSessionState{thinkState: "golang", branch: "main", allowGuidedEpic: true, allowAgenticEpic: true}

		step := steps.NewCognitionStep(logger, sess, registry, svc, assembler, nil, digestionSpy, executor, nil, approvingGK)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: asideAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID: "aside",
			Action: flows.ActionRunLLM,
			Cognition: &flows.CognitionSpec{
				Role:               "manager",
				TargetSubGraph:     "parent",
				AnticipateResponse: true,
				AllowTools:         true,
			},
		})
		if err != nil {
			t.Fatalf("CognitionStep(aside) failed: %v", err)
		}
		if out.Text != "Fast aside answer" || out.Aborted {
			t.Fatalf("unexpected aside outcome: %+v", out)
		}
		if !approvingGK.reviewCalled || !strings.Contains(approvingGK.lastTurnContext.PreviewMarkdown, "Aside Turn Context Preview") {
			t.Errorf("expected aside lane to invoke ReviewContext on provided gatekeeper with Aside preview title, called=%v", approvingGK.reviewCalled)
		}
		if digestionSpy.calls != 0 {
			t.Errorf("expected aside lane to skip EvaluateAndTrigger digestion, got %d calls", digestionSpy.calls)
		}
		if client.capturedSpecs[0].Thinking != "low" {
			t.Errorf("expected aside lane without chat role to downgrade thinking='high' to 'low', got %+v", client.capturedSpecs[0])
		}
		asideTools := client.capturedTools[0]
		if slices.Contains(asideTools, "propose_change") ||
			slices.Contains(asideTools, "propose_guided_epic") ||
			slices.Contains(asideTools, "scaffold_thinkstate") ||
			slices.Contains(asideTools, "escalate_to_architect") {
			t.Errorf("mutating/escalating tools leaked onto aside lane: %v", asideTools)
		}
		if !slices.Contains(asideTools, "inspect_workspace") || !slices.Contains(asideTools, "query_lens") {
			t.Errorf("expected read-only tools [inspect_workspace, query_lens] on aside lane, got %v", asideTools)
		}
	})

	t.Run("ChatRoleInspectWorkspaceRunsReadOnlyScoutOffMainTimeline", func(t *testing.T) {
		wbDir := svc.WorkbenchDirectory("golang")
		mainGoPath := filepath.Join(wbDir, "src", "cmd", "server", "main.go")
		if err := os.MkdirAll(filepath.Dir(mainGoPath), 0755); err != nil {
			t.Fatalf("MkdirAll failed: %v", err)
		}
		rawMainCode := "package main\n\nimport \"net/http\"\n\nconst SECRET_RAW_CODE_LINE = 1\n\nfunc main() { _ = http.ListenAndServe(\":8080\", nil) }\n"
		if err := os.WriteFile(mainGoPath, []byte(rawMainCode), 0644); err != nil {
			t.Fatalf("WriteFile(main.go) failed: %v", err)
		}

		cfg := thinkstate.Config{
			Name:         "golang",
			SystemPrompt: "Go environment.",
			Roles: thinkstate.RolesConfig{
				Chat: thinkstate.ChatConfig{
					Family:   "gemini",
					Model:    "gemini-4-neon",
					Thinking: "low",
					Tools: thinkstate.ToolsConfig{
						EscalateToArchitect: thinkstate.ToolEscalateConfig{Description: "Escalate"},
						InspectWorkspace:    thinkstate.ToolInspectWorkspaceConfig{Description: "Inspect files"},
					},
				},
				Manager: thinkstate.ManagerConfig{
					Family:   "gemini",
					Model:    "gemini-4-carbon",
					Thinking: "high",
				},
				Scout: thinkstate.RoleConfig{
					Family:   "gemini",
					Model:    "gemini-4-neon",
					Thinking: "low",
				},
				Worker: thinkstate.WorkerConfig{Model: "gemini-4-hydrogen"},
			},
		}
		cfg.ApplyDefaults()
		goSpace := golang.New(cfg)
		registry.RegisterThinkState("golang", goSpace)
		registry.RegisterConfig("golang", cfg)

		client := &toolInspectingModelClient{
			responses: []llm.StreamChunk{
				{
					ToolCalls: []llm.ToolCall{{
						Name: "inspect_workspace",
						Args: map[string]any{
							"question": "Does cmd/server/main.go configure http.Server timeouts or graceful shutdown?",
							"paths":    []any{"src/cmd/server"},
						},
					}},
				},
				{
					Text: "src/cmd/server/main.go calls bare http.ListenAndServe(\":8080\", nil) with no timeouts or signal handling.",
				},
				{
					Text: "Right now src/cmd/server/main.go uses bare http.ListenAndServe(\":8080\", nil) without timeouts or graceful shutdown.",
				},
			},
		}

		executor := turn.NewTurnExecutor(logger, client, svc)
		assembler := bundle.NewBundleAssemblerWithWorkspaceFS(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot, svc.WorkspaceFS)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}

		step := steps.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, nil)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
		}, flows.FlowDirective{
			StepID: "chat",
			Action: flows.ActionRunLLM,
			Cognition: &flows.CognitionSpec{
				Role:               "chat",
				TargetSubGraph:     "parent",
				AnticipateResponse: true,
				AllowTools:         true,
			},
		})
		if err != nil {
			t.Fatalf("CognitionStep(chat + inspect_workspace) failed: %v", err)
		}
		if out.ToolYielded || !strings.Contains(out.Text, "bare http.ListenAndServe") {
			t.Fatalf("expected grounded final chat answer, got %+v", out)
		}
		if len(client.capturedBundles) != 3 {
			t.Fatalf("expected 3 LLM calls (chat -> scout -> chat), got %d", len(client.capturedBundles))
		}
		if len(client.capturedBundles[1].Workbench) != 1 || !strings.Contains(client.capturedBundles[1].Workbench[0].Content, "SECRET_RAW_CODE_LINE") {
			t.Errorf("expected scout bundle to materialize src/cmd/server/main.go, got %+v", client.capturedBundles[1].Workbench)
		}
		mainNodes, _ := graphDB.GetSubGraphTimeline(ctx, parentAddr, parentAddr.GraphID)
		for _, n := range mainNodes {
			if strings.Contains(n.Content, "SECRET_RAW_CODE_LINE") {
				t.Errorf("raw source code leaked onto main timeline node: %+v", n)
			}
		}
	})
}
