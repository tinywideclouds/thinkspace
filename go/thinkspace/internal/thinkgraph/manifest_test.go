package thinkgraph_test

import (
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestDigestKind_NormalizationAndTombstoneHelpers(t *testing.T) {
	cases := []struct {
		raw       thinkgraph.DigestKind
		wantKind  thinkgraph.DigestKind
		wantAside bool
	}{
		{raw: "", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "main", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "  MAIN ", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "unknown", wantKind: thinkgraph.DigestKindMain, wantAside: false},
		{raw: "aside", wantKind: thinkgraph.DigestKindAside, wantAside: true},
		{raw: "  ASIDE ", wantKind: thinkgraph.DigestKindAside, wantAside: true},
	}

	for _, tc := range cases {
		if got := thinkgraph.NormalizeDigestKind(tc.raw); got != tc.wantKind {
			t.Errorf("NormalizeDigestKind(%q) = %q, want %q", tc.raw, got, tc.wantKind)
		}
		meta := thinkgraph.DigestMeta{ID: uuid.NewV7(), Kind: tc.raw}
		if meta.EffectiveKind() != tc.wantKind || meta.IsAside() != tc.wantAside {
			t.Errorf("DigestMeta{Kind: %q}: EffectiveKind=%q IsAside=%v, want %q/%v",
				tc.raw, meta.EffectiveKind(), meta.IsAside(), tc.wantKind, tc.wantAside)
		}
	}

	if (thinkgraph.DigestMeta{}).IsTombstoned() || !(thinkgraph.DigestMeta{Tombstoned: true}).IsTombstoned() || !(thinkgraph.DigestMeta{Detached: true}).IsTombstoned() {
		t.Errorf("unexpected DigestMeta.IsTombstoned behavior")
	}
	if (thinkgraph.SpaceContext{}).IsTombstoned() || !(thinkgraph.SpaceContext{Tombstoned: true}).IsTombstoned() || !(thinkgraph.SpaceContext{Detached: true}).IsTombstoned() {
		t.Errorf("unexpected SpaceContext.IsTombstoned behavior")
	}
}
