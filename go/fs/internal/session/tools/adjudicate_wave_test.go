package tools_test

import (
	"context"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
)

func TestAdjudicateWaveTool_ExecuteAndValidation(t *testing.T) {
	tool := tools.NewAdjudicateWaveTool()

	res, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.WaveRationale:        "wp-tasks is clean and passes tests; wp-broker leaked protobuf imports.",
			tools.WaveMilestoneSummary: "Phase 1 merged `wp-tasks`; `wp-broker` queued for facade decoupling.",
			tools.WaveRequireHumanGate: true,
			tools.WaveFileSelections: []any{
				map[string]any{
					"candidate_id": "cand-1101",
					"paths":        []any{"src/internal/api/tasks.go", "src/internal/api/tasks_test.go"},
				},
			},
			tools.WaveReworkPackages: []any{
				map[string]any{
					"package_id":        "wp-broker",
					"base_candidate_id": "cand-2013",
					"critique":          "Route through internal/api/facade instead of importing pb directly.",
					"agent_count":       1,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("AdjudicateWaveTool.Execute failed: %v", err)
	}

	sig, ok := res.Signal.(*signals.SignalAdjudicateWave)
	if !ok {
		t.Fatalf("expected *signals.SignalAdjudicateWave, got %T", res.Signal)
	}
	if !sig.Decision.RequireHumanGate {
		t.Errorf("expected RequireHumanGate=true")
	}
	if len(sig.Decision.FileSelections) != 1 || sig.Decision.FileSelections[0].CandidateID != "cand-1101" {
		t.Errorf("unexpected FileSelections: %+v", sig.Decision.FileSelections)
	}
	if len(sig.Decision.ReworkPackages) != 1 || sig.Decision.ReworkPackages[0].PackageID != "wp-broker" {
		t.Errorf("unexpected ReworkPackages: %+v", sig.Decision.ReworkPackages)
	}
	if sig.Decision.MilestoneSummary != "Phase 1 merged `wp-tasks`; `wp-broker` queued for facade decoupling." {
		t.Errorf("unexpected MilestoneSummary: %q", sig.Decision.MilestoneSummary)
	}

	// Reject empty rationale + summary
	if _, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{},
	}); err == nil {
		t.Errorf("expected error when both rationale and milestone_summary are empty")
	}

	// Reject incomplete rework package entry
	if _, err := tool.Execute(context.Background(), tools.ExecutionContext{
		RawArguments: map[string]any{
			tools.WaveRationale: "Needs rework",
			tools.WaveReworkPackages: []any{
				map[string]any{"package_id": "wp-1"},
			},
		},
	}); err == nil {
		t.Errorf("expected error when rework package omits critique")
	}
}
