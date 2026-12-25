package thinkstate_test

import (
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"gopkg.in/yaml.v3"
)

func TestThinkSpaceConfig_ApplyDefaultsAndZeroStructTimeoutSafety(t *testing.T) {
	var zeroCfg thinkstate.Config
	if zeroCfg.TurnTimeout() != 900*time.Second ||
		zeroCfg.IdleTimeout() != 180*time.Second ||
		zeroCfg.AgentTimeout() != 60*time.Second ||
		zeroCfg.VerifyTimeout() != 15*time.Second {
		t.Fatalf("expected non-zero safe timeout defaults on uninitialized Config, got turn=%v idle=%v agent=%v verify=%v",
			zeroCfg.TurnTimeout(), zeroCfg.IdleTimeout(), zeroCfg.AgentTimeout(), zeroCfg.VerifyTimeout())
	}

	selfFB := thinkstate.ModelSpec{Name: "gemini-4-carbon", FallbackName: "gemini-4-carbon"}
	if _, ok := selfFB.FallbackSpec(); ok {
		t.Errorf("expected FallbackSpec() to return false when FallbackName == Name")
	}

	configuration := thinkstate.Config{}
	configuration.ApplyDefaults()

	if configuration.Runtime != thinkstate.RuntimeLocal {
		t.Errorf("Expected default Runtime to be %q, got %q", thinkstate.RuntimeLocal, configuration.Runtime)
	}
	if configuration.Timeouts.TurnSeconds != 900 {
		t.Errorf("Expected TurnTimeoutSeconds default to be 900, got %d", configuration.Timeouts.TurnSeconds)
	}
	if configuration.Timeouts.IdleSeconds != 180 {
		t.Errorf("Expected IdleSeconds default to be 180, got %d", configuration.Timeouts.IdleSeconds)
	}
	if configuration.Timeouts.AgentSeconds != 60 {
		t.Errorf("Expected AgentTimeoutSeconds default to be 60, got %d", configuration.Timeouts.AgentSeconds)
	}
	if configuration.Timeouts.VerifySeconds != 15 {
		t.Errorf("Expected VerifyTimeoutSeconds default to be 15, got %d", configuration.Timeouts.VerifySeconds)
	}
	if configuration.HasChatRole() {
		t.Errorf("Expected empty Config.HasChatRole() to remain false after ApplyDefaults()")
	}
}

func TestThinkSpaceConfig_DoNotOverrideExplicitValues(t *testing.T) {
	configuration := thinkstate.Config{
		Runtime: thinkstate.RuntimeContainer,
		Timeouts: thinkstate.TimeoutsConfig{
			TurnSeconds:   500,
			IdleSeconds:   90,
			AgentSeconds:  120,
			VerifySeconds: 45,
		},
	}

	configuration.ApplyDefaults()

	if configuration.Runtime != thinkstate.RuntimeContainer {
		t.Errorf("Expected Runtime to remain %q, got %q", thinkstate.RuntimeContainer, configuration.Runtime)
	}
	if configuration.Timeouts.TurnSeconds != 500 {
		t.Errorf("Expected TurnTimeoutSeconds to remain 500, got %d", configuration.Timeouts.TurnSeconds)
	}
	if configuration.Timeouts.IdleSeconds != 90 {
		t.Errorf("Expected IdleSeconds to remain 90, got %d", configuration.Timeouts.IdleSeconds)
	}
	if configuration.Timeouts.AgentSeconds != 120 {
		t.Errorf("Expected AgentTimeoutSeconds to remain 120, got %d", configuration.Timeouts.AgentSeconds)
	}
	if configuration.Timeouts.VerifySeconds != 45 {
		t.Errorf("Expected VerifyTimeoutSeconds to remain 45, got %d", configuration.Timeouts.VerifySeconds)
	}
}

