package workbench

import (
	"reflect"
	"testing"

	domainwb "github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestProtoMappers_RoundTrips(t *testing.T) {
	entries := []domainwb.TreeEntry{
		{Path: "src", Name: "src", IsDir: true},
		{Path: "src/main.go", Name: "main.go", IsDir: false, SizeBytes: 42},
	}
	gotEntries := mapTreeEntriesFromProto(mapTreeEntriesToProto(entries))
	if !reflect.DeepEqual(gotEntries, entries) {
		t.Errorf("TreeEntry round-trip mismatch: got %+v, want %+v", gotEntries, entries)
	}

	mount := domainwb.RepoMount{
		Name:          "angular-view",
		RepoURL:       "https://github.com/org/angular-view.git",
		DefaultBranch: "main",
		ThinkState:    "typescript",
	}
	gotMount := mapRepoMountFromProto(mapRepoMountToProto(mount))
	if gotMount != mount {
		t.Errorf("RepoMount round-trip mismatch: got %+v, want %+v", gotMount, mount)
	}

	st := domainwb.Status{
		BaseBranch:         "main",
		CurrentRef:         "candidate/cand-1",
		IsPreview:          true,
		PreviewCandidateID: "cand-1",
		Branches:           []string{"main"},
		ActiveCandidates:   []string{"cand-1"},
		Proposals: []domainwb.ProposalRecord{
			{CandidateID: "cand-1", Status: "in_flight", CommitSHA: "abc123", Message: "feat: init"},
		},
		Heads: map[string]string{"workbench": "abc123"},
	}
	gotStatus := mapWorkbenchStatusFromProto(mapWorkbenchStatusToProto(st))
	if !reflect.DeepEqual(gotStatus, st) {
		t.Errorf("WorkbenchStatus round-trip mismatch:\ngot:  %+v\nwant: %+v", gotStatus, st)
	}
}