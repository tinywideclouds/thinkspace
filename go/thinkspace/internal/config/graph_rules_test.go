package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestGraphRules_ThreeSpeedTaggingDigestProfilesAndValidation(t *testing.T) {
	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	graphCfg, hasGraph, err := reg.GraphRules()
	if err != nil || !hasGraph {
		t.Fatalf("GraphRules failed: has=%v err=%v", hasGraph, err)
	}

	// 1. Verify 3-speed tagging profiles (cohesive vs episodic vs journal)
	wantTagIDs := []string{"cohesive", "episodic", "journal"}
	if got := graphCfg.Tagging.SortedProfileIDs(); !slices.Equal(got, wantTagIDs) {
		t.Fatalf("Tagging.SortedProfileIDs = %v, want %v", got, wantTagIDs)
	}

	cohesive := graphCfg.Tagging.ResolveProfile("")
	if cohesive.ID != "cohesive" ||
		cohesive.Cadence != config.TagCadenceOnAction ||
		!cohesive.AutoStampEpoch ||
		cohesive.FastDepth != 2 {
		t.Errorf("unexpected default 'cohesive' tagging profile: %+v", cohesive)
	}

	episodic := graphCfg.Tagging.ResolveProfile("episodic")
	if episodic.ID != "episodic" ||
		episodic.Cadence != config.TagCadenceOnTurn ||
		episodic.AutoStampEpoch ||
		episodic.FastDepth != 1 {
		t.Errorf("unexpected 'episodic' tagging profile: %+v", episodic)
	}

	warmPrompt, err := graphCfg.Tagging.RenderTurnWarmPrompt(config.TurnWarmPromptData{
		WarmTurns: 2,
		Cadence:   "on_turn",
	})
	if err != nil || !strings.Contains(warmPrompt, "2 warm turn(s) remaining") || !strings.Contains(warmPrompt, "epoch_tags") {
		t.Errorf("unexpected rendered turn_warm_prompt: %q (err=%v)", warmPrompt, err)
	}

	persona, tailorPrompt, err := graphCfg.RenderStrategyTailorPrompt(config.StrategyTailorData{
		Baseline:   "episodic",
		PinnedTags: "film",
		UserIntent: "Film club reviews",
	})
	if err != nil || persona == "" || !strings.Contains(tailorPrompt, "Film club reviews") || !strings.Contains(tailorPrompt, "pinned_tags") {
		t.Errorf("unexpected rendered strategy_tailor_prompt: persona=%q prompt=%q err=%v", persona, tailorPrompt, err)
	}

	// 2. Verify digest profiles inside graph.yaml
	wantDigestIDs := []string{"continuous", "decisions", "episodic", "journal"}
	if got := graphCfg.Digest.SortedProfileIDs(); !slices.Equal(got, wantDigestIDs) {
		t.Fatalf("Digest.SortedProfileIDs = %v, want %v", got, wantDigestIDs)
	}

	baseMem := thinkstate.MemoryConfig{TriggerThreshold: 12, MaxVolatile: 20, ActiveBuffer: 6}
	epDigest := graphCfg.Digest.ResolveProfile("episodic", baseMem)
	if epDigest.ID != "episodic" || epDigest.TriggerThreshold != 8 || epDigest.MaxVolatile != 14 || epDigest.ActiveBuffer != 2 {
		t.Errorf("expected 'episodic' digest thresholds (8/14/2), got %+v", epDigest)
	}

	// 3. Per-chat graph.yaml overlay resolves cleanly via ResolveForChat
	wsRoot := t.TempDir()
	chatCfgDir := filepath.Join(wsRoot, "movies", "chats", "noir", "configs")
	if err := os.MkdirAll(chatCfgDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	customGraphYAML := `graph:
  version: 1
  type: "core"
  name: "Custom Film Salon Graph"
  tagging:
    default_profile: "salon"
    profiles:
      salon:
        label: "Film Salon"
        cadence: "on_turn"
        auto_stamp_epoch: false
        fast_depth: 1
        rule: "[TAXONOMY RULE]: Rotate movie epoch_tags cleanly."
  digest:
    default_profile: "salon"
    manual_prompt: "Manual: {{.Context}}"
    profiles:
      salon:
        label: "Film Salon"
        trigger_threshold: 6
        max_volatile: 10
        active_buffer: 2
        background_prompt: "Film chapter: {{.TargetWindow}}"
`
	if err := os.WriteFile(filepath.Join(chatCfgDir, "graph.yaml"), []byte(customGraphYAML), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	chatReg, err := reg.ResolveForChat(wsRoot, "movies", "noir")
	if err != nil {
		t.Fatalf("ResolveForChat failed: %v", err)
	}
	chatGraph, _, err := chatReg.GraphRules()
	if err != nil {
		t.Fatalf("chatReg.GraphRules failed: %v", err)
	}
	if prof := chatGraph.Tagging.ResolveProfile(""); prof.ID != "salon" || prof.Cadence != config.TagCadenceOnTurn {
		t.Errorf("expected chat tagging profile 'salon' (on_turn), got %+v", prof)
	}
	if dig := chatGraph.Digest.ResolveProfile("", baseMem); dig.ID != "salon" || dig.TriggerThreshold != 6 {
		t.Errorf("expected chat digest profile 'salon' (threshold 6), got %+v", dig)
	}

	// 4. Validation errors on bad cadence, missing default_profile, or malformed Go templates
	for _, badYAML := range []string{
		"graph:\n  type: core\n  name: Bad\n  tagging:\n    default_profile: missing\n    profiles:\n      cohesive:\n        rule: ok\n",
		"graph:\n  type: core\n  name: BadCad\n  tagging:\n    profiles:\n      ep:\n        cadence: magic\n        rule: ok\n",
		"graph:\n  type: core\n  name: BadTmpl\n  digest:\n    background_prompt: \"{{ .Unclosed\"\n",
	} {
		if _, parseErr := config.ParseConfigBytes([]byte(badYAML)); parseErr == nil {
			t.Errorf("expected ParseConfigBytes to fail on invalid graph YAML:\n%s", badYAML)
		}
	}
}