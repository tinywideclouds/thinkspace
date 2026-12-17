package thinkstate_test

import (
	"context"
	"slices"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"gopkg.in/yaml.v3"
)

func TestVerifyCommandYAML_TypedOperationsAndChallengePeek(t *testing.T) {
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
    - cmd: "npx tsc --noEmit --pretty false"
    - cmd: "npx vitest run"
      unsafe_local: true
challenge:
  enabled: true
  verify:
    - cmd: "npx tsc --noEmit --pretty false"
    - cmd: "npx vitest run"
      unsafe_local: true
`
	var cfg thinkstate.Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	cfg.ApplyDefaults()

	if len(cfg.Toolchain.Verify) != 2 ||
		cfg.Toolchain.Verify[0].Cmd != "npx tsc --noEmit --pretty false" ||
		cfg.Toolchain.Verify[0].UnsafeLocal ||
		cfg.Toolchain.Verify[1].Cmd != "npx vitest run" ||
		!cfg.Toolchain.Verify[1].UnsafeLocal {
		t.Fatalf("unexpected Toolchain.Verify slice: %+v", cfg.Toolchain.Verify)
	}

	allUnsafe := cfg.AllUnsafeLocalCommands()
	if !slices.Equal(allUnsafe, []string{"npm ci --ignore-scripts", "npx vitest run"}) {
		t.Errorf("expected deduplicated unsafe_local commands [npm ci --ignore-scripts, npx vitest run], got %v", allUnsafe)
	}

	runnable, skipped := thinkstate.FilterVerifyCommands(cfg.Toolchain.Verify, true)
	if !slices.Equal(runnable, []string{"npx tsc --noEmit --pretty false"}) ||
		!slices.Equal(skipped, []string{"npx vitest run"}) {
		t.Errorf("unexpected FilterVerifyCommands output: runnable=%v skipped=%v", runnable, skipped)
	}

	if !cfg.Challenge.CanRunInSafeLocal(false) {
		t.Errorf("expected Challenge.CanRunInSafeLocal(false) == true")
	}
	if cfg.Challenge.CanRunInSafeLocal(true) {
		t.Errorf("expected Challenge.CanRunInSafeLocal(true) == false when challenge runner is unsafe_local")
	}

	ctx := thinkstate.WithSafeLocal(context.Background(), true)
	if !thinkstate.IsSafeLocal(ctx) {
		t.Errorf("expected IsSafeLocal(ctx) == true")
	}
	if thinkstate.IsSafeLocal(context.Background()) {
		t.Errorf("expected IsSafeLocal(background) == false")
	}
}
