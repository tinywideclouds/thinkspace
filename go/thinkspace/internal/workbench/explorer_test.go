package workbench_test

import (
	"context"
	"errors"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubInspector struct {
	status       workbench.Status
	statusErr    error
	filesByRef   map[string]map[string][]byte
	entriesByRef map[string][]workbench.TreeEntry
}

func (s *stubInspector) InspectWorkbench(ctx context.Context, baseBranch string) (workbench.Status, error) {
	if s.statusErr != nil {
		return workbench.Status{}, s.statusErr
	}
	return s.status, nil
}

func (s *stubInspector) ReadFileAtRef(ctx context.Context, baseBranch string, ref string, filePath string) ([]byte, error) {
	if refFiles, ok := s.filesByRef[ref]; ok {
		if data, exists := refFiles[filePath]; exists {
			return data, nil
		}
	}
	return nil, errors.New("file not found at ref")
}

func (s *stubInspector) ListTreeAtRef(ctx context.Context, baseBranch string, ref string) ([]workbench.TreeEntry, error) {
	return s.entriesByRef[ref], nil
}

type singleHeadVersioner struct {
	workbench.Versioner
	sha         string
	diffsByCand map[string]string
}

func (v *singleHeadVersioner) Head(ctx context.Context) (string, error) {
	return v.sha, nil
}

func (v *singleHeadVersioner) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	if d, ok := v.diffsByCand[baseBranch+":"+candidateID]; ok {
		return d, nil
	}
	return "", errors.New("candidate diff not found")
}

type multiHeadVersioner struct {
	workbench.Versioner
	heads map[string]string
}

func (v *multiHeadVersioner) Heads(ctx context.Context) (map[string]string, error) {
	return v.heads, nil
}

func TestExplorer_StatusAndHeadResolution(t *testing.T) {
	ctx := context.Background()

	t.Run("NilExplorerReturnsSafeDefaults", func(t *testing.T) {
		var nilExp *workbench.Explorer
		st, err := nilExp.Status(ctx, "")
		if err != nil || st.BaseBranch != "main" || st.CurrentRef != "main" {
			t.Errorf("unexpected status from nil Explorer: %+v (err=%v)", st, err)
		}
		if tree, err := nilExp.ListTree(ctx, "main", ""); err != nil || len(tree) != 0 {
			t.Errorf("unexpected tree from nil Explorer: %+v (err=%v)", tree, err)
		}
		if _, err := nilExp.InspectFile(ctx, "main", "", "main.go"); err == nil {
			t.Errorf("expected InspectFile on nil Explorer to fail")
		}
		if _, err := nilExp.ReadCandidateDiff(ctx, "main", "cand-1"); err == nil {
			t.Errorf("expected ReadCandidateDiff on nil Explorer to fail")
		}
	})

	t.Run("SingleHeadVersionerAndDiffNormalization", func(t *testing.T) {
		ver := &singleHeadVersioner{
			sha: "abc1234",
			diffsByCand: map[string]string{
				"develop:cand-99": "diff --git a/src/a.go b/src/a.go",
			},
		}
		exp := workbench.NewExplorer(nil, nil, ver)
		st, err := exp.Status(ctx, "develop")
		if err != nil {
			t.Fatalf("Status failed: %v", err)
		}
		if st.BaseBranch != "develop" || st.Heads["workbench"] != "abc1234" {
			t.Errorf("unexpected single-head status: %+v", st)
		}

		for _, rawRef := range []string{"cand-99", "candidate/cand-99", "proposal-cand-99"} {
			diff, diffErr := exp.ReadCandidateDiff(ctx, "develop", rawRef)
			if diffErr != nil || diff != "diff --git a/src/a.go b/src/a.go" {
				t.Errorf("ReadCandidateDiff(%q) = (%q, %v)", rawRef, diff, diffErr)
			}
		}
	})

	t.Run("MultiHeadVersionerAndInspectorPreview", func(t *testing.T) {
		insp := &stubInspector{
			status: workbench.Status{
				BaseBranch:         "main",
				CurrentRef:         "candidate/cand-42",
				IsPreview:          true,
				PreviewCandidateID: "cand-42",
				ActiveCandidates:   []string{"cand-42"},
			},
		}
		ver := &multiHeadVersioner{
			heads: map[string]string{
				"go-server":    "1111111",
				"angular-view": "2222222",
			},
		}

		exp := workbench.NewExplorer(nil, insp, ver)
		st, err := exp.Status(ctx, "main")
		if err != nil {
			t.Fatalf("Status failed: %v", err)
		}
		if !st.IsPreview || st.PreviewCandidateID != "cand-42" || len(st.Heads) != 2 || st.Heads["go-server"] != "1111111" {
			t.Errorf("unexpected multi-head preview status: %+v", st)
		}
	})
}

