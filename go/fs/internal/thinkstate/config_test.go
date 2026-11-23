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

func TestThinkSpaceConfig_SystemPromptsAndNamedRoles(t *testing.T) {
	rawYAML := `
name: golang
system_prompt: "Base rules."
roles:
  manager:
    model: "gemini-3.8-flash"
    system_prompt: "You are the manager."
  worker:
    model: "gemini-4-hydrogen"
    system_prompt: "You are the worker."
  planner:
    model: "gemini-4-hydrogen"
    system_prompt: "You decompose epics into dependency waves."
  critic:
    system_prompt: "You audit cross-wave interfaces."
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("failed to unmarshal ThinkStateConfig: %v", err)
	}
	cfg.ApplyDefaults()

	if got := cfg.RoleSystemPrompt("manager"); got != "Base rules.\n\nYou are the manager." {
		t.Errorf("unexpected manager prompt: %q", got)
	}
	if got := cfg.RoleSystemPrompt("worker"); got != "Base rules.\n\nYou are the worker." {
		t.Errorf("unexpected worker prompt: %q", got)
	}
	if got := cfg.RoleSystemPrompt("planner"); got != "Base rules.\n\nYou decompose epics into dependency waves." {
		t.Errorf("unexpected planner prompt: %q", got)
	}
	if got := cfg.RoleModel("planner"); got != "gemini-4-hydrogen" {
		t.Errorf("expected planner model 'gemini-4-hydrogen', got %q", got)
	}
	// critic omitted explicit model so ApplyDefaults inherits Roles.Manager.Model
	if got := cfg.RoleModel("critic"); got != "gemini-3.8-flash" {
		t.Errorf("expected critic to inherit manager model 'gemini-3.8-flash', got %q", got)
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
}
