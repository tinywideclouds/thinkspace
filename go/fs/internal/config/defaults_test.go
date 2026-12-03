package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestDefaultYAMLs_LoadAndValidate(t *testing.T) {
	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed to load and validate embedded YAML configs: %v", err)
	}

	fanoutCfg, err := registry.GetFanOutConfig()
	if err != nil {
		t.Fatalf("default fanout.yaml failed validation: %v", err)
	}
	if fanoutCfg.Version < 3 {
		t.Errorf("expected default fanout.yaml version >= 3, got %d", fanoutCfg.Version)
	}

	epicFlow, err := registry.ResolveFlow("epic")
	if err != nil || epicFlow == nil || epicFlow.Name() != "EpicFlow" {
		t.Fatalf("expected default epic.yaml to resolve to EpicFlow, got %v (err=%v)", epicFlow, err)
	}

	guidedEpicFlow, err := registry.ResolveFlow("guided_epic")
	if err != nil || guidedEpicFlow == nil || guidedEpicFlow.Name() != "GuidedEpicFlow" {
		t.Fatalf("expected default guided_epic.yaml to resolve to GuidedEpicFlow, got %v (err=%v)", guidedEpicFlow, err)
	}

	var geminiProv struct {
		Name           string            `yaml:"name"`
		ThinkingLevels map[string]string `yaml:"thinking_levels"`
	}
	if err := registry.DecodeProviderConfig("gemini", &geminiProv); err != nil {
		t.Fatalf("expected default gemini.yaml provider config to decode cleanly: %v", err)
	}
	if geminiProv.ThinkingLevels["low"] != "LOW" || geminiProv.ThinkingLevels["high"] != "HIGH" || geminiProv.ThinkingLevels["max"] != "XHIGH" {
		t.Errorf("unexpected gemini.yaml thinking_levels: %+v", geminiProv.ThinkingLevels)
	}

	for _, requiredState := range []string{"intake", "golang", "concept"} {
		ts, ok := registry.GetThinkState(requiredState)
		if !ok || ts == nil {
			t.Errorf("expected default ThinkState %q to be loaded from defaults/", requiredState)
			continue
		}
		cfg, cfgOk := registry.GetConfig(requiredState)
		if !cfgOk {
			t.Errorf("expected config for default ThinkState %q", requiredState)
			continue
		}
		if strings.TrimSpace(cfg.Name) == "" {
			t.Errorf("default ThinkState %q is missing 'name'", requiredState)
		}
		if strings.TrimSpace(cfg.SystemPrompt) == "" {
			t.Errorf("default ThinkState %q is missing 'system_prompt'", requiredState)
		}

		prov, hasProv := registry.GetProvenance(requiredState)
		if !hasProv || prov.Scope != config.ConfigScopeEmbedded || prov.RawYAML == "" {
			t.Errorf("expected embedded provenance with non-empty RawYAML for %q, got %+v", requiredState, prov)
		}
	}

	intakeCfg, _ := registry.GetConfig("intake")
	if !intakeCfg.HasChatRole() {
		t.Errorf("expected intake to define a dedicated chat role")
	}
	intakeChat := intakeCfg.RoleModelSpec("chat")
	if intakeChat.Name != "gemini-4-neon" || intakeChat.Thinking != "low" {
		t.Errorf("expected intake chat intention 'simple_chat' to resolve to gemini-4-neon (low), got %+v", intakeChat)
	}
	intakeMgr := intakeCfg.RoleModelSpec("manager")
	if intakeMgr.Name != "gemini-4-carbon" || intakeMgr.Thinking != "high" {
		t.Errorf("expected intake manager intention 'architect' to resolve to gemini-4-carbon (high), got %+v", intakeMgr)
	}

	for _, splitState := range []string{"golang", "concept"} {
		cfg, _ := registry.GetConfig(splitState)
		if !cfg.HasChatRole() {
			t.Errorf("expected %q to configure a dedicated chat role", splitState)
		}

		chatSpec := cfg.RoleModelSpec("chat")
		if chatSpec.Family != "gemini" || chatSpec.Name != "gemini-4-neon" || chatSpec.Thinking != "low" {
			t.Errorf("expected %q chat role intention 'simple_chat' to resolve to gemini-4-neon (low), got %+v", splitState, chatSpec)
		}

		mgrSpec := cfg.RoleModelSpec("manager")
		if mgrSpec.Family != "gemini" || mgrSpec.Name != "gemini-4-carbon" || mgrSpec.Thinking != "high" {
			t.Errorf("expected %q manager role intention 'architect' to resolve to gemini-4-carbon (high), got %+v", splitState, mgrSpec)
		}

		plannerSpec := cfg.RoleModelSpec("planner")
		if plannerSpec.Name != "gemini-4-carbon" || plannerSpec.Thinking != "high" {
			t.Errorf("expected %q planner role intention 'code_planning' to resolve to gemini-4-carbon (high), got %+v", splitState, plannerSpec)
		}

		waveSpec := cfg.RoleModelSpec("wave_reviewer")
		if waveSpec.Name != "gemini-4-carbon" || waveSpec.Thinking != "high" {
			t.Errorf("expected %q wave_reviewer role intention 'wave_review' to resolve to gemini-4-carbon (high), got %+v", splitState, waveSpec)
		}

		synthSpec := cfg.RoleModelSpec("synthesis")
		if synthSpec.Name != "gemini-4-hydrogen" || synthSpec.Thinking != "high" {
			t.Errorf("expected %q synthesis role intention 'synthesis' to resolve to gemini-4-hydrogen (high), got %+v", splitState, synthSpec)
		}

		distillSpec := cfg.RoleModelSpec("memory_distiller")
		if distillSpec.Name != "gemini-4-neon" || distillSpec.Thinking != "low" {
			t.Errorf("expected %q memory_distiller role intention 'memory_distillation' to resolve to gemini-4-neon (low), got %+v", splitState, distillSpec)
		}

		if len(cfg.Shortcuts) == 0 {
			t.Errorf("expected %q to define default UI shortcuts", splitState)
		}
	}

	goCfg, _ := registry.GetConfig("golang")
	wrkSpec := goCfg.RoleModelSpec("worker")
	if wrkSpec.Name != "gemini-4-hydrogen" || wrkSpec.Thinking != "medium" {
		t.Errorf("expected golang worker intention 'code_generation' to resolve to gemini-4-hydrogen (medium), got %+v", wrkSpec)
	}
	challengerSpec := goCfg.RoleModelSpec("challenger")
	if challengerSpec.Name != "gemini-4-hydrogen" || challengerSpec.Thinking != "high" {
		t.Errorf("expected golang challenger intention 'adversarial_test' to resolve to gemini-4-hydrogen (high), got %+v", challengerSpec)
	}
	goTS, _ := registry.GetThinkState("golang")
	if thinkstate.ResolveChallenger(goTS) == nil {
		t.Errorf("expected default golang ThinkState to expose a non-nil Challenger")
	}
	conceptTS, _ := registry.GetThinkState("concept")
	if thinkstate.ResolveChallenger(conceptTS) != nil {
		t.Errorf("expected default concept ThinkState to return nil Challenger")
	}

	var digestCfg struct {
		Name string `yaml:"name"`
	}
	if err := registry.DecodeCoreConfig("digest", &digestCfg); err != nil {
		t.Errorf("expected default digest core config to decode cleanly: %v", err)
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
	if wrkRoleSpec.Name != "gemini-4-hydrogen" || wrkRoleSpec.Thinking != "medium" {
		t.Errorf("expected inherited models.yaml intention resolution on worker role, got %+v", wrkRoleSpec)
	}

	conceptProv, _ := specialReg.GetProvenance("concept")
	if conceptProv.Scope != config.ConfigScopeSpace {
		t.Errorf("expected non-overridden concept config to retain space scope, got %q", conceptProv.Scope)
	}
}
