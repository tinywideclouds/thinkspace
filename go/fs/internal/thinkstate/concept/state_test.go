package concept_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/concept"
)

func TestConceptState_InterfaceContracts(t *testing.T) {
	cfg := thinkstate.Config{
		Name: "concept",
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{
				Tools: thinkstate.ToolsConfig{
					ProposeChange: thinkstate.ToolProposeChangeConfig{Description: "propose"},
					QueryLens:     thinkstate.ToolQueryLensConfig{Description: "query"},
					CreateDigest:  thinkstate.ToolCreateDigestConfig{Description: "digest"},
				},
			},
		},
	}

	space := concept.New(cfg)

	if space.Config().Name != "concept" {
		t.Errorf("Config() failed to return injected config")
	}
	if space.Verifier() == nil {
		t.Errorf("Verifier() returned nil")
	}
	if space.Mapbook() == nil {
		t.Errorf("Mapbook() returned nil")
	}
	if space.Patcher() == nil {
		t.Errorf("Patcher() returned nil")
	}

}
