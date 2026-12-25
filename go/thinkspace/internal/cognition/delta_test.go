package cognition_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
)

func TestComputeContextDelta_DetectsDriftAcrossAllSections(t *testing.T) {
	asSent := cognition.ThinkBundle{
		Rules: cognition.SystemRules{Persona: "Old persona"},
		Mapbook: cognition.Mapbook{
			Maps: map[string]string{"Structural": "tree v1"},
		},
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky Invariant"},
			RecalledMemory: []string{"Digest A"},
			WorkingMemory: []cognition.TrajectoryEvent{
				{Role: "user", Content: "Turn 1"},
				{Role: "model", Content: "Reply 1"},
			},
			Catalyst: cognition.TrajectoryEvent{Role: "user", Content: "Build API"},
		},
		Workbench: []cognition.WorkbenchItem{
			{Path: "src/main.go", Content: "v1", TokenCount: 10},
			{Path: "src/legacy.go", Content: "old", TokenCount: 8},
		},
	}

	sameDelta := cognition.ComputeContextDelta(asSent, asSent)
	if !sameDelta.Identical || sameDelta.TokenDelta != 0 {
		t.Fatalf("expected Identical=true and TokenDelta=0, got %+v", sameDelta)
	}

	cognition.ApplyConfigProvenanceDelta(&sameDelta, "space", "sha-a", "chat", "sha-b")
	if !sameDelta.ConfigChanged || sameDelta.Identical {
		t.Errorf("expected ConfigChanged=true and Identical=false when YAML tier/hash changed")
	}

	asNow := cognition.ThinkBundle{
		Rules: cognition.SystemRules{Persona: "New persona"},
		Mapbook: cognition.Mapbook{
			Maps: map[string]string{"Structural": "tree v2"},
		},
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky Invariant"},
			RecalledMemory: []string{"Digest A", "Digest B (compressed Turn 1)"},
			WorkingMemory:  []cognition.TrajectoryEvent{},
			Catalyst:       cognition.TrajectoryEvent{Role: "user", Content: "Build REST API v2"},
		},
		Workbench: []cognition.WorkbenchItem{
			{Path: "src/main.go", Content: "v2 updated", TokenCount: 25},
			{Path: "src/router.go", Content: "new router", TokenCount: 15},
		},
	}

	diff := cognition.ComputeContextDelta(asSent, asNow)
	if diff.Identical {
		t.Fatalf("expected Identical=false")
	}
	if !diff.PersonaChanged || !diff.WorkingMemoryChanged || !diff.CatalystChanged {
		t.Errorf("expected persona, working memory, and catalyst changes to be flagged: %+v", diff)
	}
	if len(diff.ChangedMapbookLayers) != 1 || diff.ChangedMapbookLayers[0] != "Structural" {
		t.Errorf("expected Structural layer change, got %v", diff.ChangedMapbookLayers)
	}
	if diff.AddedLongTermCount != 1 || diff.RemovedLongTermCount != 0 {
		t.Errorf("expected +1/-0 LTM delta, got +%d/-%d", diff.AddedLongTermCount, diff.RemovedLongTermCount)
	}
	if len(diff.FileDeltas) != 3 {
		t.Fatalf("expected 3 file deltas (legacy removed, main modified, router added), got %+v", diff.FileDeltas)
	}
}