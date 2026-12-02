package concept

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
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

func (s *ThinkState) Patcher() workbench.Patcher {
	return generic.NewSearchReplacePatcher(s.config.Roles.Worker.PatcherInstructions)
}

func (s *ThinkState) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return thinkstate.ScaffoldDirectories(ctx, workspace, s.config.ScaffoldDirectories)
}

func (s *ThinkState) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}
