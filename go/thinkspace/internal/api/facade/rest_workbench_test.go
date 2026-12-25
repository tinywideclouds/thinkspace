package facade_test

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestRESTWorkbenchCodecs_SourceRootsRepoMountsStatusTreeFilePreviewAndDiffs(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	// 1. SourceRoot, SourceRootList, UpdateSourceRootRequest, and legacy RepoMount
	srcRoot := thinkspace.SourceRoot{
		ID:            "ng-ui",
		Name:          "Angular Frontend",
		Runtime:       thinkstate.RuntimeContainer,
		RepoURL:       "https://github.com/org/ng-ui.git",
		DefaultBranch: "main",
		ThinkStates:   []string{"typescript", "angular"},
	}
	rootBytes, err := facade.MarshalRESTSourceRoot(srcRoot)
	if err != nil {
		t.Fatalf("MarshalRESTSourceRoot failed: %v", err)
	}
	var pbRoot pb.SourceRoot
	if err := strict.Unmarshal(rootBytes, &pbRoot); err != nil {
		t.Fatalf("strict SourceRoot unmarshal failed: %v", err)
	}
	gotRoot, err := facade.UnmarshalRESTSourceRoot(rootBytes)
	if err != nil ||
		gotRoot.ID != "ng-ui" ||
		gotRoot.Runtime != thinkstate.RuntimeContainer ||
		!slices.Equal(gotRoot.ThinkStates, []string{"typescript", "angular"}) {
		t.Errorf("unexpected SourceRoot round-trip: %+v (err=%v)", gotRoot, err)
	}

	rootListBytes, err := facade.MarshalRESTSourceRootList([]thinkspace.SourceRoot{{ID: "main"}, srcRoot})
	if err != nil {
		t.Fatalf("MarshalRESTSourceRootList failed: %v", err)
	}
	gotRoots, err := facade.UnmarshalRESTSourceRootList(rootListBytes)
	if err != nil || len(gotRoots) != 2 || gotRoots[0].ID != "main" || gotRoots[1].ID != "ng-ui" {
		t.Errorf("unexpected SourceRootList round-trip: %+v (err=%v)", gotRoots, err)
	}

	newName := "Updated UI Root"
	updRootBytes, err := facade.MarshalRESTUpdateSourceRootRequest(facade.UpdateSourceRootInput{
		Name:               &newName,
		Runtime:            thinkstate.RuntimeLocal,
		ThinkStates:        []string{"typescript"},
		ReplaceThinkStates: true,
	})
	if err != nil {
		t.Fatalf("MarshalRESTUpdateSourceRootRequest failed: %v", err)
	}
	gotUpdRoot, err := facade.UnmarshalRESTUpdateSourceRootRequest(updRootBytes)
	if err != nil || gotUpdRoot.Name == nil || *gotUpdRoot.Name != newName || gotUpdRoot.Runtime != thinkstate.RuntimeLocal || !gotUpdRoot.ReplaceThinkStates {
		t.Errorf("unexpected UpdateSourceRootRequest round-trip: %+v (err=%v)", gotUpdRoot, err)
	}

	mount := workbench.RepoMount{
		Name:          "go-server",
		RepoURL:       "https://github.com/org/go-server.git",
		DefaultBranch: "main",
		ThinkState:    "golang",
	}
	mountBytes, err := facade.MarshalRESTRepoMount(mount)
	if err != nil {
		t.Fatalf("MarshalRESTRepoMount failed: %v", err)
	}
	if strings.Contains(string(mountBytes), "repo_url") {
		t.Errorf("expected camelCase repoUrl, got: %s", string(mountBytes))
	}
	gotMount, err := facade.UnmarshalRESTRepoMount(mountBytes)
	if err != nil || gotMount != mount {
		t.Errorf("unexpected RepoMount round-trip: %+v (err=%v)", gotMount, err)
	}

	listBytes, err := facade.MarshalRESTRepoMountList([]workbench.RepoMount{mount})
	if err != nil {
		t.Fatalf("MarshalRESTRepoMountList failed: %v", err)
	}
	gotList, err := facade.UnmarshalRESTRepoMountList(listBytes)
	if err != nil || len(gotList) != 1 || gotList[0] != mount {
		t.Errorf("unexpected RepoMountList round-trip: %+v (err=%v)", gotList, err)
	}

	// 2. Workbench Status, Tree, FilePreview & CandidateDiff (including explicit SourceRoot)
	wbStatusBytes, err := facade.MarshalRESTWorkbenchStatusForRoot("ng-ui", workbench.Status{
		BaseBranch:         "main",
		CurrentRef:         "candidate/cand-1",
		IsPreview:          true,
		PreviewCandidateID: "cand-1",
		Branches:           []string{"main"},
		ActiveCandidates:   []string{"cand-1"},
		Proposals:          []workbench.ProposalRecord{{CandidateID: "cand-0", Status: "accepted", CommitSHA: "abc", Message: "feat"}},
		Heads:              map[string]string{"ng-ui": "abc123"},
	})
	if err != nil {
		t.Fatalf("MarshalRESTWorkbenchStatusForRoot failed: %v", err)
	}
	var pbWBStatus pb.WorkbenchStatus
	if err := strict.Unmarshal(wbStatusBytes, &pbWBStatus); err != nil ||
		pbWBStatus.SourceRoot != "ng-ui" ||
		!pbWBStatus.IsPreview ||
		len(pbWBStatus.Proposals) != 1 ||
		pbWBStatus.Proposals[0].Status != pb.ProposalStatus_PROPOSAL_STATUS_ACCEPTED {
		t.Fatalf("strict WorkbenchStatus unmarshal failed: %+v (err=%v)", &pbWBStatus, err)
	}

	wbTreeBytes, err := facade.MarshalRESTWorkbenchTreeForRoot("ng-ui", "main", []workbench.TreeEntry{
		{Path: "sumerian/part-1.md", Name: "part-1.md", IsDir: false, SizeBytes: 4096},
	})
	if err != nil {
		t.Fatalf("MarshalRESTWorkbenchTreeForRoot failed: %v", err)
	}
	var pbTree pb.WorkbenchTree
	if err := strict.Unmarshal(wbTreeBytes, &pbTree); err != nil || pbTree.SourceRoot != "ng-ui" || len(pbTree.Entries) != 1 || pbTree.Entries[0].SizeBytes != 4096 {
		t.Fatalf("strict WorkbenchTree unmarshal failed: %+v (err=%v)", &pbTree, err)
	}

	previewBytes, err := facade.MarshalRESTFilePreviewForRoot("ng-ui", workbench.FilePreview{
		Path:      "src/app.ts",
		Ref:       "main",
		Content:   "export class App {}",
		SizeBytes: 19,
		Language:  "typescript",
	})
	if err != nil {
		t.Fatalf("MarshalRESTFilePreviewForRoot failed: %v", err)
	}
	var pbPreview pb.FilePreview
	if err := strict.Unmarshal(previewBytes, &pbPreview); err != nil || pbPreview.SourceRoot != "ng-ui" || pbPreview.Path != "src/app.ts" {
		t.Fatalf("strict FilePreview unmarshal failed: %+v (err=%v)", &pbPreview, err)
	}

	diffBytes, err := facade.MarshalRESTCandidateDiffForRoot("ng-ui", "cand-1", "main", "+line", []workbench.FileChangeRef{
		{Path: "sumerian/part-1.md", OldPath: "draft.md", Status: "renamed", Additions: 10, Deletions: 1},
	})
	if err != nil {
		t.Fatalf("MarshalRESTCandidateDiffForRoot failed: %v", err)
	}
	var pbDiff pb.CandidateDiffResponse
	if err := strict.Unmarshal(diffBytes, &pbDiff); err != nil ||
		pbDiff.SourceRoot != "ng-ui" ||
		len(pbDiff.Files) != 1 ||
		pbDiff.Files[0].OldPath != "draft.md" ||
		pbDiff.Files[0].Status != pb.FileChangeStatus_FILE_CHANGE_STATUS_RENAMED {
		t.Fatalf("strict CandidateDiffResponse unmarshal failed: %+v (err=%v)", &pbDiff, err)
	}
}