package thinkstate

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// CandidateSnapshot carries the materialized files, raw model payload, and diff of a candidate proposal.
type CandidateSnapshot struct {
	Files      map[string]string
	RawPayload string
	Diff       string
}

// CandidateProjector optionally extracts a high-signal structural summary (e.g., AST signatures
// and clean file contents) from a candidate proposal for Manager review and synthesis.
type CandidateProjector interface {
	ProjectCandidate(ctx context.Context, candidate CandidateSnapshot) (string, error)
}

// ModelPatcherProvider is optionally implemented by a ThinkState to select a patch grammar
// tailored to a specific worker model while preserving domain post-processing hooks.
type ModelPatcherProvider interface {
	PatcherForModel(workerModel string) workbench.Patcher
}

type ThinkState interface {
	Config() Config
	Verifier() Verifier
	Mapbook() Mapbook
	Patcher() workbench.Patcher

	Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error
	EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error
}

// ResolvePatcher returns a model-specific patcher if supported by ts, falling back to ts.Patcher().
func ResolvePatcher(ts ThinkState, workerModel string) workbench.Patcher {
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
