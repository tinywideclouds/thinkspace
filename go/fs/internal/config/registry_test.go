package config_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type mockRegistryThinkSpace struct {
	cfg thinkstate.Config
}

func (m *mockRegistryThinkSpace) Config() thinkstate.Config                              { return m.cfg }
func (m *mockRegistryThinkSpace) Verifier() thinkstate.Verifier                          { return nil }
func (m *mockRegistryThinkSpace) Mapbook() thinkstate.Mapbook                            { return nil }
func (m *mockRegistryThinkSpace) Patcher() workbench.Patcher                             { return nil }
func (m *mockRegistryThinkSpace) Initialize(ctx context.Context, directory string) error { return nil }
func (m *mockRegistryThinkSpace) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspaceRoot string) error {
	return nil
}

func TestRegistry_MethodsAndModelIntentionResolution(t *testing.T) {
	// Intentionally name alpha.yaml so it loads alphabetically BEFORE models.yaml
	mockFS := fstest.MapFS{
		"alpha.yaml": &fstest.MapFile{
			Data: []byte(`
golang:
  type: "thinkstate"
  name: "Golang Environment"
  default_flow: "plan_and_build"
  roles:
    chat:
      intention: "simple_chat"
    manager:
      intention: "architect"
    wave_reviewer:
      intention: "wave_review"
      thinking: "max"
    worker:
      intention: "code_generation"
    synthesis:
      intention: "synthesis"
    memory_distiller:
      intention: "memory_distillation"
concept:
  type: "thinkstate"
  name: "concept"
  roles:
    manager:
      model: "gemini-custom-explicit"
fanout:
  type: "flow"
  name: "Parallel FanOut"
  retry_prompt: "Retry"
  review_prompt: "Review"
  refine_prompt: "Refine"
  synthesize_prompt: "Synthesize"
  synthesis_review_prompt: "Summary"
plan_and_build:
  type: "flow"
  driver: "pipeline"
  name: "Plan and Build"
  steps:
    - id: "plan"
      kind: "llm"
      prompt: "Draft a plan"
    - id: "approve"
      kind: "gate"
      gate_type: "approval"
      prompt_from: "plan"
    - id: "execute"
      kind: "flow"
      flow: "fanout"
      when: "approve.approved"
digest:
  type: "core"
  name: "Digest Manager"
gemini:
  version: 1
  type: "provider"
  driver: "gemini"
  name: "Google Gemini Provider"
  thinking_levels:
    low: "LOW"
    medium: "MEDIUM"
    high: "HIGH"
    max: "XHIGH"
`),
		},
		"models.yaml": &fstest.MapFile{
			Data: []byte(`
models:
  version: 3
  type: "core"
  name: "Model Intentions"
  intentions:
    simple_chat:
      family: "gemini"
      name: "gemini-4-neon"
      thinking: "low"
    architect:
      family: "gemini"
      name: "gemini-4-carbon"
      thinking: "high"
    wave_review:
      family: "gemini"
      name: "gemini-4-carbon"
      thinking: "high"
    code_generation:
      family: "gemini"
      name: "gemini-4-hydrogen"
      thinking: "medium"
    synthesis:
      family: "gemini"
      name: "gemini-4-hydrogen"
      thinking: "high"
    memory_distillation:
      family: "gemini"
      name: "gemini-4-neon"
      thinking: "low"
`),
		},
	}

	registry := config.NewRegistry()
	if err := registry.LoadFS(mockFS, "."); err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	spaceCfg, ok := registry.GetConfig("golang")
	if !ok {
		t.Fatalf("GetConfig: Expected to find 'golang'")
	}
	if spaceCfg.Name != "Golang Environment" {
		t.Errorf("GetConfig: Expected Name 'Golang Environment', got %q", spaceCfg.Name)
	}
	if spaceCfg.DefaultFlow != "plan_and_build" {
		t.Errorf("GetConfig: Expected DefaultFlow 'plan_and_build', got %q", spaceCfg.DefaultFlow)
	}

	chatSpec := spaceCfg.RoleModelSpec("chat")
	if chatSpec.Family != "gemini" || chatSpec.Name != "gemini-4-neon" || chatSpec.Thinking != "low" {
		t.Errorf("expected chat intention 'simple_chat' to resolve to gemini-4-neon (low), got %+v", chatSpec)
	}

	mgrSpec := spaceCfg.RoleModelSpec("manager")
	if mgrSpec.Family != "gemini" || mgrSpec.Name != "gemini-4-carbon" || mgrSpec.Thinking != "high" {
		t.Errorf("expected manager intention 'architect' to resolve to gemini-4-carbon (high), got %+v", mgrSpec)
	}

	waveSpec := spaceCfg.RoleModelSpec("wave_reviewer")
	if waveSpec.Name != "gemini-4-carbon" || waveSpec.Thinking != "max" {
		t.Errorf("expected wave_reviewer thinking override 'max' over intention 'wave_review', got %+v", waveSpec)
	}

	wrkSpec := spaceCfg.RoleModelSpec("worker")
	if wrkSpec.Name != "gemini-4-hydrogen" || wrkSpec.Thinking != "medium" {
		t.Errorf("expected worker intention 'code_generation' to resolve to gemini-4-hydrogen (medium), got %+v", wrkSpec)
	}

	synthSpec := spaceCfg.RoleModelSpec("synthesis")
	if synthSpec.Name != "gemini-4-hydrogen" || synthSpec.Thinking != "high" {
		t.Errorf("expected synthesis intention 'synthesis' to resolve to gemini-4-hydrogen (high), got %+v", synthSpec)
	}

	distillSpec := spaceCfg.RoleModelSpec("memory_distiller")
	if distillSpec.Name != "gemini-4-neon" || distillSpec.Thinking != "low" {
		t.Errorf("expected memory_distiller intention 'memory_distillation' to resolve to gemini-4-neon (low), got %+v", distillSpec)
	}

	conceptCfg, ok := registry.GetConfig("concept")
	if !ok || conceptCfg.Roles.Manager.Model != "gemini-custom-explicit" {
		t.Errorf("expected unmapped explicit model ID to pass through unchanged, got %q", conceptCfg.Roles.Manager.Model)
	}

	flowCfg, err := registry.GetFanOutConfig()
	if err != nil {
		t.Fatalf("GetFanOutConfig failed: %v", err)
	}
	if flowCfg.Name != "Parallel FanOut" {
		t.Errorf("Expected flow name 'Parallel FanOut', got %q", flowCfg.Name)
	}

	fanoutFlow, err := registry.ResolveFlow("fanout")
	if err != nil || fanoutFlow.Name() != "FanOutFlow" {
		t.Fatalf("expected ResolveFlow('fanout') to return FanOutFlow, got %v (err=%v)", fanoutFlow, err)
	}

	pipelineFlow, err := registry.ResolveFlow("plan_and_build")
	if err != nil || pipelineFlow.Name() != "Plan and Build" {
		t.Fatalf("expected ResolveFlow('plan_and_build') to return PipelineFlow 'Plan and Build', got %v (err=%v)", pipelineFlow, err)
	}

	approved := true
	subDir := pipelineFlow.Next(flows.FlowState{
		CompletedSteps: map[string]bool{"plan": true, "approve": true},
		PlanApproved:   &approved,
		StepOutputs: map[string]flows.StepResult{
			"approve": {Approved: true},
		},
	})
	if subDir.Action != flows.ActionSubFlow || subDir.SubFlow == nil || subDir.SubFlow.Name() != "FanOutFlow" {
		t.Errorf("expected PipelineFlow to resolve nested FanOutFlow via registry, got %+v", subDir)
	}

	type mockConfig struct {
		Name string `yaml:"name"`
	}
	var coreCfg mockConfig
	if err := registry.DecodeCoreConfig("digest", &coreCfg); err != nil {
		t.Fatalf("DecodeCoreConfig failed: %v", err)
	}
	if coreCfg.Name != "Digest Manager" {
		t.Errorf("Expected core name 'Digest Manager', got %q", coreCfg.Name)
	}

	var provCfg config.ProviderHeader
	if err := registry.DecodeProviderConfig("gemini", &provCfg); err != nil {
		t.Fatalf("DecodeProviderConfig failed: %v", err)
	}
	if provCfg.Name != "Google Gemini Provider" || provCfg.ThinkingLevels["max"] != "XHIGH" {
		t.Errorf("unexpected decoded provider config: %+v", provCfg)
	}
}

