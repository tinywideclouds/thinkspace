package concept

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workspace"
)

type ThinkState struct {
	config thinkstate.Config
}

func New(cfg thinkstate.Config) *ThinkState {
	return &ThinkState{config: cfg}
}

func (s *ThinkState) Config() thinkstate.Config {
	return s.config
}

func (s *ThinkState) Verifier() thinkstate.Verifier {
	return &generic.NoOpVerifier{}
}

func (s *ThinkState) Mapbook() thinkstate.Mapbook {
	return NewConceptMapbook()
}

func (s *ThinkState) Patcher() workspace.Patcher {
	return generic.NewSearchReplacePatcher(s.config.Roles.Worker.PatcherInstructions)
}

func (s *ThinkState) Initialize(ctx context.Context, directory string) error {
	return thinkstate.ScaffoldDirectories(directory, s.config.ScaffoldDirectories)
}

func (s *ThinkState) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspaceRoot string) error {
	return nil
}
