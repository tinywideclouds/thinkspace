package config_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"

	thinkstate_runtime "github.com/tinywideclouds.com/thinkspace/internal/runtime/thinkstate"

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

func (m *mockRegistryThinkSpace) Config() thinkstate.Config                               { return m.cfg }
func (m *mockRegistryThinkSpace) Verifier() thinkstate.Verifier                           { return nil }
func (m *mockRegistryThinkSpace) Mapbook() thinkstate.Mapbook                             { return nil }
func (m *mockRegistryThinkSpace) Patcher() workbench.Patcher                              { return nil }
func (m *mockRegistryThinkSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (m *mockRegistryThinkSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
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
      model: "fast"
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
  version: 5
  type: "provider"
  driver: "gemini"
  name: "Google Gemini Provider"
  thinking_levels:
    low: "LOW"
    medium: "MEDIUM"
    high: "HIGH"
    max: "XHIGH"
  models:
    helium:
      wire_name: "gemini-4-helium"
      description: "Fast generation"
    neon:
      wire_name: "gemini-4-neon"
      description: "Conversational reasoning"
    carbon:
      wire_name: "gemini-4-carbon"
      description: "Architectural planning"
`),
		},
		"models.yaml": &fstest.MapFile{
			Data: []byte(`
models:
  version: 9
  type: "core"
  name: "Models & Cognitive Intentions"
  default_router: "off"
  model_tiers:
    fast: "gemini/helium"
    chat: "gemini/neon"
    deep: "gemini/carbon"
  intentions:
    simple_chat:
      model: "chat"
      thinking: "low"
    architect:
      model: "deep"
      thinking: "high"
    wave_review:
      model: "deep"
      thinking: "high"
    code_generation:
      model: "fast"
      thinking: "medium"
    synthesis:
      model: "fast"
      thinking: "high"
    memory_distillation:
      model: "chat"
      thinking: "low"
`),
		},
	}

	registry := config.NewRegistry()
	if err := registry.LoadFS(mockFS, "."); err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	availModels := registry.AvailableModels()
	if len(availModels) != 3 || availModels[0].ID != "chat" || availModels[1].ID != "deep" || availModels[2].ID != "fast" {
		t.Fatalf("expected 3 sorted available_models [chat, deep, fast], got %+v", availModels)
	}
	if fastModel, ok := registry.LookupModel("fast"); !ok || fastModel.Name != "gemini-4-helium" {
		t.Errorf("expected LookupModel('fast') -> gemini-4-helium, got %+v (ok=%v)", fastModel, ok)
	}
	if byRef, ok := registry.LookupModel("gemini/neon"); !ok || byRef.ID != "chat" || byRef.Name != "gemini-4-neon" {
		t.Errorf("expected LookupModel('gemini/neon') -> tier 'chat' (gemini-4-neon), got %+v (ok=%v)", byRef, ok)
	}
	if byWireName, ok := registry.LookupModel("gemini-4-carbon"); !ok || byWireName.ID != "deep" {
		t.Errorf("expected LookupModel('gemini-4-carbon') -> ID 'deep', got %+v (ok=%v)", byWireName, ok)
	}
	if registry.DefaultRouterMode() != "off" {
		t.Errorf("expected DefaultRouterMode 'off', got %q", registry.DefaultRouterMode())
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
	if wrkSpec.Name != "gemini-4-helium" || wrkSpec.Thinking != "medium" {
		t.Errorf("expected worker intention 'code_generation' to resolve to gemini-4-helium (medium), got %+v", wrkSpec)
	}

	synthSpec := spaceCfg.RoleModelSpec("synthesis")
	if synthSpec.Name != "gemini-4-helium" || synthSpec.Thinking != "high" {
		t.Errorf("expected synthesis intention 'synthesis' to resolve to gemini-4-helium (high), got %+v", synthSpec)
	}

	distillSpec := spaceCfg.RoleModelSpec("memory_distiller")
	if distillSpec.Name != "gemini-4-neon" || distillSpec.Thinking != "low" {
		t.Errorf("expected memory_distiller intention 'memory_distillation' to resolve to gemini-4-neon (low), got %+v", distillSpec)
	}

	conceptCfg, ok := registry.GetConfig("concept")
	if !ok || conceptCfg.Roles.Manager.Model != "gemini-4-helium" {
		t.Errorf("expected role model alias 'fast' to resolve to 'gemini-4-helium', got %q", conceptCfg.Roles.Manager.Model)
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

	// Cross-file sync check: separate models.yaml referencing a missing model in gemini.yaml must return an error!
	outOfSyncReg := config.NewRegistry()
	syncErr := outOfSyncReg.LoadFS(fstest.MapFS{
		"gemini.yaml": &fstest.MapFile{
			Data: []byte(`
gemini:
  version: 5
  type: "provider"
  driver: "gemini"
  name: "Gemini"
  thinking_levels:
    low: "LOW"
  models:
    helium:
      wire_name: "gemini-4-helium"
`),
		},
		"models.yaml": &fstest.MapFile{
			Data: []byte(`
models:
  version: 9
  type: "core"
  name: "Models"
  model_tiers:
    chat: "gemini/drifted_neon"
`),
		},
	}, ".")
	if syncErr == nil || !strings.Contains(syncErr.Error(), "drifted_neon") {
		t.Errorf("expected cross-file provider sync error for 'drifted_neon', got: %v", syncErr)
	}
}

func TestRegistry_ResolveForChat_TwoTierSpaceAndChatOverrides(t *testing.T) {
	base, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	workspaceRoot := t.TempDir()
	spaceID := "space-alpha"
	spaceCfgDir := filepath.Join(workspaceRoot, spaceID, "chats", "configs")
	config.ScaffoldDefaults(nil, spaceCfgDir)

	spaceGolangOverride := `golang:
  version: 3
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Space-level Go rules."
  roles:
    chat:
      intention: "simple_chat"
    manager:
      intention: "architect"
    worker:
      intention: "code_generation"
`
	if err := os.WriteFile(filepath.Join(spaceCfgDir, "golang.yaml"), []byte(spaceGolangOverride), 0644); err != nil {
		t.Fatalf("WriteFile(space golang.yaml) failed: %v", err)
	}

	chatOverrideDir := filepath.Join(workspaceRoot, spaceID, "chats", "chat-special", "configs")
	if err := os.MkdirAll(chatOverrideDir, 0755); err != nil {
		t.Fatalf("MkdirAll(chatOverrideDir) failed: %v", err)
	}
	chatGolangOverride := `golang:
  version: 3
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Chat-specific strict CGO-free Go rules."
  roles:
    chat:
      intention: "simple_chat"
    manager:
      intention: "architect"
      thinking: "max"
    worker:
      intention: "code_generation"
`
	if err := os.WriteFile(filepath.Join(chatOverrideDir, "golang.yaml"), []byte(chatGolangOverride), 0644); err != nil {
		t.Fatalf("WriteFile(chat golang.yaml) failed: %v", err)
	}

	normalReg, err := base.ResolveForChat(workspaceRoot, spaceID, "chat-normal")
	if err != nil {
		t.Fatalf("ResolveForChat(chat-normal) failed: %v", err)
	}
	normalCfg, _ := normalReg.GetConfig("golang")
	normalProv, _ := normalReg.GetProvenance("golang")
	if normalCfg.SystemPrompt != "Space-level Go rules." || normalProv.Scope != config.ConfigScopeSpace {
		t.Errorf("expected space-level golang config for chat-normal, got prompt=%q scope=%q", normalCfg.SystemPrompt, normalProv.Scope)
	}

	specialReg, err := base.ResolveForChat(workspaceRoot, spaceID, "chat-special")
	if err != nil {
		t.Fatalf("ResolveForChat(chat-special) failed: %v", err)
	}
	specialCfg, _ := specialReg.GetConfig("golang")
	specialProv, _ := specialReg.GetProvenance("golang")
	if specialCfg.SystemPrompt != "Chat-specific strict CGO-free Go rules." || specialProv.Scope != config.ConfigScopeChat {
		t.Errorf("expected chat-level golang override for chat-special, got prompt=%q scope=%q", specialCfg.SystemPrompt, specialProv.Scope)
	}

	chatRoleSpec := specialCfg.RoleModelSpec("chat")
	if chatRoleSpec.Name != "gemini-4-neon" || chatRoleSpec.Thinking != "low" {
		t.Errorf("expected inherited models.yaml intention resolution on chat role, got %+v", chatRoleSpec)
	}

	mgrRoleSpec := specialCfg.RoleModelSpec("manager")
	if mgrRoleSpec.Name != "gemini-4-carbon" || mgrRoleSpec.Thinking != "max" {
		t.Errorf("expected chat-level thinking override 'max' on manager role, got %+v", mgrRoleSpec)
	}

	wrkRoleSpec := specialCfg.RoleModelSpec("worker")
	if wrkRoleSpec.Name != "gemini-4-helium" || wrkRoleSpec.Thinking != "medium" {
		t.Errorf("expected inherited models.yaml intention resolution on worker role, got %+v", wrkRoleSpec)
	}

	conceptProv, _ := specialReg.GetProvenance("concept")
	if conceptProv.Scope != config.ConfigScopeSpace {
		t.Errorf("expected non-overridden concept config to retain space scope, got %q", conceptProv.Scope)
	}
}

func TestRegistry_LoadsPluginDriverThinkStateAlongsideLocalGolang(t *testing.T) {
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	err = reg.LoadFS(fstest.MapFS{
		"python.yaml": &fstest.MapFile{
			Data: []byte(`
python:
  version: 1
  type: "thinkstate"
  driver: "plugin"
  runtime: "container"
  name: "python"
  system_prompt: "Python & Jupyter Notebook environment."
  plugin:
    endpoint: "ts-python:50052"
    workbench_endpoint: "ts-workbenchd:50051"
    challenge_file_suffix: "_adversarial_test.py"
  challenge:
    enabled: true
  roles:
    manager:
      intention: "architect"
    worker:
      intention: "code_generation"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS(python.yaml) failed: %v", err)
	}

	goCfg, ok := reg.GetConfig("golang")
	if !ok || goCfg.EffectiveRuntime() != thinkstate.RuntimeLocal {
		t.Fatalf("expected default golang RuntimeLocal, got %+v", goCfg)
	}

	pyTS, ok := reg.GetThinkState("python")
	if !ok || pyTS == nil {
		t.Fatalf("expected 'python' ThinkState to be registered")
	}
	if _, isPlugin := pyTS.(*thinkstate_runtime.Client); !isPlugin {
		t.Errorf("expected 'python' to instantiate *rtthinkstate.Client, got %T", pyTS)
	}
	if pyTS.Config().EffectiveRuntime() != thinkstate.RuntimeContainer {
		t.Errorf("expected python RuntimeContainer, got %q", pyTS.Config().EffectiveRuntime())
	}
	if pyTS.Config().Plugin.Endpoint != "ts-python:50052" {
		t.Errorf("unexpected plugin endpoint: %q", pyTS.Config().Plugin.Endpoint)
	}
	if thinkstate.ResolveChallenger(pyTS) == nil {
		t.Errorf("expected plugin ThinkState with challenge.enabled=true to expose Challenger")
	}
}

