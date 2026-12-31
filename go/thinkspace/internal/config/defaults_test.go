package config_test

import (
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

	t.Run("IntakeGeneralChatAndDigestsAsTOC", func(t *testing.T) {
		intakeCfg, ok := registry.GetConfig("intake")
		if !ok {
			t.Fatalf("expected 'intake' config in default registry")
		}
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
		if intakeCfg.Roles.Chat.Tools.EscalateToArchitect.Description == "" {
			t.Errorf("expected intake chat role to configure escalate_to_architect")
		}
		if intakeCfg.EffectiveQueryLensTools("chat").Description == "" {
			t.Errorf("expected intake chat role to inherit query_lens for Digests-as-TOC")
		}
		if intakeCfg.EffectiveInspectWorkspaceTools("chat").Description == "" {
			t.Errorf("expected intake chat role to inherit inspect_workspace")
		}
		if intakeCfg.EffectiveCreateDigestTools("chat").Description == "" {
			t.Errorf("expected intake chat role to inherit create_digest")
		}
		if intakeCfg.Roles.Manager.Tools.ProposeChange.Description == "" {
			t.Errorf("expected intake manager role to configure propose_change for action-routed docs")
		}
		if intakeCfg.Roles.Manager.Tools.ProposeChange.MaxAgents != 4 {
			t.Errorf("expected intake manager propose_change max_agents == 4 for collaborative multi-file writes, got %d", intakeCfg.Roles.Manager.Tools.ProposeChange.MaxAgents)
		}
		if intakeCfg.Roles.Manager.Tools.ProposeGuidedEpic.Description == "" {
			t.Errorf("expected intake manager role to configure propose_guided_epic")
		}
		if intakeCfg.RoleModelSpec("scout").Name == "" {
			t.Errorf("expected intake scout role to resolve a concrete model from models.yaml")
		}
	})

	t.Run("GolangAndConceptRoleSplitAndChallenger", func(t *testing.T) {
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
			if synthSpec.Name != "gemini-4-helium" || synthSpec.Thinking != "high" {
				t.Errorf("expected %q synthesis role intention 'synthesis' to resolve to gemini-4-helium (high), got %+v", splitState, synthSpec)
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
		if wrkSpec.Name != "gemini-4-helium" || wrkSpec.Thinking != "medium" {
			t.Errorf("expected golang worker intention 'code_generation' to resolve to gemini-4-helium (medium), got %+v", wrkSpec)
		}
		challengerSpec := goCfg.RoleModelSpec("challenger")
		if challengerSpec.Name != "gemini-4-helium" || challengerSpec.Thinking != "high" {
			t.Errorf("expected golang challenger intention 'adversarial_test' to resolve to gemini-4-helium (high), got %+v", challengerSpec)
		}
		goTS, _ := registry.GetThinkState("golang")
		if thinkstate.ResolveChallenger(goTS) == nil {
			t.Errorf("expected default golang ThinkState to expose a non-nil Challenger")
		}
		conceptTS, _ := registry.GetThinkState("concept")
		if thinkstate.ResolveChallenger(conceptTS) != nil {
			t.Errorf("expected default concept ThinkState to return nil Challenger")
		}
	})

	graphRules, hasGraph, graphErr := registry.GraphRules()
	if graphErr != nil || !hasGraph || graphRules.Name == "" {
		t.Fatalf("expected default graph.yaml core config to load cleanly: has=%v err=%v", hasGraph, graphErr)
	}

	tsRules, hasTSRules, tsRulesErr := registry.ThinkStatesRules()
	if tsRulesErr != nil || !hasTSRules {
		t.Fatalf("expected default thinkstates.yaml core config to load cleanly: has=%v err=%v", hasTSRules, tsRulesErr)
	}
	footer, renderErr := tsRules.RenderFooter(config.ThinkStatesPersonaData{
		ActiveThinkState: "intake",
		SourceRoot:       "main",
	})
	if renderErr != nil ||
		!strings.Contains(footer, "[GLOBAL SYSTEM RULE]: Active think state is 'intake'") ||
		!strings.Contains(footer, "[WORKBENCH ROOT]: Active workbench root is 'main'") ||
		!strings.Contains(footer, "[TAXONOMY RULE]:") {
		t.Errorf("unexpected rendered thinkstates.yaml footer:\n%s (err=%v)", footer, renderErr)
	}
}

func TestDefaultYAMLs_BundleStrategiesAndAvailableModelsPropagate(t *testing.T) {
	registry, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	avail := registry.AvailableModels()
	if len(avail) != 3 || avail[0].ID != "chat" || avail[1].ID != "deep" || avail[2].ID != "fast" {
		t.Fatalf("expected 3 sorted default available_models [chat, deep, fast], got %+v", avail)
	}
	if avail[0].Name != "gemini-4-neon" || avail[1].Name != "gemini-4-carbon" || avail[2].Name != "gemini-4-helium" {
		t.Errorf("expected model_tiers to resolve wire_names from gemini.yaml, got %+v", avail)
	}
	if registry.DefaultRouterMode() != "off" {
		t.Errorf("expected default models.yaml default_router == 'off', got %q", registry.DefaultRouterMode())
	}

	quickSpec := registry.ResolveModelSpec("quick_exchange", "", "", "")
	if quickSpec.Name != "gemini-4-neon" ||
		quickSpec.Thinking != "low" ||
		quickSpec.BundleStrategy != thinkstate.BundleStrategyShort ||
		quickSpec.FallbackName != "gemini-4-helium" {
		t.Errorf("expected quick_exchange intention to resolve to gemini-4-neon (low, short, fallback helium), got %+v", quickSpec)
	}

	for _, stateName := range []string{"intake", "golang", "concept"} {
		cfg, ok := registry.GetConfig(stateName)
		if !ok {
			t.Fatalf("missing config for %q", stateName)
		}

		chatBundle := cfg.ResolveBundleStrategySpec("chat", false, "")
		if chatBundle.Strategy != thinkstate.BundleStrategyMedium ||
			chatBundle.Mapbook != thinkstate.MapbookTierCompact ||
			chatBundle.MaxWorkingTurns != 4 {
			t.Errorf("%s chat role expected 'medium' strategy (compact mapbook, 4 turns), got %+v", stateName, chatBundle)
		}

		asideBundle := cfg.ResolveBundleStrategySpec("chat", true, "")
		if asideBundle.Strategy != thinkstate.BundleStrategyShort ||
			asideBundle.Mapbook != thinkstate.MapbookTierNone ||
			asideBundle.MaxWorkingTurns != 2 ||
			asideBundle.Preamble == "" {
			t.Errorf("%s aside lane expected 'short' strategy (none mapbook, 2 turns, non-empty preamble), got %+v", stateName, asideBundle)
		}

		mgrBundle := cfg.ResolveBundleStrategySpec("manager", false, "")
		if mgrBundle.Strategy != thinkstate.BundleStrategyLong ||
			mgrBundle.Mapbook != thinkstate.MapbookTierFull ||
			mgrBundle.LensStability != thinkstate.LensStabilityEpochLatched {
			t.Errorf("%s manager role expected 'long' strategy (full mapbook, epoch_latched), got %+v", stateName, mgrBundle)
		}
	}
}