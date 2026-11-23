package turn_test

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type stubSessionState struct {
	thinkState string
	horizon    uuid.UUID
	branch     string
	gk         turn.Gatekeeper
	evicted    []string
}

func (s *stubSessionState) ActiveThinkState() string    { return s.thinkState }
func (s *stubSessionState) DigestionHorizon() uuid.UUID { return s.horizon }
func (s *stubSessionState) ActiveBranch() string        { return s.branch }
func (s *stubSessionState) WrapPolicyGatekeeper(g turn.Gatekeeper) turn.Gatekeeper {
	if s.gk != nil {
		return s.gk
	}
	return g
}
func (s *stubSessionState) EvictSubGraph(branch string) {
	s.evicted = append(s.evicted, branch)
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

	svcManager := workspace.NewServiceManager(logger, workspaceRoot, func(string) workspace.ChatVersioner { return &teTestChatEngine{} }, graphDB)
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
		gk := &spyGatekeeper{transitionAccept: true}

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
}
