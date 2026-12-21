package thinkgraph_test

import (
	"encoding/json"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestNode_IsHiddenAndUnmarshalMutationVariants(t *testing.T) {
	if (thinkgraph.Node{}).IsHidden() || !(thinkgraph.Node{Tombstoned: true}).IsHidden() || !(thinkgraph.Node{Detached: true}).IsHidden() {
		t.Errorf("unexpected Node.IsHidden behavior")
	}

	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "base")
	base := thinkgraph.BaseMutation{TargetID: ev.ID}

	variants := []thinkgraph.Mutator{
		thinkgraph.TombstoneMutation{BaseMutation: thinkgraph.BaseMutation{TargetID: base.TargetID, Type: thinkgraph.MutationTombstone}},
		thinkgraph.DetachMutation{BaseMutation: thinkgraph.BaseMutation{TargetID: base.TargetID, Type: thinkgraph.MutationDetach}, Reason: "excised noise"},
		thinkgraph.RestoreMutation{BaseMutation: thinkgraph.BaseMutation{TargetID: base.TargetID, Type: thinkgraph.MutationRestore}},
		thinkgraph.ContentMutation{BaseMutation: thinkgraph.BaseMutation{TargetID: base.TargetID, Type: thinkgraph.MutationContent}, Content: "edited"},
		thinkgraph.StateMutation{BaseMutation: thinkgraph.BaseMutation{TargetID: base.TargetID, Type: thinkgraph.MutationState}, State: json.RawMessage(`{"ok":true}`)},
		thinkgraph.MetadataMutation{BaseMutation: thinkgraph.BaseMutation{TargetID: base.TargetID, Type: thinkgraph.MutationMetadata}, Metadata: map[string]string{"k": "v"}},
		thinkgraph.TagsMutation{BaseMutation: thinkgraph.BaseMutation{TargetID: base.TargetID, Type: thinkgraph.MutationTags}, Tags: []string{"hittites"}},
	}

	for _, v := range variants {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("failed marshaling %T: %v", v, err)
		}
		got, err := thinkgraph.UnmarshalMutation(raw)
		if err != nil {
			t.Fatalf("UnmarshalMutation failed for %T: %v", v, err)
		}
		if got.EventType() != v.EventType() || got.Target() != v.Target() {
			t.Errorf("mismatched mutation round-trip: got %+v, want %+v", got, v)
		}
	}

	if _, err := thinkgraph.UnmarshalMutation([]byte(`{"type":"unknown_type"}`)); err == nil {
		t.Errorf("expected error for unknown mutation type")
	}
}
