package generic

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type Mapbook struct{}

func (m *Mapbook) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	layers := make(map[thinkstate.MapbookLayer]string)
	layers[thinkstate.LayerConceptual] = "Workspace Overview: Generic ThinkState."
	return layers, nil
}

// ThinkState provides a baseline ThinkState implementation for non-code or lightweight environments.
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
	if len(s.config.Toolchain.Verify) > 0 || len(s.config.Toolchain.PreVerify) > 0 {
		return NewCIVerifier(s.config.Toolchain, s.config.VerifyTimeout())
	}
	return NewNoOpVerifier()
}

func (s *ThinkState) Mapbook() thinkstate.Mapbook {
	return &Mapbook{}
}

func (s *ThinkState) Patcher() workbench.Patcher {
	return s.PatcherForModel(s.config.Roles.Worker.Model)
}

func (s *ThinkState) PatcherForModel(workerModel string) workbench.Patcher {
	format, instructions := s.config.Roles.Worker.PatcherSpecForModel(workerModel, thinkstate.PatchFormatSearchReplace)
	if base, ok := thinkstate.DefaultPatcherRegistry().Build(format, instructions); ok {
		return base
	}
	return NewSearchReplacePatcher(instructions)
}

func (s *ThinkState) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return thinkstate.ScaffoldDirectories(ctx, workspace, s.config.ScaffoldDirectories)
}

func (s *ThinkState) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}
