package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
)

const AdjudicateWave ToolName = "adjudicate_wave"

const (
	WaveRationale        = "rationale"
	WaveMilestoneSummary = "milestone_summary"
	WaveFileSelections   = "file_selections"
	WaveReworkPackages   = "rework_packages"
	WaveRequireHumanGate = "require_human_gate"
)

type AdjudicateWaveRequest struct {
	Rationale        string                         `json:"rationale"`
	MilestoneSummary string                         `json:"milestone_summary"`
	FileSelections   []flows.CandidateFileSelection `json:"file_selections,omitempty"`
	ReworkPackages   []flows.WaveReworkSpec         `json:"rework_packages,omitempty"`
	RequireHumanGate bool                           `json:"require_human_gate,omitempty"`
}

// AdjudicateWaveTool allows the wave_reviewer role to approve a mechanically merged wave
// with zero code-token regeneration, cherry-pick clean files across candidates, send flawed
// work packages back for targeted rework, and emit the main-timeline milestone conclusion.
type AdjudicateWaveTool struct{}

func NewAdjudicateWaveTool() *AdjudicateWaveTool {
	return &AdjudicateWaveTool{}
}

func (t *AdjudicateWaveTool) Name() ToolName {
	return AdjudicateWave
}

func (t *AdjudicateWaveTool) DefaultDescription() string {
	return "Record the architectural wave review verdict, optional zero-token file cherry-picks, targeted package rework critiques, and main-timeline milestone summary."
}

func (t *AdjudicateWaveTool) Execute(ctx context.Context, ec ExecutionContext) (ToolResponse, error) {
	argumentBytes, err := json.Marshal(ec.RawArguments)
	if err != nil {
		return ToolResponse{}, fmt.Errorf("marshaling adjudicate_wave arguments: %w", err)
	}

	var req AdjudicateWaveRequest
	if err := json.Unmarshal(argumentBytes, &req); err != nil {
		return ToolResponse{}, fmt.Errorf("invalid adjudicate_wave schema: %w", err)
	}

	rationale := strings.TrimSpace(req.Rationale)
	summary := strings.TrimSpace(req.MilestoneSummary)
	if rationale == "" && summary == "" {
		if ec.Emitter != nil {
			ec.Emitter.Emit(telemetryChannelForAddress(ec.Address), telemetry.Event{
				ID:        uuid.NewV7(),
				Type:      "system_intercept",
				Timestamp: time.Now(),
				Message:   "Wave reviewer provided an empty rationale and milestone_summary.",
			})
		}
		return ToolResponse{}, fmt.Errorf("adjudicate_wave requires a non-empty rationale or milestone_summary")
	}
	if rationale == "" {
		rationale = summary
	}
	if summary == "" {
		summary = rationale
	}

	var cleanSelections []flows.CandidateFileSelection
	for i, sel := range req.FileSelections {
		candID := strings.TrimSpace(sel.CandidateID)
		if candID == "" || len(sel.Paths) == 0 {
			return ToolResponse{}, fmt.Errorf("file_selections[%d] requires candidate_id and non-empty paths", i)
		}
		var paths []string
		for _, p := range sel.Paths {
			if strings.TrimSpace(p) == "*" {
				paths = []string{"*"}
				break
			}
			cleaned, pathErr := normalizeCleanPaths([]string{p})
			if pathErr != nil {
				return ToolResponse{}, fmt.Errorf("file_selections[%d]: %w", i, pathErr)
			}
			paths = append(paths, cleaned...)
		}
		cleanSelections = append(cleanSelections, flows.CandidateFileSelection{
			CandidateID: candID,
			Paths:       paths,
		})
	}

	var cleanReworks []flows.WaveReworkSpec
	for i, rw := range req.ReworkPackages {
		pkgID := strings.TrimSpace(rw.PackageID)
		critique := strings.TrimSpace(rw.Critique)
		if pkgID == "" || critique == "" {
			return ToolResponse{}, fmt.Errorf("rework_packages[%d] requires both package_id and critique", i)
		}
		cleanReworks = append(cleanReworks, flows.WaveReworkSpec{
			PackageID:       pkgID,
			BaseCandidateID: strings.TrimSpace(rw.BaseCandidateID),
			Critique:        critique,
			AgentCount:      rw.AgentCount,
		})
	}

	decision := flows.WaveReviewDecision{
		Rationale:        rationale,
		MilestoneSummary: summary,
		FileSelections:   cleanSelections,
		ReworkPackages:   cleanReworks,
		RequireHumanGate: req.RequireHumanGate,
	}

	return ToolResponse{
		Signal:  &signals.SignalAdjudicateWave{Decision: decision},
		Content: rationale,
	}, nil
}
