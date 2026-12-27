package config_test

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestParseConfigBytes(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		validate func(t *testing.T, parsed *config.ParsedConfig)
	}{
		{
			name: "Golang Space",
			yaml: `
golang:
  type: "thinkstate"
  name: "Golang Environment"
  system_prompt: "Base rules"
  roles:
    worker:
      intention: "code_generation"
      max_tokens: 8192
      retry_prompt: "mock retry prompt"
      system_prompt: "Must use /src"
`,
			validate: func(t *testing.T, parsed *config.ParsedConfig) {
				cfg, ok := parsed.ThinkStates["golang"]
				if !ok {
					t.Fatalf("missing golang space")
				}
				if cfg.Name != "Golang Environment" {
					t.Errorf("expected 'Golang Environment', got %q", cfg.Name)
				}
				if cfg.Roles.Worker.MaxTokens != 8192 {
					t.Errorf("expected 8192 max tokens, got %d", cfg.Roles.Worker.MaxTokens)
				}
			},
		},
		{
			name: "Core System Config",
			yaml: `
digest:
  type: "core"
  name: "Digest Manager"
`,
			validate: func(t *testing.T, parsed *config.ParsedConfig) {
				node, ok := parsed.Core["digest"]
				if !ok {
					t.Fatalf("missing digest core config")
				}

				var cfg struct {
					Name string `yaml:"name"`
				}
				if err := node.Decode(&cfg); err != nil {
					t.Fatalf("failed to decode node: %v", err)
				}

				if cfg.Name != "Digest Manager" {
					t.Errorf("expected 'Digest Manager', got %q", cfg.Name)
				}
			},
		},
		{
			name: "Core Models And Provider Configs",
			yaml: `
models:
  version: 9
  type: "core"
  name: "Models & Cognitive Intentions"
  default_router: "deterministic"
  model_tiers:
    fast: "gemini/helium"
    chat: "gemini/neon"
    deep: "gemini/carbon"
  intentions:
    simple_chat:
      model: "chat"
      thinking: "low"
      bundle_strategy: "medium"
      fallback: "fast"
    architect:
      model: "deep"
      thinking: "high"
      bundle_strategy: "long"
      fallback: "chat"
      fallback_thinking: "high"
gemini:
  version: 5
  type: "provider"
  driver: "gemini"
  name: "Google Gemini Provider"
  thinking_levels:
    low: "LOW"
    high: "HIGH"
  models:
    helium:
      wire_name: "gemini-4-helium"
      description: "Fast engine"
    neon:
      wire_name: "gemini-4-neon"
      description: "Balanced chat engine"
    carbon:
      wire_name: "gemini-4-carbon"
      description: "Deep architect engine"
`,
			validate: func(t *testing.T, parsed *config.ParsedConfig) {
				modelsNode, ok := parsed.Core["models"]
				if !ok {
					t.Fatalf("missing models core config")
				}

				var mCfg config.ModelsConfig
				if err := modelsNode.Decode(&mCfg); err != nil {
					t.Fatalf("failed to decode models node: %v", err)
				}
				if mCfg.EffectiveDefaultRouter() != "deterministic" {
					t.Errorf("expected EffectiveDefaultRouter 'deterministic', got %q", mCfg.EffectiveDefaultRouter())
				}
				avail := mCfg.SortedAvailableModels(parsed.ProviderCatalogs)
				if len(avail) != 3 || avail[0].ID != "chat" || avail[1].ID != "deep" || avail[2].ID != "fast" {
					t.Errorf("unexpected SortedAvailableModels: %+v", avail)
				}
				resolved := mCfg.ResolveSpec(parsed.ProviderCatalogs, "simple_chat", "", "", "")
				if resolved.Family != "gemini" ||
					resolved.Name != "gemini-4-neon" ||
					resolved.Thinking != "low" ||
					resolved.FallbackName != "gemini-4-helium" {
					t.Errorf("unexpected resolved simple_chat ModelSpec: %+v", resolved)
				}

				provNode, ok := parsed.Providers["gemini"]
				if !ok {
					t.Fatalf("missing gemini provider config")
				}
				var provHdr config.ProviderHeader
				if err := provNode.Decode(&provHdr); err != nil {
					t.Fatalf("failed to decode gemini provider header: %v", err)
				}
				if provHdr.Name != "Google Gemini Provider" ||
					provHdr.ThinkingLevels["high"] != "HIGH" ||
					provHdr.Models["neon"].WireName != "gemini-4-neon" {
					t.Errorf("unexpected gemini provider header: %+v", provHdr)
				}
			},
		},
		{
			name: "Flow Config",
			yaml: `
fanout:
  type: "flow"
  name: "Parallel FanOut"
  retry_prompt: "Retry: {{.ErrorTrace}}"
  review_prompt: "Review: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  refine_prompt: "Refine: {{ range .Branches }}{{.CandidateID}}{{ end }}"
  synthesize_prompt: "Synthesize best version."
  synthesis_review_prompt: "Summary of {{ .CandidateID }}"
`,
			validate: func(t *testing.T, parsed *config.ParsedConfig) {
				node, ok := parsed.Flows["fanout"]
				if !ok {
					t.Fatalf("missing fanout flow")
				}

				var cfg config.FanOutFlowConfig
				if err := node.Decode(&cfg); err != nil {
					t.Fatalf("failed to decode node: %v", err)
				}

				if cfg.Name != "Parallel FanOut" {
					t.Errorf("expected 'Parallel FanOut', got %q", cfg.Name)
				}
				if cfg.SynthesizePrompt != "Synthesize best version." {
					t.Errorf("expected SynthesizePrompt 'Synthesize best version.', got %q", cfg.SynthesizePrompt)
				}
				if cfg.SynthesisReviewPrompt != "Summary of {{ .CandidateID }}" {
					t.Errorf("expected SynthesisReviewPrompt 'Summary of {{ .CandidateID }}', got %q", cfg.SynthesisReviewPrompt)
				}
			},
		},
		{
			name: "Guided Epic Flow Config",
			yaml: `
guided_epic:
  type: "flow"
  driver: "guided_epic"
  name: "Timeline-Paced Guided Epic"
  retry_prompt: "Retry: {{.ErrorTrace}}"
  planner_prompt: "Compile dependency DAG JSON:"
  milestone_prompt: "Phase {{ .PhaseIndex }} complete ({{ .CompletedCount }}/{{ .TotalCount }})."
`,
			validate: func(t *testing.T, parsed *config.ParsedConfig) {
				node, ok := parsed.Flows["guided_epic"]
				if !ok {
					t.Fatalf("missing guided_epic flow")
				}

				var cfg flows.GuidedEpicConfig
				if err := node.Decode(&cfg); err != nil {
					t.Fatalf("failed to decode guided_epic node: %v", err)
				}
				if cfg.Name != "Timeline-Paced Guided Epic" {
					t.Errorf("expected 'Timeline-Paced Guided Epic', got %q", cfg.Name)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := config.ParseConfigBytes([]byte(tt.yaml))
			if err != nil {
				t.Fatalf("unexpected error parsing yaml: %v", err)
			}
			tt.validate(t, parsed)
		})
	}
}

