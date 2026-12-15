package config_test

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestDefaultRegistry_LoadsTypeScriptContainerPluginConfig(t *testing.T) {
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	cfg, ok := reg.GetConfig("typescript")
	if !ok {
		t.Fatalf("expected embedded 'typescript' ThinkState config in default registry")
	}

	if cfg.Driver != "plugin" {
		t.Errorf("expected driver 'plugin', got %q", cfg.Driver)
	}
	if cfg.EffectiveRuntime() != thinkstate.RuntimeContainer {
		t.Errorf("expected EffectiveRuntime() == RuntimeContainer, got %q", cfg.EffectiveRuntime())
	}
	if cfg.Plugin.Image != "thinkspace/typescript-plugin:latest" {
		t.Errorf("expected image 'thinkspace/typescript-plugin:latest', got %q", cfg.Plugin.Image)
	}
	if cfg.Plugin.ChallengeFileSuffix != ".adversarial.spec.ts" {
		t.Errorf("expected ChallengeFileSuffix '.adversarial.spec.ts', got %q", cfg.Plugin.ChallengeFileSuffix)
	}
	if !cfg.Challenge.Enabled {
		t.Errorf("expected Challenge.Enabled == true on typescript ThinkState")
	}
	if cfg.Roles.Worker.PatchFormat != "ts_ast_json" {
		t.Errorf("expected worker patch_format 'ts_ast_json', got %q", cfg.Roles.Worker.PatchFormat)
	}
	if !strings.Contains(cfg.SystemPrompt, "Frozen Dependencies Policy") {
		t.Errorf("expected SystemPrompt to document Frozen Dependencies Policy")
	}

	// Verify model intentions resolved cleanly against models.yaml
	for _, role := range []string{"chat", "manager", "planner", "wave_reviewer", "worker", "challenger", "synthesis", "scout"} {
		spec := cfg.RoleModelSpec(role)
		if spec.Name == "" || strings.HasPrefix(spec.Name, "default-") {
			t.Errorf("expected role %q intention to resolve concrete model from models.yaml, got %+v", role, spec)
		}
	}
}
