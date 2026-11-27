package turn_test

import (
	"context"
	"iter"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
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
	gk               turn.Gatekeeper
	evicted          []string
}

func (s *stubSessionState) ActiveThinkState() string    { return s.thinkState }
func (s *stubSessionState) DigestionHorizon() uuid.UUID { return s.horizon }
func (s *stubSessionState) ActiveBranch() string        { return s.branch }
func (s *stubSessionState) AllowGuidedEpic() bool       { return s.allowGuidedEpic }
func (s *stubSessionState) AllowAgenticEpic() bool      { return s.allowAgenticEpic }
func (s *stubSessionState) WrapPolicyGatekeeper(g turn.Gatekeeper) turn.Gatekeeper {
	if s.gk != nil {
		return s.gk
	}
	return g
}
func (s *stubSessionState) EvictSubGraph(branch string) {
	s.evicted = append(s.evicted, branch)
}

type toolInspectingModelClient struct {
	responses       []llm.StreamChunk
	idx             int
	capturedModels  []string
	capturedTools   [][]string
	capturedBundles []cognition.ThinkBundle
}

func (c *toolInspectingModelClient) GenerateContentStream(
	ctx context.Context,
	model string,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	cfg thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedModels = append(c.capturedModels, model)
	c.capturedBundles = append(c.capturedBundles, bundle)

	var names []string
	if registry != nil {
		for _, candidate := range []tools.ToolName{
			tools.TransitionThinkState,
			tools.EscalateToArchitect,
			tools.ProposeChange,
			tools.ProposeGuidedEpic,
			tools.ProposeEpic,
			tools.QueryLens,
			tools.CreateDigest,
		} {
			if _, ok := registry.Get(string(candidate)); ok {
				names = append(names, string(candidate))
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
		assembler := turn.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}

		step := turn.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, nil)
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

	t.Run("Yields Transition Signal", func(t *testing.T) {
		client := &teTestModelClient{
			responses: []llm.StreamChunk{{
				ToolCalls: []llm.ToolCall{{
					Name: "transition_workspace",
					Args: map[string]any{"target_think_state": "golang", "reasoning": "code"},
				}},
			}},
		}
		executor := turn.NewTurnExecutor(logger, client, svc)
		assembler := turn.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}
		gk := &spyGatekeeper{
			reviewDecision:   turn.ContextApprovalDecision{Approved: true},
			transitionAccept: true,
		}

		step := turn.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, gk)
		out, err := step.Execute(ctx, &flows.ExecutionContext{
			ParentAddress: parentAddr,
			TurnID:        uuid.NewV7(),
			State:         flows.FlowState{Prompt: "Switch"},
		}, flows.FlowDirective{StepID: "mgr", Action: flows.ActionRunLLM})
		if err != nil {
			t.Fatalf("CognitionStep.Execute failed: %v", err)
		}
		if !out.ToolYielded || out.YieldedKind != "transition" {
			t.Fatalf("expected transition tool yield, got %+v", out)
		}
		if _, ok := out.YieldedData.(*signals.SignalTransition); !ok {
			t.Errorf("expected *signals.SignalTransition, got %T", out.YieldedData)
		}
	})

	t.Run("Executes Named Planner Role With Parent Trajectory On Flow SubGraph", func(t *testing.T) {
		cfg := thinkstate.Config{
			Name:         "golang",
			SystemPrompt: "Base Go rules.",
			Roles: thinkstate.RolesConfig{
				Manager: thinkstate.ManagerConfig{Model: "gemini-3.8-flash"},
				Worker:  thinkstate.WorkerConfig{Model: "gemini-4-hydrogen", PatcherInstructions: "JSON patches"},
				Extra: map[string]thinkstate.RoleConfig{
					"planner": {
						Model:        "gemini-4-hydrogen",
						SystemPrompt: "You compile epic DAGs.",
					},
				},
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
		assembler := turn.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{thinkState: "golang", branch: "main"}

		step := turn.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, nil)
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
		if client.capturedModel != "gemini-4-hydrogen" {
			t.Errorf("expected planner role model 'gemini-4-hydrogen', got %q", client.capturedModel)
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

	t.Run("Enforces Chat Vs Manager Tool Isolation And Yields SignalEscalate", func(t *testing.T) {
		cfg := thinkstate.Config{
			Name:         "golang",
			SystemPrompt: "Base Go rules.",
			Roles: thinkstate.RolesConfig{
				Chat: thinkstate.ChatConfig{
					Model:        "gemini-3.8-flash",
					SystemPrompt: "Fast ideation partner.",
					Tools: thinkstate.ToolsConfig{
						EscalateToArchitect: thinkstate.ToolEscalateConfig{Description: "Escalate"},
					},
				},
				Manager: thinkstate.ManagerConfig{
					Model:        "gemini-4-carbon",
					SystemPrompt: "Lead Architect.",
					Tools: thinkstate.ToolsConfig{
						ProposeChange:     thinkstate.ToolProposeChangeConfig{Description: "Propose change"},
						ProposeGuidedEpic: thinkstate.ToolProposeEpicConfig{Description: "Propose guided epic"},
						ProposeEpic:       thinkstate.ToolProposeEpicConfig{Description: "Propose autonomous epic"},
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
		assembler := turn.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), registry, workspaceRoot)
		sess := &stubSessionState{
			thinkState:       "golang",
			branch:           "main",
			allowGuidedEpic:  true,
			allowAgenticEpic: false,
		}

		step := turn.NewCognitionStep(logger, sess, registry, svc, assembler, nil, nil, executor, nil, nil)

		// 1. Run "chat" role: must use gemini-3.8-flash, include escalate_to_architect + query_lens, and exclude all propose_* tools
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
		if client.capturedModels[0] != "gemini-3.8-flash" {
			t.Errorf("expected chat model 'gemini-3.8-flash', got %q", client.capturedModels[0])
		}
		chatTools := client.capturedTools[0]
		if !slices.Contains(chatTools, "escalate_to_architect") || !slices.Contains(chatTools, "query_lens") {
			t.Errorf("expected chat tools to include escalate_to_architect and query_lens, got %v", chatTools)
		}
		if slices.Contains(chatTools, "propose_change") || slices.Contains(chatTools, "propose_guided_epic") || slices.Contains(chatTools, "propose_epic") {
			t.Errorf("chat role must never receive propose_* tools, got %v", chatTools)
		}

		// 2. Run "manager" role: must use gemini-4-carbon, include propose_change + propose_guided_epic, and withhold propose_epic while AllowAgenticEpic=false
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
		if client.capturedModels[1] != "gemini-4-carbon" {
			t.Errorf("expected manager model 'gemini-4-carbon', got %q", client.capturedModels[1])
		}
		mgrTools := client.capturedTools[1]
		if !slices.Contains(mgrTools, "propose_change") || !slices.Contains(mgrTools, "propose_guided_epic") {
			t.Errorf("expected manager tools to include propose_change and propose_guided_epic, got %v", mgrTools)
		}
		if slices.Contains(mgrTools, "propose_epic") || slices.Contains(mgrTools, "escalate_to_architect") {
			t.Errorf("expected autonomous propose_epic and escalate_to_architect to be withheld on manager when AllowAgenticEpic=false, got %v", mgrTools)
		}
	})
}
