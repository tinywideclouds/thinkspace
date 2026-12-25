package thinkstate

import (
	"context"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// MapbookLayer represents a distinct slice of the workspace context.
type MapbookLayer string

const (
	LayerStructural    MapbookLayer = "Structural"
	LayerConceptual    MapbookLayer = "Conceptual"
	LayerMacroTemporal MapbookLayer = "MacroTemporal"
)

// Mapbook generates context layers from a local or remote WorkspaceFS.
type Mapbook interface {
	// GenerateLayers returns a map of layer names to their compiled string representation
	// at the default full detail tier.
	GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[MapbookLayer]string, error)
}

// TieredMapbook is optionally implemented by ThinkState Mapbooks that can tailor
// structural output density to a requested MapbookTier ("none", "compact", or "full").
type TieredMapbook interface {
	Mapbook
	GenerateLayersForTier(
		ctx context.Context,
		workspace workbench.WorkspaceFS,
		tier MapbookTier,
	) (map[MapbookLayer]string, error)
}

// GenerateMapbookLayers resolves layers from mb at tier:
//   - MapbookTierNone skips workspace traversal and returns an empty map.
//   - TieredMapbook implementations receive the normalized tier ("compact" or "full").
//   - Standard Mapbook implementations fall back to GenerateLayers.
func GenerateMapbookLayers(
	ctx context.Context,
	mb Mapbook,
	workspace workbench.WorkspaceFS,
	tier MapbookTier,
) (map[MapbookLayer]string, error) {
	if mb == nil {
		return nil, nil
	}
	norm := NormalizeMapbookTier(tier)
	if norm == MapbookTierNone {
		return nil, nil
	}
	if norm == MapbookTierUnspecified {
		norm = MapbookTierFull
	}
	if tiered, ok := mb.(TieredMapbook); ok {
		return tiered.GenerateLayersForTier(ctx, workspace, norm)
	}
	return mb.GenerateLayers(ctx, workspace)
}