package config_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
)

func TestDefaultRegistry_IntakeGeneralChatAndDigestsAsTOC(t *testing.T) {
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	cfg, ok := reg.GetConfig("intake")
	if !ok {
		t.Fatalf("expected 'intake' config in default registry")
	}

	if !cfg.HasChatRole() {
		t.Errorf("expected intake to define a dedicated chat role")
	}
	if cfg.Roles.Chat.Tools.EscalateToArchitect.Description == "" {
		t.Errorf("expected intake chat role to configure escalate_to_architect")
	}
	if cfg.EffectiveQueryLensTools("chat").Description == "" {
		t.Errorf("expected intake chat role to inherit query_lens for Digests-as-TOC")
	}
	if cfg.EffectiveInspectWorkspaceTools("chat").Description == "" {
		t.Errorf("expected intake chat role to inherit inspect_workspace")
	}
	if cfg.EffectiveCreateDigestTools("chat").Description == "" {
		t.Errorf("expected intake chat role to inherit create_digest")
	}
	if cfg.Roles.Manager.Tools.ProposeChange.Description == "" {
		t.Errorf("expected intake manager role to configure propose_change for action-routed docs")
	}
	if cfg.Roles.Manager.Tools.ProposeChange.MaxAgents != 4 {
		t.Errorf("expected intake manager propose_change max_agents == 4 for collaborative multi-file writes, got %d", cfg.Roles.Manager.Tools.ProposeChange.MaxAgents)
	}
	if cfg.Roles.Manager.Tools.ProposeGuidedEpic.Description == "" {
		t.Errorf("expected intake manager role to configure propose_guided_epic")
	}
	if cfg.RoleModelSpec("scout").Name == "" {
		t.Errorf("expected intake scout role to resolve a concrete model from models.yaml")
	}
}