func TestThinkSpaceConfig_ExplicitCoreRolesAndModelSpecs(t *testing.T) {
	rawYAML := `
name: golang
system_prompt: "Base rules."
shortcuts:
  - id: "audit_tests"
    label: "Review Tests"
    role: "manager"
    flow: "guided_epic"
    prompt: "Audit and improve test coverage across packages."
roles:
  chat:
    family: "gemini"
    model: "gemini-4-neon"
    thinking: "low"
    system_prompt: "You are the fast thinking partner."
    tools:
      escalate_to_architect:
        description: "Escalate when ready to plan."
  manager:
    family: "gemini"
    model: "gemini-4-carbon"
    thinking: "high"
    system_prompt: "You are the manager."
    tools:
      query_lens:
        description: "Shared lens query"
  planner:
    family: "gemini"
    model: "gemini-4-carbon"
    thinking: "high"
    system_prompt: "You decompose epics into dependency waves."
  wave_reviewer:
    family: "gemini"
    model: "gemini-4-carbon"
    thinking: "high"
    system_prompt: "You review merged waves for architectural faults."
  worker:
    family: "gemini"
    model: "gemini-4-helium"
    thinking: "medium"
    system_prompt: "You are the worker."
  synthesis:
    family: "gemini"
    model: "gemini-4-helium"
    thinking: "high"
  memory_distiller:
    family: "gemini"
    model: "gemini-4-neon"
    thinking: "low"
  critic:
    system_prompt: "You audit cross-wave interfaces."
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("failed to unmarshal ThinkStateConfig: %v", err)
	}
	cfg.ApplyDefaults()

	if !cfg.HasChatRole() {
		t.Fatalf("expected HasChatRole() to be true")
	}

	chatSpec := cfg.RoleModelSpec("chat")
	if chatSpec.Name != "gemini-4-neon" || chatSpec.Thinking != "low" || chatSpec.Family != "gemini" {
		t.Errorf("unexpected chat ModelSpec: %+v", chatSpec)
	}
	if got := cfg.RoleSystemPrompt("chat"); got != "Base rules.\n\nYou are the fast thinking partner." {
		t.Errorf("unexpected chat prompt: %q", got)
	}
	if got := cfg.EffectiveQueryLensTools("chat").Description; got != "Shared lens query" {
		t.Errorf("expected chat role to inherit manager query_lens description when omitted, got %q", got)
	}

	waveSpec := cfg.RoleModelSpec("wave_reviewer")
	if waveSpec.Name != "gemini-4-carbon" || waveSpec.Thinking != "high" {
		t.Errorf("unexpected wave_reviewer ModelSpec: %+v", waveSpec)
	}
	if got := cfg.RoleSystemPrompt("wave_reviewer"); got != "Base rules.\n\nYou review merged waves for architectural faults." {
		t.Errorf("unexpected wave_reviewer prompt: %q", got)
	}

	synthSpec := cfg.RoleModelSpec("synthesis")
	if synthSpec.Name != "gemini-4-helium" || synthSpec.Thinking != "high" {
		t.Errorf("unexpected synthesis ModelSpec: %+v", synthSpec)
	}
	if got := cfg.RoleSystemPrompt("synthesis"); got != "Base rules.\n\nYou are the worker." {
		t.Errorf("expected synthesis to inherit worker system prompt when omitted, got %q", got)
	}

	distillerSpec := cfg.RoleModelSpec("memory_distiller")
	if distillerSpec.Name != "gemini-4-neon" || distillerSpec.Thinking != "low" {
		t.Errorf("unexpected memory_distiller ModelSpec: %+v", distillerSpec)
	}

	criticSpec := cfg.RoleModelSpec("critic")
	if criticSpec.Name != "gemini-4-carbon" || criticSpec.Thinking != "high" {
		t.Errorf("expected custom extra role critic to inherit manager ModelSpec, got %+v", criticSpec)
	}
}

func TestThinkSpaceConfig_Timeouts(t *testing.T) {
	configuration := thinkstate.Config{
		Timeouts: thinkstate.TimeoutsConfig{
			TurnSeconds:   10,
			IdleSeconds:   25,
			AgentSeconds:  20,
			VerifySeconds: 30,
		},
	}

	if configuration.TurnTimeout() != 10*time.Second {
		t.Errorf("Expected 10s TurnTimeout, got %v", configuration.TurnTimeout())
	}
	// IdleTimeout clamps to TurnTimeout when IdleSeconds > TurnSeconds
	if configuration.IdleTimeout() != 10*time.Second {
		t.Errorf("Expected IdleTimeout clamped to 10s TurnTimeout, got %v", configuration.IdleTimeout())
	}
	if configuration.AgentTimeout() != 20*time.Second {
		t.Errorf("Expected 20s AgentTimeout, got %v", configuration.AgentTimeout())
	}
	if configuration.VerifyTimeout() != 30*time.Second {
		t.Errorf("Expected 30s VerifyTimeout, got %v", configuration.VerifyTimeout())
	}
}

func TestThinkSpaceConfig_RuntimeAndPluginTypedConfig(t *testing.T) {
	rawYAML := `
name: typescript
driver: plugin
runtime: " CONTAINER "
plugin:
  endpoint: "  ts-typescript:50052  "
  workbench_endpoint: " ts-workbenchd:50051 "
  challenge_file_suffix: " .adversarial.spec.ts "
options:
  strict_templates: true
  framework: angular
roles:
  manager:
    tools:
      propose_change:
        description: "Delegate TypeScript changes"
        intention_description: "Explain why workers are being spawned"
      propose_guided_epic:
        description: "Launch a guided multi-package milestone plan"
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("failed to unmarshal ThinkStateConfig: %v", err)
	}
	cfg.ApplyDefaults()

	if cfg.Driver != "plugin" {
		t.Errorf("expected driver 'plugin', got %q", cfg.Driver)
	}
	if cfg.Runtime != thinkstate.RuntimeContainer || cfg.EffectiveRuntime() != thinkstate.RuntimeContainer {
		t.Errorf("expected typed RuntimeContainer, got %q", cfg.Runtime)
	}
	if cfg.Plugin.Endpoint != "ts-typescript:50052" {
		t.Errorf("expected trimmed Plugin.Endpoint 'ts-typescript:50052', got %q", cfg.Plugin.Endpoint)
	}
	if cfg.Plugin.WorkbenchEndpoint != "ts-workbenchd:50051" {
		t.Errorf("expected trimmed Plugin.WorkbenchEndpoint 'ts-workbenchd:50051', got %q", cfg.Plugin.WorkbenchEndpoint)
	}
	if cfg.Plugin.ChallengeFileSuffix != ".adversarial.spec.ts" {
		t.Errorf("expected trimmed ChallengeFileSuffix '.adversarial.spec.ts', got %q", cfg.Plugin.ChallengeFileSuffix)
	}
	if cfg.Options["framework"] != "angular" || cfg.Options["strict_templates"] != true {
		t.Errorf("unexpected options: %+v", cfg.Options)
	}
}

