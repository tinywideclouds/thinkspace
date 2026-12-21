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
	// GenerateLayers returns a map of layer names to their compiled string representation.
	GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[MapbookLayer]string, error)
}
