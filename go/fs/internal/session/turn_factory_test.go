package session_test

import (
	"testing"
	"testing/fstest"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
)

type tfStubSessionState struct {
	activeState string
}

func (s tfStubSessionState) ActiveThinkState() string                               { return s.activeState }
func (s tfStubSessionState) DigestionHorizon() uuid.UUID                            { return uuid.Nil() }
func (s tfStubSessionState) ActiveBranch() string                                   { return "main" }
func (s tfStubSessionState) WrapPolicyGatekeeper(g turn.Gatekeeper) turn.Gatekeeper { return g }
func (s tfStubSessionState) EvictSubGraph(branch string)                            {}

type tfNamedFlow struct{ name string }

func (f tfNamedFlow) Name() string  { return f.name }
func (f tfNamedFlow) MaxSteps() int { return 1 }
func (f tfNamedFlow) Next(state flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionFinish}
}

func TestTurnRunnerFactory_ResolveDelegateFlowPrecedence(t *testing.T) {
	registry := config.NewRegistry()
	err := registry.LoadFS(fstest.MapFS{
		"configs.yaml": &fstest.MapFile{
			Data: []byte(`
fanout:
  type: "flow"
  name: "Default FanOut"
  retry_prompt: "r"
  review_prompt: "v"
  refine_prompt: "f"
  synthesize_prompt: "s"
  synthesis_review_prompt: "sr"
custom_pipe:
  type: "flow"
  driver: "pipeline"
  name: "Custom Pipeline"
  steps:
    - id: "s1"
      kind: "llm"
      prompt: "hello"
golang:
  type: "thinkstate"
  name: "golang"
  default_flow: "custom_pipe"
intake:
  type: "thinkstate"
  name: "intake"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	fallback := tfNamedFlow{name: "FallbackFlow"}

	// 1. Active ThinkState's default_flow ("custom_pipe") takes precedence over fallbackFlow
	goFactory := session.NewTurnRunnerFactory(nil, tfStubSessionState{activeState: "golang"}, registry, nil, nil, nil, nil, nil, fallback)
	if got := goFactory.ResolveDelegateFlow(); got == nil || got.Name() != "Custom Pipeline" {
		t.Errorf("expected 'Custom Pipeline' from golang default_flow, got %v", got)
	}

	// 2. ThinkState without default_flow falls back to explicit fallbackFlow
	intakeFactory := session.NewTurnRunnerFactory(nil, tfStubSessionState{activeState: "intake"}, registry, nil, nil, nil, nil, nil, fallback)
	if got := intakeFactory.ResolveDelegateFlow(); got != fallback {
		t.Errorf("expected explicit fallbackFlow when default_flow is unset, got %v", got)
	}

	// 3. When fallbackFlow is also nil, falls back to registry's "fanout" flow
	noFallbackFactory := session.NewTurnRunnerFactory(nil, tfStubSessionState{activeState: "intake"}, registry, nil, nil, nil, nil, nil, nil)
	if got := noFallbackFactory.ResolveDelegateFlow(); got == nil || got.Name() != "FanOutFlow" {
		t.Errorf("expected registry 'fanout' fallback, got %v", got)
	}
}
