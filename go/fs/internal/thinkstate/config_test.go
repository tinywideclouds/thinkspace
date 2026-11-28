package thinkstate_test

import (
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"gopkg.in/yaml.v3"
)

func TestThinkSpaceConfig_ApplyDefaults(t *testing.T) {
	configuration := thinkstate.Config{}
	configuration.ApplyDefaults()

	if configuration.Timeouts.TurnSeconds != 300 {
		t.Errorf("Expected TurnTimeoutSeconds default to be 300, got %d", configuration.Timeouts.TurnSeconds)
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
		Timeouts: thinkstate.TimeoutsConfig{
			TurnSeconds:   500,
			AgentSeconds:  120,
			VerifySeconds: 45,
		},
	}

	configuration.ApplyDefaults()

	if configuration.Timeouts.TurnSeconds != 500 {
		t.Errorf("Expected TurnTimeoutSeconds to remain 500, got %d", configuration.Timeouts.TurnSeconds)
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
    model: "gemini-4-hydrogen"
    thinking: "medium"
    system_prompt: "You are the worker."
  synthesis:
    family: "gemini"
    model: "gemini-4-hydrogen"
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
	if synthSpec.Name != "gemini-4-hydrogen" || synthSpec.Thinking != "high" {
		t.Errorf("unexpected synthesis ModelSpec: %+v", synthSpec)
	}
	// Synthesis without its own system_prompt inherits WorkerSystemPrompt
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
			AgentSeconds:  20,
			VerifySeconds: 30,
		},
	}

	if configuration.TurnTimeout() != 10*time.Second {
		t.Errorf("Expected 10s TurnTimeout, got %v", configuration.TurnTimeout())
	}
	if configuration.AgentTimeout() != 20*time.Second {
		t.Errorf("Expected 20s AgentTimeout, got %v", configuration.AgentTimeout())
	}
	if configuration.VerifyTimeout() != 30*time.Second {
		t.Errorf("Expected 30s VerifyTimeout, got %v", configuration.VerifyTimeout())
	}
}

func TestThinkSpaceConfig_DomainAgnosticOptionsAndToolDescriptions(t *testing.T) {
	rawYAML := `
name: literary-critique
options:
  citation_style: chicago
  strict_meter_check: true
roles:
  manager:
    tools:
      propose_change:
        description: "Delegate prose drafting"
        intention_description: "Explain why drafting agents are being spawned"
      propose_guided_epic:
        description: "Launch a guided multi-document milestone plan"
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("failed to unmarshal ThinkStateConfig: %v", err)
	}

	if cfg.Options["citation_style"] != "chicago" {
		t.Errorf("expected citation_style 'chicago', got %v", cfg.Options["citation_style"])
	}
	if cfg.Options["strict_meter_check"] != true {
		t.Errorf("expected strict_meter_check true, got %v", cfg.Options["strict_meter_check"])
	}
	if cfg.Roles.Manager.Tools.ProposeChange.IntentionDescription != "Explain why drafting agents are being spawned" {
		t.Errorf("unexpected IntentionDescription: %q", cfg.Roles.Manager.Tools.ProposeChange.IntentionDescription)
	}
	if cfg.Roles.Manager.Tools.ProposeGuidedEpic.Description != "Launch a guided multi-document milestone plan" {
		t.Errorf("unexpected ProposeGuidedEpic.Description: %q", cfg.Roles.Manager.Tools.ProposeGuidedEpic.Description)
	}
}
