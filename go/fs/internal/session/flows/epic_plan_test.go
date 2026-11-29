package flows_test

import (
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
)

func TestEpicGraphPlan_FanInModePrecedenceNormalizationCloneAndMergeReplan(t *testing.T) {
	rawJSON := `{
		"goal": "Refactor session layer",
		"invariants": "Keep models pure",
		"default_fan_in_mode": "  BRIEF_RECEIPT ",
		"phase_fan_in_modes": {
			"0": "TIMELINE_REVIEW",
			"1": "unknown_value",
			"-2": "graph_only"
		},
		"packages": [
			{
				"id": "wp-1",
				"title": "Contracts",
				"instruction": "Extract interfaces",
				"target_files": ["src/a.go"]
			},
			{
				"id": "wp-2",
				"title": "Adapters",
				"instruction": "Wire adapters",
				"depends_on": ["wp-1"],
				"target_files": ["src/b.go"],
				"fan_in_mode": " GRAPH_ONLY "
			},
			{
				"id": "wp-3",
				"title": "Tests",
				"instruction": "Add unit tests",
				"depends_on": ["wp-2"],
				"target_files": ["src/b_test.go"],
				"fan_in_mode": "invalid_mode"
			}
		]
	}`

	plan, err := flows.ParseEpicPlanJSON(rawJSON)
	if err != nil {
		t.Fatalf("ParseEpicPlanJSON failed: %v", err)
	}

	// 1. ValidateAndNormalize cleans casing and strips invalid/negative phase entries
	if plan.DefaultFanInMode != flows.FanInBriefReceipt {
		t.Errorf("expected DefaultFanInMode=%q, got %q", flows.FanInBriefReceipt, plan.DefaultFanInMode)
	}
	if len(plan.PhaseFanInModes) != 1 || plan.PhaseFanInModes[0] != flows.FanInTimelineReview {
		t.Errorf("expected only valid phase 0 mode to survive normalization, got %+v", plan.PhaseFanInModes)
	}
	if plan.Packages[1].FanInMode != flows.FanInGraphOnly {
		t.Errorf("expected wp-2 FanInMode=%q, got %q", flows.FanInGraphOnly, plan.Packages[1].FanInMode)
	}
	if plan.Packages[2].FanInMode != flows.FanInUnspecified {
		t.Errorf("expected invalid wp-3 FanInMode to normalize to empty, got %q", plan.Packages[2].FanInMode)
	}

	// 2. EffectiveFanInMode precedence: package override -> phase override -> plan default -> timeline_review
	if got := plan.EffectiveFanInMode(0, []string{"wp-1"}); got != flows.FanInTimelineReview {
		t.Errorf("wave 0 (wp-1): expected phase override %q, got %q", flows.FanInTimelineReview, got)
	}
	if got := plan.EffectiveFanInMode(1, []string{"wp-2"}); got != flows.FanInGraphOnly {
		t.Errorf("wave 1 (wp-2): expected package override %q, got %q", flows.FanInGraphOnly, got)
	}
	if got := plan.EffectiveFanInMode(2, []string{"wp-3"}); got != flows.FanInBriefReceipt {
		t.Errorf("wave 2 (wp-3): expected plan DefaultFanInMode %q, got %q", flows.FanInBriefReceipt, got)
	}
	var nilPlan *flows.EpicGraphPlan
	if got := nilPlan.EffectiveFanInMode(0, nil); got != flows.FanInTimelineReview {
		t.Errorf("nil plan: expected fallback %q, got %q", flows.FanInTimelineReview, got)
	}

	// 3. Clone isolates PhaseFanInModes map mutations
	cloned := plan.Clone()
	cloned.PhaseFanInModes[2] = flows.FanInGraphOnly
	if _, leaked := plan.PhaseFanInModes[2]; leaked {
		t.Errorf("mutating cloned PhaseFanInModes leaked back into original plan")
	}

	// 4. MergeReplan preserves completed packages & PhaseFanInModes while clearing SubFlowID on revised tail
	plan.Packages[0].Status = flows.WorkPackageCompleted
	plan.Packages[0].CandidateID = "cand-wp-1"
	plan.Packages[0].LeafNodeID = uuid.NewV7()
	plan.Packages[0].SubFlowID = "flow-preserved-1"

	revised := &flows.EpicGraphPlan{
		Goal: "Refactor session layer v2",
		Packages: []flows.WorkPackage{
			{
				ID:          "wp-1",
				Title:       "Should be ignored because wp-1 is already completed",
				Instruction: "Ignored",
			},
			{
				ID:          "wp-2",
				Title:       "Adapters v2",
				Instruction: "Wire adapters with steered helper",
				DependsOn:   []string{"wp-1"},
				TargetFiles: []string{"src/b.go"},
				AgentCount:  2,
				SubFlowID:   "stale-subflow-id",
				FanInMode:   flows.FanInBriefReceipt,
			},
		},
	}

	if err := plan.MergeReplan(revised); err != nil {
		t.Fatalf("MergeReplan failed: %v", err)
	}
	if len(plan.Packages) != 2 {
		t.Fatalf("expected 2 packages after MergeReplan, got %d", len(plan.Packages))
	}
	if plan.Packages[0].SubFlowID != "flow-preserved-1" || plan.Packages[0].CandidateID != "cand-wp-1" {
		t.Errorf("expected completed wp-1 metadata preserved, got %+v", plan.Packages[0])
	}
	if plan.Packages[1].SubFlowID != "" || plan.Packages[1].Status != flows.WorkPackagePending || plan.Packages[1].FanInMode != flows.FanInBriefReceipt {
		t.Errorf("expected revised wp-2 to reset SubFlowID/Status while keeping new FanInMode, got %+v", plan.Packages[1])
	}
	if plan.DefaultFanInMode != flows.FanInBriefReceipt || plan.PhaseFanInModes[0] != flows.FanInTimelineReview {
		t.Errorf("expected MergeReplan to preserve plan-level fan-in settings, got default=%q phases=%+v", plan.DefaultFanInMode, plan.PhaseFanInModes)
	}
}
