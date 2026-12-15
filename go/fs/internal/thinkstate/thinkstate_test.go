package thinkstate_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type patcherOnlyThinkState struct {
	stubPlainThinkState
	defaultPatcher workbench.Patcher
}

func (s patcherOnlyThinkState) Patcher() workbench.Patcher { return s.defaultPatcher }

type modelAwarePatcherThinkState struct {
	patcherOnlyThinkState
	byModel map[string]workbench.Patcher
}

func (s modelAwarePatcherThinkState) PatcherForModel(workerModel string) workbench.Patcher {
	return s.byModel[workerModel]
}

func TestResolvePatcher_NilFallbackAndModelSpecificOverride(t *testing.T) {
	if got := thinkstate.ResolvePatcher(nil, "gemini-4-hydrogen"); got != nil {
		t.Errorf("expected nil patcher for nil ThinkState, got %v", got)
	}

	base := &stubPatcher{instructions: "default-patcher"}
	override := &stubPatcher{instructions: "model-specific-patcher"}

	plain := patcherOnlyThinkState{defaultPatcher: base}
	if got := thinkstate.ResolvePatcher(plain, "custom-model"); got != base {
		t.Errorf("expected fallback to ts.Patcher(), got %v", got)
	}

	aware := modelAwarePatcherThinkState{
		patcherOnlyThinkState: patcherOnlyThinkState{defaultPatcher: base},
		byModel:               map[string]workbench.Patcher{"claude-sonnet": override},
	}
	if got := thinkstate.ResolvePatcher(aware, "claude-sonnet"); got != override {
		t.Errorf("expected model-specific override patcher, got %v", got)
	}
	if got := thinkstate.ResolvePatcher(aware, "unmapped-model"); got != base {
		t.Errorf("expected fallback to default patcher when PatcherForModel returns nil, got %v", got)
	}
}
