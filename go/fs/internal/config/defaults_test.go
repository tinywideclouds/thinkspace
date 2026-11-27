package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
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
	if intakeCfg.HasChatRole() {
		t.Errorf("expected intake not to define a separate chat role")
	}
	if intakeCfg.Roles.Manager.Model != "gemini-3.8-flash" {
		t.Errorf("expected intake manager intention 'simple_chat' to resolve to 'gemini-3.8-flash', got %q", intakeCfg.Roles.Manager.Model)
	}

	for _, splitState := range []string{"golang", "concept"} {
		cfg, _ := registry.GetConfig(splitState)
		if !cfg.HasChatRole() {
			t.Errorf("expected %q to configure a dedicated chat role", splitState)
		}
		if cfg.RoleModel("chat") != "gemini-3.8-flash" {
			t.Errorf("expected %q chat role intention 'simple_chat' to resolve to 'gemini-3.8-flash', got %q", splitState, cfg.RoleModel("chat"))
		}
		if cfg.RoleModel("manager") != "gemini-4-hydrogen" {
			t.Errorf("expected %q manager role intention 'architect' to resolve to 'gemini-4-hydrogen', got %q", splitState, cfg.RoleModel("manager"))
		}
		if len(cfg.Shortcuts) == 0 {
			t.Errorf("expected %q to define default UI shortcuts", splitState)
		}
	}

	goCfg, _ := registry.GetConfig("golang")
	if goCfg.Roles.Worker.Model != "gemini-4-hydrogen" {
		t.Errorf("expected golang worker intention 'code_generation' to resolve to 'gemini-4-hydrogen', got %q", goCfg.Roles.Worker.Model)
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
  version: 2
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Space-level Go rules."
  roles:
    chat:
      model: "simple_chat"
    manager:
      model: "architect"
    worker:
      model: "code_generation"
`
	if err := os.WriteFile(filepath.Join(spaceCfgDir, "golang.yaml"), []byte(spaceGolangOverride), 0644); err != nil {
		t.Fatalf("WriteFile(space golang.yaml) failed: %v", err)
	}

	chatOverrideDir := filepath.Join(workspaceRoot, spaceID, "chats", "chat-special", "configs")
	if err := os.MkdirAll(chatOverrideDir, 0755); err != nil {
		t.Fatalf("MkdirAll(chatOverrideDir) failed: %v", err)
	}
	chatGolangOverride := `golang:
  version: 2
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Chat-specific strict CGO-free Go rules."
  roles:
    chat:
      model: "simple_chat"
    manager:
      model: "architect"
    worker:
      model: "code_generation"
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
	if specialCfg.Roles.Chat.Model != "gemini-3.8-flash" {
		t.Errorf("expected inherited models.yaml intention resolution on chat role, got %q", specialCfg.Roles.Chat.Model)
	}
	if specialCfg.Roles.Manager.Model != "gemini-4-hydrogen" {
		t.Errorf("expected inherited models.yaml intention resolution on manager role, got %q", specialCfg.Roles.Manager.Model)
	}
	if specialCfg.Roles.Worker.Model != "gemini-4-hydrogen" {
		t.Errorf("expected inherited models.yaml intention resolution on chat override, got %q", specialCfg.Roles.Worker.Model)
	}
	conceptProv, _ := specialReg.GetProvenance("concept")
	if conceptProv.Scope != config.ConfigScopeSpace {
		t.Errorf("expected non-overridden concept config to retain space scope, got %q", conceptProv.Scope)
	}
}
