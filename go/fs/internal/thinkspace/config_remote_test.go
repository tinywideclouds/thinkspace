package thinkspace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestImagePolicy_OmittedWhenLocalAndNormalizedOnPersist(t *testing.T) {
	baseRoot := t.TempDir()
	mgr := thinkspace.NewServiceManager(nil, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	spaceID := "local-space"

	// 1. Default unset ImagePolicy stays "" in struct, resolves to PullAlways via EffectiveImagePolicy(),
	// and is omitted from settings.json on purely local spaces.
	initial, err := mgr.GetSpaceSettings(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceSettings failed: %v", err)
	}
	if initial.ImagePolicy != thinkspace.ImagePolicyUnspecified {
		t.Errorf("expected unset ImagePolicy '', got %q", initial.ImagePolicy)
	}
	if initial.EffectiveImagePolicy() != thinkspace.PullAlways {
		t.Errorf("expected EffectiveImagePolicy() to default to %q, got %q", thinkspace.PullAlways, initial.EffectiveImagePolicy())
	}

	if err := mgr.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.AllowAgenticEpic = true
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings failed: %v", err)
	}
	rawJSON, err := os.ReadFile(filepath.Join(baseRoot, spaceID, "settings.json"))
	if err != nil {
		t.Fatalf("ReadFile(settings.json) failed: %v", err)
	}
	if strings.Contains(string(rawJSON), "image_policy") {
		t.Errorf("expected image_policy to be omitted from local settings.json, got:\n%s", string(rawJSON))
	}

	// 2. Explicit policy normalizes casing and persists cleanly.
	if err := mgr.UpdateSpaceSettings(spaceID, func(s *thinkspace.SpaceSettings) {
		s.ImagePolicy = "  ON_APPROVE "
	}); err != nil {
		t.Fatalf("UpdateSpaceSettings(ON_APPROVE) failed: %v", err)
	}
	updated, err := mgr.GetSpaceSettings(spaceID)
	if err != nil {
		t.Fatalf("GetSpaceSettings failed: %v", err)
	}
	if updated.ImagePolicy != thinkspace.PullOnApprove || updated.EffectiveImagePolicy() != thinkspace.PullOnApprove {
		t.Errorf("expected normalized %q, got %q", thinkspace.PullOnApprove, updated.ImagePolicy)
	}
}
