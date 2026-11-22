package thinkstate

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

// CandidateProjector optionally extracts a high-signal structural summary (e.g., AST signatures)
// from a candidate's raw output for Manager review and synthesis.
type CandidateProjector interface {
	ProjectCandidate(ctx context.Context, rawOutput string) (string, error)
}

// ModelPatcherProvider is optionally implemented by a ThinkState to select a patch grammar
// tailored to a specific worker model while preserving domain post-processing hooks.
type ModelPatcherProvider interface {
	PatcherForModel(workerModel string) workspace.Patcher
}

type ThinkState interface {
	Config() Config
	Verifier() Verifier
	Mapbook() Mapbook
	Patcher() workspace.Patcher

	Initialize(ctx context.Context, directory string) error
	EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspaceRoot string) error
}

// ResolvePatcher returns a model-specific patcher if supported by ts, falling back to ts.Patcher().
func ResolvePatcher(ts ThinkState, workerModel string) workspace.Patcher {
	if ts == nil {
		return nil
	}
	if provider, ok := ts.(ModelPatcherProvider); ok {
		if patcher := provider.PatcherForModel(workerModel); patcher != nil {
			return patcher
		}
	}
	return ts.Patcher()
}