func TestParseConfigBytes_FanOutAndSchemaValidationErrors(t *testing.T) {
	tests := []struct {
		name        string
		yaml        string
		expectedErr string
	}{
		{
			name: "Missing refine_prompt",
			yaml: `
fanout:
  type: "flow"
  name: "Parallel FanOut"
  retry_prompt: "Retry"
  review_prompt: "Review"
  synthesize_prompt: "Synthesize"
  synthesis_review_prompt: "Summary"
`,
			expectedErr: "refine_prompt",
		},
		{
			name: "Missing synthesize_prompt",
			yaml: `
fanout:
  type: "flow"
  name: "Parallel FanOut"
  retry_prompt: "Retry"
  review_prompt: "Review"
  refine_prompt: "Refine"
  synthesis_review_prompt: "Summary"
`,
			expectedErr: "synthesize_prompt",
		},
		{
			name: "Missing synthesis_review_prompt",
			yaml: `
fanout:
  type: "flow"
  name: "Parallel FanOut"
  retry_prompt: "Retry"
  review_prompt: "Review"
  refine_prompt: "Refine"
  synthesize_prompt: "Synthesize"
`,
			expectedErr: "synthesis_review_prompt",
		},
		{
			name: "Malformed template syntax in refine_prompt",
			yaml: `
fanout:
  type: "flow"
  name: "Parallel FanOut"
  retry_prompt: "Retry"
  review_prompt: "Review"
  refine_prompt: "Refine {{ range .Branches "
  synthesize_prompt: "Synthesize"
  synthesis_review_prompt: "Summary"
`,
			expectedErr: "refine_prompt",
		},
		{
			name: "Guided Epic missing milestone_prompt",
			yaml: `
guided_epic:
  type: "flow"
  driver: "guided_epic"
  name: "Guided Epic"
  retry_prompt: "Retry"
  planner_prompt: "Plan"
`,
			expectedErr: "milestone_prompt",
		},
		{
			name: "Guided Epic malformed milestone_prompt",
			yaml: `
guided_epic:
  type: "flow"
  driver: "guided_epic"
  name: "Guided Epic"
  retry_prompt: "Retry"
  planner_prompt: "Plan"
  milestone_prompt: "Broken {{ .PhaseIndex "
`,
			expectedErr: "milestone_prompt",
		},
		{
			name: "Models missing model_tiers",
			yaml: `
models:
  type: "core"
  name: "Models"
  intentions:
    architect:
      model: "deep"
`,
			expectedErr: "model_tiers",
		},
		{
			name: "Models model_tier invalid provider/model format",
			yaml: `
models:
  type: "core"
  name: "Models"
  model_tiers:
    deep: "gemini-4-carbon"
`,
			expectedErr: "<provider>/<model_key>",
		},
		{
			name: "Models intention references unknown model tier",
			yaml: `
models:
  type: "core"
  name: "Models"
  model_tiers:
    fast: "gemini/helium"
  intentions:
    architect:
      model: "nonexistent"
`,
			expectedErr: "unknown model tier",
		},
		{
			name: "Models tier references model missing from provider catalog",
			yaml: `
models:
  type: "core"
  name: "Models"
  model_tiers:
    fast: "gemini/missing_model"
gemini:
  type: "provider"
  driver: "gemini"
  name: "Gemini"
  thinking_levels:
    low: "LOW"
  models:
    helium:
      wire_name: "gemini-4-helium"
`,
			expectedErr: "unknown model \"missing_model\" in provider \"gemini\"",
		},
		{
			name: "Models invalid default_router",
			yaml: `
models:
  type: "core"
  name: "Models"
  default_router: "magic_8_ball"
  model_tiers:
    fast: "gemini/helium"
`,
			expectedErr: "default_router",
		},
		{
			name: "Provider missing thinking_levels",
			yaml: `
gemini:
  type: "provider"
  driver: "gemini"
  name: "Gemini"
  models:
    helium:
      wire_name: "gemini-4-helium"
`,
			expectedErr: "thinking_levels",
		},
		{
			name: "Provider missing models catalog",
			yaml: `
gemini:
  type: "provider"
  driver: "gemini"
  name: "Gemini"
  thinking_levels:
    low: "LOW"
`,
			expectedErr: "models",
		},
		{
			name: "Provider model missing wire_name",
			yaml: `
gemini:
  type: "provider"
  driver: "gemini"
  name: "Gemini"
  thinking_levels:
    low: "LOW"
  models:
    helium:
      description: "Missing wire_name"
`,
			expectedErr: "wire_name",
		},
		{
			name: "ThinkStates rules malformed template",
			yaml: `
thinkstates:
  type: "core"
  name: "ThinkStates Rules"
  global_system_rule: "Broken {{ .ActiveThinkState "
  workbench_root_rule: "Root {{ .SourceRoot }}"
  taxonomy_rule: "Tag cleanly"
`,
			expectedErr: "global_system_rule",
		},
		{
			name: "ThinkStates rules missing required taxonomy_rule",
			yaml: `
thinkstates:
  type: "core"
  name: "ThinkStates Rules"
  global_system_rule: "Active {{ .ActiveThinkState }}"
  workbench_root_rule: "Root {{ .SourceRoot }}"
`,
			expectedErr: "taxonomy_rule",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := config.ParseConfigBytes([]byte(tt.yaml))
			if err == nil {
				t.Fatalf("expected ParseConfigBytes to fail validation, got nil")
			}
			if !strings.Contains(err.Error(), tt.expectedErr) {
				t.Errorf("expected error mentioning %q, got: %v", tt.expectedErr, err)
			}
		})
	}
}