func TestRegistry_SlashRegistryForThinkState_CombinesBuiltInsCustomPipelinesAndShortcuts(t *testing.T) {
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	err = reg.LoadFS(fstest.MapFS{
		"custom_pipeline.yaml": &fstest.MapFile{
			Data: []byte(`
audit_race:
  type: "flow"
  driver: "pipeline"
  name: "Adversarial Race Audit"
  description: "Build candidate and run black-box race detector"
  slash_command:
    slash: "/race-audit"
    require_arg: true
  steps:
    - id: "build"
      kind: "workers"
      prompt: "Implement {{ .Prompt }}"
    - id: "challenge"
      kind: "challenge"
`),
		},
	}, ".")
	if err != nil {
		t.Fatalf("LoadFS(custom_pipeline.yaml) failed: %v", err)
	}

	goSlash := reg.SlashRegistryForThinkState("golang")
	goCommands := goSlash.Available(flows.SlashGateContext{
		ThinkState:        "golang",
		HasChatRole:       true,
		SupportsChallenge: true,
		AllowGuidedEpic:   true,
		AllowAgenticEpic:  false,
	})

	var goSlashes []string
	for _, c := range goCommands {
		goSlashes = append(goSlashes, c.Slash)
	}
	for _, want := range []string{"/guided", "/architect", "/chat", "/race-audit", "/review-codebase", "/review-tests", "/guided-refactor"} {
		if !slices.Contains(goSlashes, want) {
			t.Errorf("expected golang slash catalog to contain %q, got %v", want, goSlashes)
		}
	}
	if slices.Contains(goSlashes, "/epic") {
		t.Errorf("expected /epic to be omitted when AllowAgenticEpic=false, got %v", goSlashes)
	}

	conceptSlash := reg.SlashRegistryForThinkState("concept")
	conceptCommands := conceptSlash.Available(flows.SlashGateContext{
		ThinkState:        "concept",
		HasChatRole:       true,
		SupportsChallenge: false,
		AllowGuidedEpic:   true,
	})
	for _, c := range conceptCommands {
		if c.Slash == "/race-audit" {
			t.Errorf("expected challenge pipeline /race-audit to be hidden when SupportsChallenge=false")
		}
	}
}

type customDriverFlow struct {
	label string
}

func (f *customDriverFlow) Name() string  { return f.label }
func (f *customDriverFlow) MaxSteps() int { return 1 }
func (f *customDriverFlow) Next(flows.FlowState) flows.FlowDirective {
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