func TestThinkSpaceConfig_RoleBundleStrategyAndCustomSpecOverrides(t *testing.T) {
	rawYAML := `
name: golang
bundle_strategies:
  medium:
    mapbook: "compact"
    max_working_turns: 5
    max_recalled_digests: 2
roles:
  chat:
    model: "gemini-4-neon"
    thinking: "low"
    bundle_strategy: "medium"
  manager:
    model: "gemini-4-carbon"
    thinking: "high"
    bundle_strategy: "long"
  worker:
    model: "gemini-4-helium"
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	cfg.ApplyDefaults()

	chatSpec := cfg.ResolveBundleStrategySpec("chat", false, "")
	if chatSpec.Strategy != thinkstate.BundleStrategyMedium ||
		chatSpec.MaxWorkingTurns != 5 ||
		chatSpec.MaxRecalledDigests != 2 ||
		chatSpec.Mapbook != thinkstate.MapbookTierCompact {
		t.Errorf("unexpected resolved chat BundleStrategySpec: %+v", chatSpec)
	}

	asideSpec := cfg.ResolveBundleStrategySpec("chat", true, "")
	// Explicit role bundle_strategy ("medium") can still be overridden per-turn or forced to "short" when unconfigured;
	// verify explicit turn override "short" wins cleanly:
	shortOverride := cfg.ResolveBundleStrategySpec("manager", false, thinkstate.BundleStrategyShort)
	if shortOverride.Strategy != thinkstate.BundleStrategyShort || shortOverride.Mapbook != thinkstate.MapbookTierNone {
		t.Errorf("expected turn override 'short' to produce short spec, got %+v (aside=%+v)", shortOverride, asideSpec)
	}
}