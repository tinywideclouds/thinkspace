package thinkstate_test

import (
	"context"
	"slices"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"gopkg.in/yaml.v3"
)

func TestSafeLocalYAML_MixedStringAndObjectCommandsAndChallengePeek(t *testing.T) {
	rawYAML := `
name: typescript
driver: plugin
runtime: container
toolchain:
  marker_files:
    - "tsconfig.json"
  pre_verify:
    - cmd: "npm ci --ignore-scripts"
      unsafe_local: true
  verify:
    - "npx tsc --noEmit --pretty false"
    - cmd: "npx vitest run"
      unsafe_local: true
challenge:
  enabled: true
  verify:
    - "npx tsc --noEmit --pretty false"
    - cmd: "npx vitest run"
      unsafe_local: true
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	cfg.ApplyDefaults()

	if len(cfg.Toolchain.Verify) != 2 || cfg.Toolchain.Verify[0] != "npx tsc --noEmit --pretty false" || cfg.Toolchain.Verify[1] != "npx vitest run" {
		t.Fatalf("unexpected Toolchain.Verify slice: %v", cfg.Toolchain.Verify)
	}
	if cfg.Toolchain.IsCommandUnsafeLocal("npx tsc --noEmit --pretty false") {
		t.Errorf("expected tsc --noEmit to remain safe in local mode")
	}
	if !cfg.Toolchain.IsCommandUnsafeLocal("npx vitest run") {
		t.Errorf("expected vitest run to be flagged unsafe_local")
	}
	if !cfg.Toolchain.IsCommandUnsafeLocal("npm ci --ignore-scripts") {
		t.Errorf("expected npm ci pre_verify command to be flagged unsafe_local")
	}

	// AllUnsafeLocalCommands deduplicates across toolchain.pre_verify, toolchain.verify, and challenge.verify
	allUnsafe := cfg.AllUnsafeLocalCommands()
	if !slices.Equal(allUnsafe, []string{"npm ci --ignore-scripts", "npx vitest run"}) {
		t.Errorf("expected deduplicated unsafe_local commands [npm ci --ignore-scripts, npx vitest run], got %v", allUnsafe)
	}

	// Challenge Peek: allowed when safeLocal=false; blocked when safeLocal=true because vitest run is unsafe_local!
	if !cfg.Challenge.CanRunInSafeLocal(false) {
		t.Errorf("expected Challenge.CanRunInSafeLocal(false) == true")
	}
	if cfg.Challenge.CanRunInSafeLocal(true) {
		t.Errorf("expected Challenge.CanRunInSafeLocal(true) == false when challenge runner is unsafe_local")
	}

	// Context propagation
	ctx := thinkstate.WithSafeLocal(context.Background(), true)
	if !thinkstate.IsSafeLocal(ctx) {
		t.Errorf("expected IsSafeLocal(ctx) == true")
	}
	if thinkstate.IsSafeLocal(context.Background()) {
		t.Errorf("expected IsSafeLocal(background) == false")
	}
}
