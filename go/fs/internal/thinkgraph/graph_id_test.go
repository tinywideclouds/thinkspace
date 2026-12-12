package thinkgraph_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestGraphID_ParseAndJSONRoundTrip(t *testing.T) {
	for _, prefix := range []thinkgraph.GraphPrefix{
		thinkgraph.PrefixChat,
		thinkgraph.PrefixAside,
		thinkgraph.PrefixFlow,
		thinkgraph.PrefixEpic,
	} {
		id := thinkgraph.NewGraphID(prefix)
		if id.IsZero() {
			t.Fatalf("expected non-zero GraphID for prefix %q", prefix)
		}

		encoded, err := json.Marshal(id)
		if err != nil {
			t.Fatalf("json.Marshal failed: %v", err)
		}

		var decoded thinkgraph.GraphID
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("json.Unmarshal failed: %v", err)
		}
		if decoded != id {
			t.Errorf("expected round-tripped GraphID %s, got %s", id, decoded)
		}
	}

	rawID := uuid.NewV7()
	mainFork := thinkgraph.MainForkSubGraphName(rawID)
	if !strings.HasPrefix(mainFork, "main-") || len(mainFork) != len("main-")+8 {
		t.Errorf("expected canonical main-<8char> name, got %q", mainFork)
	}
	if !thinkgraph.IsMainTrack("main") || !thinkgraph.IsMainTrack(mainFork) || thinkgraph.IsMainTrack("aside-123") {
		t.Errorf("unexpected IsMainTrack classification for %q", mainFork)
	}

	epicName := thinkgraph.EpicSubGraphName(rawID)
	if !thinkgraph.IsEpicSubGraph(epicName) || thinkgraph.IsFlowSubGraph(epicName) || thinkgraph.IsAsideSubGraph(epicName) {
		t.Errorf("unexpected subgraph classification for %q", epicName)
	}
	if thinkgraph.ResolveLogDirName(epicName+"/wp-1") != epicName {
		t.Errorf("expected ResolveLogDirName to normalize epic child path to %q", epicName)
	}

	asideName := thinkgraph.AsideSubGraphName(rawID)
	if !thinkgraph.IsAsideSubGraph(asideName) || thinkgraph.IsFlowSubGraph(asideName) || thinkgraph.IsEpicSubGraph(asideName) {
		t.Errorf("unexpected subgraph classification for aside %q", asideName)
	}
	if !thinkgraph.BranchJoinSplice.SplicesJoinedBranch() ||
		!thinkgraph.BranchJoinMainDigest.SplicesJoinedBranch() ||
		thinkgraph.BranchJoinAsideDigest.SplicesJoinedBranch() {
		t.Errorf("unexpected BranchJoinMode.SplicesJoinedBranch matrix")
	}

	for _, invalid := range []string{"", "no-colon", ":018e6b00-0000-7000-8000-000000000000", "f:not-a-uuid"} {
		if _, parseErr := thinkgraph.ParseGraphID(invalid); parseErr == nil {
			t.Errorf("expected ParseGraphID(%q) to fail, got nil", invalid)
		}
	}
}

func TestContextProjecter_ExcludesBranchAnchorBranchForkAndBranchJoinTopologyNodes(t *testing.T) {
	projecter := thinkgraph.NewContextProjecter()
	catalyst := thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Final question")}
	traj, err := projecter.Build(context.Background(), thinkgraph.ContextRequest{
		Manifest: thinkgraph.NewChatManifest(),
		RecentEvents: []thinkgraph.Node{
			{Event: thinkgraph.NewEvent(thinkgraph.EventPrompt, "Initial prompt")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Branched from main")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventBranchFork, "Forked aside-123")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "Side answer")},
			{Event: thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined aside-123")},
		},
		Catalyst: &catalyst,
	})
	if err != nil {
		t.Fatalf("ContextProjecter.Build failed: %v", err)
	}
	if len(traj.WorkingMemory) != 2 {
		t.Fatalf("expected 2 clean [user, model] working memory turns without topology markers, got %+v", traj.WorkingMemory)
	}
	for _, wm := range traj.WorkingMemory {
		if strings.Contains(wm.Content, "Branched from main") ||
			strings.Contains(wm.Content, "Forked aside-123") ||
			strings.Contains(wm.Content, "Rejoined aside-123") {
			t.Errorf("topology marker leaked into WorkingMemory: %+v", wm)
		}
	}
}

func TestUnmarshalMutation_AllVariantsAndErrors(t *testing.T) {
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
