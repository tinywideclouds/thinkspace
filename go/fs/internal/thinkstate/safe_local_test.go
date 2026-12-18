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

	if !cfg.DefaultSafeLocal() {
		t.Errorf("expected omitted safe_local YAML hint to default true when unsafe_local commands exist")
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

func TestConfig_SafeLocalExplicitYAMLHintOverridesHeuristic(t *testing.T) {
	var explicitFalse thinkstate.Config
	if err := yaml.Unmarshal([]byte(`
name: golang
safe_local: false
toolchain:
  verify:
    - cmd: "go test ./..."
      unsafe_local: true
`), &explicitFalse); err != nil {
		t.Fatalf("yaml.Unmarshal(explicitFalse) failed: %v", err)
	}
	if explicitFalse.DefaultSafeLocal() {
		t.Errorf("expected explicit safe_local: false YAML hint to return false even with unsafe_local commands")
	}

	var explicitTrue thinkstate.Config
	if err := yaml.Unmarshal([]byte(`
name: python
safe_local: true
`), &explicitTrue); err != nil {
		t.Fatalf("yaml.Unmarshal(explicitTrue) failed: %v", err)
	}
	if !explicitTrue.DefaultSafeLocal() {
		t.Errorf("expected explicit safe_local: true YAML hint to return true")
	}

	var cleanConcept thinkstate.Config
	if err := yaml.Unmarshal([]byte(`
name: concept
`), &cleanConcept); err != nil {
		t.Fatalf("yaml.Unmarshal(cleanConcept) failed: %v", err)
	}
	if cleanConcept.DefaultSafeLocal() {
		t.Errorf("expected ThinkState without unsafe_local commands or hint to default SafeLocal=false")
	}
}
