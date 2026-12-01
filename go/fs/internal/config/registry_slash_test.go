package config_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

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

	// Challenge-dependent pipeline hides automatically in non-Challenger ThinkStates (concept)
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
