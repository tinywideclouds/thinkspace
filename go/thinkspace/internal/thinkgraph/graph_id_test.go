package thinkgraph_test

import (
	"encoding/json"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
)

func TestGraphID_ParseSubGraphHelpersAndJSONRoundTrip(t *testing.T) {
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
