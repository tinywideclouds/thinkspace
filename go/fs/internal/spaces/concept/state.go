package concept

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/spaces"
	"github.com/tinywideclouds.com/thinkspace/internal/spaces/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type ConceptState struct {
	config spaces.ThinkStateConfig
}

func NewConceptState(cfg spaces.ThinkStateConfig) *ConceptState {
	return &ConceptState{config: cfg}
}

func (s *ConceptState) Config() spaces.ThinkStateConfig {
	return s.config
}

func (s *ConceptState) Verifier() spaces.Verifier {
	return &generic.NoOpVerifier{}
}

func (s *ConceptState) Mapbook() spaces.Mapbook {
	return NewConceptMapbook()
}

func (s *ConceptState) Patcher() workspace.Patcher {
	return generic.NewSearchReplacePatcher(s.config.Roles.Worker.PatcherInstructions)
}

func (s *ConceptState) Initialize(ctx context.Context, directory string) error {
	return spaces.ScaffoldDirectories(directory, s.config.ScaffoldDirectories)
}

func (s *ConceptState) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspaceRoot string) error {
	return nil
}