func TestExplorer_LiveAndRefInspection(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fs := workbench.New(root)
	if err := fs.WriteFile(ctx, "src/live.go", []byte("package main\n// live\n")); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	insp := &stubInspector{
		status: workbench.Status{
			BaseBranch:         "main",
			CurrentRef:         "candidate/cand-1",
			IsPreview:          true,
			PreviewCandidateID: "cand-1",
		},
		entriesByRef: map[string][]workbench.TreeEntry{
			"proposal-cand-0": {
				{Path: "src", Name: "src", IsDir: true},
				{Path: "src/old.go", Name: "old.go", IsDir: false, SizeBytes: 20},
			},
		},
		filesByRef: map[string]map[string][]byte{
			"proposal-cand-0": {
				"src/old.go": []byte("package main\n// v0\n"),
			},
		},
	}

	exp := workbench.NewExplorer(fs, insp, nil)

	liveTree, err := exp.ListTree(ctx, "main", "")
	if err != nil || len(liveTree) != 2 || liveTree[1].Path != "src/live.go" {
		t.Fatalf("unexpected live tree: %+v (err=%v)", liveTree, err)
	}

	liveFile, err := exp.InspectFile(ctx, "main", "", "src/live.go")
	if err != nil {
		t.Fatalf("InspectFile(live) failed: %v", err)
	}
	if liveFile.Ref != "candidate/cand-1" || liveFile.Language != "go" || liveFile.Content != "package main\n// live\n" {
		t.Errorf("unexpected live FilePreview: %+v", liveFile)
	}

	refTree, err := exp.ListTree(ctx, "main", "proposal-cand-0")
	if err != nil || len(refTree) != 2 || refTree[1].Path != "src/old.go" {
		t.Fatalf("unexpected ref tree: %+v (err=%v)", refTree, err)
	}

	refFile, err := exp.InspectFile(ctx, "main", "proposal-cand-0", "src/old.go")
	if err != nil || refFile.Ref != "proposal-cand-0" || refFile.Content != "package main\n// v0\n" {
		t.Fatalf("unexpected ref FilePreview: %+v (err=%v)", refFile, err)
	}

	if _, err := exp.InspectFile(ctx, "main", "proposal-cand-0", "../escape.txt"); err == nil {
		t.Errorf("expected path traversal to fail on ref-scoped InspectFile")
	}
	if _, err := exp.InspectFile(ctx, "main", "proposal-cand-0", ".git/HEAD"); err == nil {
		t.Errorf("expected .git access to fail on ref-scoped InspectFile")
	}

	fsOnlyExp := workbench.NewExplorer(fs, nil, nil)
	if _, err := fsOnlyExp.ListTree(ctx, "main", "main"); err == nil {
		t.Errorf("expected ListTree with ref and nil Inspector to fail")
	}
	if _, err := fsOnlyExp.InspectFile(ctx, "main", "main", "src/live.go"); err == nil {
		t.Errorf("expected InspectFile with ref and nil Inspector to fail")
	}
}
