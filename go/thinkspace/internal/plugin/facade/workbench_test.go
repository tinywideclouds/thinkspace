package facade_test

import (
	"reflect"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/plugin/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestWorkbench_RoundTrips(t *testing.T) {
	entries := []workbench.TreeEntry{
		{Path: "src", Name: "src", IsDir: true},
		{Path: "src/main.go", Name: "main.go", IsDir: false, SizeBytes: 42},
	}
	gotEntries := facade.MapTreeEntriesFromProto(facade.MapTreeEntriesToProto(entries))
	if !reflect.DeepEqual(gotEntries, entries) {
		t.Errorf("TreeEntry round-trip mismatch: got %+v, want %+v", gotEntries, entries)
	}

	mount := workbench.RepoMount{
		Name:          "angular-view",
		RepoURL:       "https://github.com/org/angular-view.git",
		DefaultBranch: "main",
		ThinkState:    "typescript",
	}
	gotMount := facade.MapRepoMountFromProto(facade.MapRepoMountToProto(mount))
	if gotMount != mount {
		t.Errorf("RepoMount round-trip mismatch: got %+v, want %+v", gotMount, mount)
	}

	status := workbench.Status{
		BaseBranch:         "main",
		CurrentRef:         "candidate/cand-1",
		IsPreview:          true,
		PreviewCandidateID: "cand-1",
		Branches:           []string{"main"},
		ActiveCandidates:   []string{"cand-1"},
		Proposals: []workbench.ProposalRecord{
			{CandidateID: "cand-1", Status: "in_flight", CommitSHA: "abc123", Message: "feat: init"},
		},
		Heads: map[string]string{"workbench": "abc123"},
	}
	gotStatus := facade.MapWorkbenchStatusFromProto(facade.MapWorkbenchStatusToProto(status))
	if !reflect.DeepEqual(gotStatus, status) {
		t.Errorf("WorkbenchStatus round-trip mismatch:\ngot:  %+v\nwant: %+v", gotStatus, status)
	}
}
