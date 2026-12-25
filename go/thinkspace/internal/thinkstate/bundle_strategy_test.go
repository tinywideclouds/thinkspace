package thinkstate_test

import (
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func TestBundleStrategy_NormalizationRoleDefaultsAndOverridePrecedence(t *testing.T) {
	cases := []struct {
		raw  thinkstate.BundleStrategy
		want thinkstate.BundleStrategy
	}{
		{"", thinkstate.BundleStrategyUnspecified},
		{" AUTO ", thinkstate.BundleStrategyAuto},
		{"lean", thinkstate.BundleStrategyShort},
		{"SHORT", thinkstate.BundleStrategyShort},
		{"Med", thinkstate.BundleStrategyMedium},
		{"balanced", thinkstate.BundleStrategyMedium},
		{"DEEP", thinkstate.BundleStrategyLong},
		{"long", thinkstate.BundleStrategyLong},
		{"bogus", thinkstate.BundleStrategyUnspecified},
	}
	for _, tc := range cases {
		if got := thinkstate.NormalizeBundleStrategy(tc.raw); got != tc.want {
			t.Errorf("NormalizeBundleStrategy(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	if got := thinkstate.DefaultRoleBundleStrategy("chat", false); got != thinkstate.BundleStrategyMedium {
		t.Errorf("expected default chat strategy 'medium', got %q", got)
	}
	if got := thinkstate.DefaultRoleBundleStrategy("chat", true); got != thinkstate.BundleStrategyShort {
		t.Errorf("expected aside chat strategy 'short', got %q", got)
	}
	if got := thinkstate.DefaultRoleBundleStrategy("manager", false); got != thinkstate.BundleStrategyLong {
		t.Errorf("expected default manager strategy 'long', got %q", got)
	}

	// Turn override "auto" defers to roleConfigured; concrete turn override wins over roleConfigured.
	if got := thinkstate.ResolveEffectiveStrategy("chat", false, thinkstate.BundleStrategyShort, thinkstate.BundleStrategyAuto); got != thinkstate.BundleStrategyShort {
		t.Errorf("expected 'auto' turn override to defer to roleConfigured 'short', got %q", got)
	}
	if got := thinkstate.ResolveEffectiveStrategy("manager", false, thinkstate.BundleStrategyLong, thinkstate.BundleStrategyShort); got != thinkstate.BundleStrategyShort {
		t.Errorf("expected concrete turn override 'short' to win over manager 'long', got %q", got)
	}

	shortSpec := thinkstate.DefaultBundleStrategySpec(thinkstate.BundleStrategyShort)
	if shortSpec.Mapbook != thinkstate.MapbookTierNone ||
		shortSpec.MaxWorkingTurns != 2 ||
		shortSpec.MaxRecalledDigests != 1 ||
		shortSpec.EnrichWorkbench {
		t.Errorf("unexpected short BundleStrategySpec: %+v", shortSpec)
	}

	medSpec := thinkstate.DefaultBundleStrategySpec(thinkstate.BundleStrategyMedium)
	if medSpec.Mapbook != thinkstate.MapbookTierCompact ||
		medSpec.MaxWorkingTurns != 4 ||
		medSpec.LensStability != thinkstate.LensStabilityTailRecalled {
		t.Errorf("unexpected medium BundleStrategySpec: %+v", medSpec)
	}

	longSpec := thinkstate.DefaultBundleStrategySpec(thinkstate.BundleStrategyLong)
	if longSpec.Mapbook != thinkstate.MapbookTierFull ||
		longSpec.MaxWorkingTurns != 0 ||
		longSpec.LensStability != thinkstate.LensStabilityEpochLatched ||
		!longSpec.EnrichWorkbench {
		t.Errorf("unexpected long BundleStrategySpec: %+v", longSpec)
	}

	enrichTrue := true
	merged := shortSpec.WithOverrides(thinkstate.BundleStrategySpec{
		Mapbook:         thinkstate.MapbookTierCompact,
		MaxWorkingTurns: 3,
	}, &enrichTrue)
	if merged.Mapbook != thinkstate.MapbookTierCompact || merged.MaxWorkingTurns != 3 || !merged.EnrichWorkbench {
		t.Errorf("unexpected WithOverrides result: %+v", merged)
	}
}