type customDriverFlow struct {
	label string
}

func (f *customDriverFlow) Name() string  { return f.label }
func (f *customDriverFlow) MaxSteps() int { return 1 }
func (f *customDriverFlow) Next(state flows.FlowState) flows.FlowDirective {
	return flows.FlowDirective{Action: flows.ActionFinish}
}

func TestRegistry_RegisterFlowFactoryAndInstance(t *testing.T) {
	registry := config.NewRegistry()
	registry.RegisterFlowFactory("custom_driver", func(node yaml.Node, _ flows.FlowResolver) (flows.Flow, error) {
		var raw struct {
			Label string `yaml:"label"`
		}
		if err := node.Decode(&raw); err != nil {
			return nil, err
		}
		return &customDriverFlow{label: raw.Label}, nil
	})

	err := registry.LoadFS(fstest.MapFS{
		"custom.yaml": &fstest.MapFile{
			Data: []byte(`
my_custom_flow:
  type: "flow"
  driver: "custom_driver"
  label: "Custom Driver Instance"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	resolved, err := registry.ResolveFlow("my_custom_flow")
	if err != nil || resolved.Name() != "Custom Driver Instance" {
		t.Fatalf("expected custom flow factory output, got %v (err=%v)", resolved, err)
	}

	direct := &customDriverFlow{label: "Direct Flow"}
	registry.RegisterFlow("direct_flow", direct)
	resolvedDirect, err := registry.ResolveFlow("direct_flow")
	if err != nil || resolvedDirect != direct {
		t.Fatalf("expected directly registered flow, got %v (err=%v)", resolvedDirect, err)
	}
}

func TestRegistry_LoadFS_ReportsInvalidFlowWithoutBlockingSubsequentThinkStates(t *testing.T) {
	mockFS := fstest.MapFS{
		"fanout.yaml": &fstest.MapFile{
			Data: []byte(`
fanout:
  type: "flow"
  name: "Parallel FanOut"
  retry_prompt: "Retry"
`),
		},
		"golang.yaml": &fstest.MapFile{
			Data: []byte(`
golang:
  type: "thinkstate"
  name: "Golang Environment"
`),
		},
		"intake.yaml": &fstest.MapFile{
			Data: []byte(`
intake:
  type: "thinkstate"
  name: "Intake"
`),
		},
	}

	registry := config.NewRegistry()
	err := registry.LoadFS(mockFS, ".")
	if err == nil {
		t.Fatalf("expected LoadFS to return error for invalid fanout config, got nil")
	}
	if !strings.Contains(err.Error(), "fanout.yaml") {
		t.Errorf("expected error to identify failing file fanout.yaml, got: %v", err)
	}

	if _, ok := registry.GetThinkState("golang"); !ok {
		t.Errorf("expected 'golang' think state to still load when fanout.yaml fails validation")
	}
	if _, ok := registry.GetThinkState("intake"); !ok {
		t.Errorf("expected 'intake' think state to still load when fanout.yaml fails validation")
	}
}

func TestRegistry_ManualRegistration(t *testing.T) {
	registry := config.NewRegistry()

	cfg := thinkstate.Config{Name: "Mock Domain"}
	mockSpace := &mockRegistryThinkSpace{cfg: cfg}

	registry.RegisterThinkState("mock-domain", mockSpace)
	registry.RegisterConfig("mock-domain", cfg)

	retrievedSpace, ok := registry.GetThinkState("mock-domain")
	if !ok {
		t.Fatalf("Expected to find manually registered think state")
	}
	if retrievedSpace.Config().Name != "Mock Domain" {
		t.Errorf("Expected think state name 'Mock Domain', got '%s'", retrievedSpace.Config().Name)
	}

	retrievedCfg, ok := registry.GetConfig("mock-domain")
	if !ok {
		t.Fatalf("Expected to find manually registered config")
	}
	if retrievedCfg.Name != "Mock Domain" {
		t.Errorf("Expected config name 'Mock Domain', got '%s'", retrievedCfg.Name)
	}
}
