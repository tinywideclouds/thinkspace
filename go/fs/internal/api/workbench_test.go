package api_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type wbTestInspector struct {
	status       workbench.Status
	entriesByRef map[string][]workbench.TreeEntry
	filesByRef   map[string]map[string][]byte
}

func (i *wbTestInspector) InspectWorkbench(ctx context.Context, baseBranch string) (workbench.Status, error) {
	st := i.status
	if st.BaseBranch == "" {
		st.BaseBranch = baseBranch
	}
	if st.CurrentRef == "" {
		st.CurrentRef = st.BaseBranch
	}
	return st, nil
}

func (i *wbTestInspector) ListTreeAtRef(ctx context.Context, baseBranch string, ref string) ([]workbench.TreeEntry, error) {
	return i.entriesByRef[ref], nil
}

func (i *wbTestInspector) ReadFileAtRef(ctx context.Context, baseBranch string, ref string, filePath string) ([]byte, error) {
	if m, ok := i.filesByRef[ref]; ok {
		if data, exists := m[filePath]; exists {
			return data, nil
		}
	}
	return nil, os.ErrNotExist
}

type wbTestVersioner struct {
	diffsByCand map[string]string
}

func (v *wbTestVersioner) InitWorkbench(ctx context.Context, baseBranch string) error { return nil }
func (v *wbTestVersioner) Snapshot(ctx context.Context, baseBranch string, message string) (string, error) {
	return "snap-sha", nil
}
func (v *wbTestVersioner) SpawnCandidateSandbox(ctx context.Context, baseBranch string, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (v *wbTestVersioner) PreviewCandidate(ctx context.Context, baseBranch string, candidateID string) error {
	return nil
}
func (v *wbTestVersioner) ReadCandidateDiff(ctx context.Context, baseBranch string, candidateID string) (string, error) {
	if d, ok := v.diffsByCand[candidateID]; ok {
		return d, nil
	}
	return "", errors.New("candidate not found")
}
func (v *wbTestVersioner) Accept(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	return nil
}
func (v *wbTestVersioner) Reject(ctx context.Context, baseBranch string, candidateID string, reason string) error {
	return nil
}

func setupWorkbenchAPI(t *testing.T) (*http.ServeMux, string) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	baseRoot := t.TempDir()
	spaceID := "ws-space"

	wbDir := filepath.Join(baseRoot, spaceID, thinkspace.WorkbenchLocation)
	if err := os.MkdirAll(filepath.Join(wbDir, "src"), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wbDir, "src", "app.go"), []byte("package main\n"), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	insp := &wbTestInspector{
		status: workbench.Status{
			BaseBranch:         "main",
			CurrentRef:         "candidate/cand-10",
			IsPreview:          true,
			PreviewCandidateID: "cand-10",
			Branches:           []string{"main"},
			ActiveCandidates:   []string{"cand-10"},
		},
		entriesByRef: map[string][]workbench.TreeEntry{
			"candidate/cand-10": {
				{Path: "src", Name: "src", IsDir: true},
				{Path: "src/app.go", Name: "app.go", IsDir: false, SizeBytes: 13},
			},
			"proposal-cand-archived": {
				{Path: "src", Name: "src", IsDir: true},
				{Path: "src/archived.go", Name: "archived.go", IsDir: false, SizeBytes: 18},
			},
		},
		filesByRef: map[string]map[string][]byte{
			"candidate/cand-10": {
				"src/app.go": []byte("package main\n// candidate 10\n"),
			},
			"proposal-cand-archived": {
				"src/archived.go": []byte("package main\n// archived\n"),
			},
		},
	}

	ver := &wbTestVersioner{
		diffsByCand: map[string]string{
			"cand-10": strings.Join([]string{
				"diff --git a/src/app.go b/src/app.go",
				"--- a/src/app.go",
				"+++ b/src/app.go",
				"@@ -1,1 +1,2 @@",
				" package main",
				"+// candidate 10",
			}, "\n"),
		},
	}

	manager := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return ver }, nil)
	manager.SetInspectorFactory(func(string) workbench.Inspector { return insp })

	wbAPI := api.NewWorkbenchAPI(manager)
	mux := http.NewServeMux()
	wbAPI.RegisterHandlers(mux)

	return mux, spaceID
}

func TestWorkbenchAPI_StatusTreeFileAndDiff(t *testing.T) {
	mux, spaceID := setupWorkbenchAPI(t)

	statusReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/workbench/status", nil)
	statusRR := httptest.NewRecorder()
	mux.ServeHTTP(statusRR, statusReq)
	if statusRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for status, got %d (%s)", statusRR.Code, statusRR.Body.String())
	}

	var status pb.WorkbenchStatus
	if err := strictProtoUnmarshaler.Unmarshal(statusRR.Body.Bytes(), &status); err != nil {
		t.Fatalf("strict protojson decode status failed: %v", err)
	}
	if !status.IsPreview || status.PreviewCandidateId != "cand-10" || status.CurrentRef != "candidate/cand-10" {
		t.Fatalf("unexpected status payload: %+v", &status)
	}

	treeURL := "/api/spaces/" + spaceID + "/workbench/tree?ref=" + url.QueryEscape("candidate/cand-10")
	treeReq := httptest.NewRequest(http.MethodGet, treeURL, nil)
	treeRR := httptest.NewRecorder()
	mux.ServeHTTP(treeRR, treeReq)
	if treeRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for tree, got %d (%s)", treeRR.Code, treeRR.Body.String())
	}

	var tree pb.WorkbenchTree
	if err := strictProtoUnmarshaler.Unmarshal(treeRR.Body.Bytes(), &tree); err != nil {
		t.Fatalf("strict protojson decode tree failed: %v", err)
	}
	if tree.Ref != "candidate/cand-10" || len(tree.Entries) != 2 || tree.Entries[1].Path != "src/app.go" {
		t.Fatalf("unexpected tree entries: %+v", &tree)
	}

	fileURL := "/api/spaces/" + spaceID + "/workbench/file?ref=" + url.QueryEscape("candidate/cand-10") + "&path=" + url.QueryEscape("src/app.go")
	fileReq := httptest.NewRequest(http.MethodGet, fileURL, nil)
	fileRR := httptest.NewRecorder()
	mux.ServeHTTP(fileRR, fileReq)
	if fileRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for file, got %d (%s)", fileRR.Code, fileRR.Body.String())
	}

	var preview pb.FilePreview
	if err := strictProtoUnmarshaler.Unmarshal(fileRR.Body.Bytes(), &preview); err != nil {
		t.Fatalf("strict protojson decode preview failed: %v", err)
	}
	if preview.Path != "src/app.go" || preview.Ref != "candidate/cand-10" || preview.Language != "go" || preview.Content != "package main\n// candidate 10\n" {
		t.Fatalf("unexpected file preview: %+v", &preview)
	}

	diffURL := "/api/spaces/" + spaceID + "/workbench/diff?candidate_id=" + url.QueryEscape("candidate/cand-10")
	diffReq := httptest.NewRequest(http.MethodGet, diffURL, nil)
	diffRR := httptest.NewRecorder()
	mux.ServeHTTP(diffRR, diffReq)
	if diffRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for diff, got %d (%s)", diffRR.Code, diffRR.Body.String())
	}

	var diffResp pb.CandidateDiffResponse
	if err := strictProtoUnmarshaler.Unmarshal(diffRR.Body.Bytes(), &diffResp); err != nil {
		t.Fatalf("strict protojson decode diff response failed: %v", err)
	}
	if diffResp.BaseBranch != "main" || !strings.Contains(diffResp.Diff, "+// candidate 10") {
		t.Fatalf("unexpected diff response: %+v", &diffResp)
	}
	if len(diffResp.Files) != 1 || diffResp.Files[0].Path != "src/app.go" || diffResp.Files[0].Additions != 1 {
		t.Fatalf("unexpected diff files summary: %+v", diffResp.Files)
	}

	missingDiffReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/workbench/diff", nil)
	missingDiffRR := httptest.NewRecorder()
	mux.ServeHTTP(missingDiffRR, missingDiffReq)
	if missingDiffRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when candidate_id is missing, got %d", missingDiffRR.Code)
	}

	archivedURL := "/api/spaces/" + spaceID + "/workbench/file?ref=" + url.QueryEscape("proposal-cand-archived") + "&path=" + url.QueryEscape("src/archived.go")
	archivedReq := httptest.NewRequest(http.MethodGet, archivedURL, nil)
	archivedRR := httptest.NewRecorder()
	mux.ServeHTTP(archivedRR, archivedReq)
	if archivedRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for archived proposal file, got %d (%s)", archivedRR.Code, archivedRR.Body.String())
	}

	missingPathReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/workbench/file", nil)
	missingPathRR := httptest.NewRecorder()
	mux.ServeHTTP(missingPathRR, missingPathReq)
	if missingPathRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when path is missing, got %d", missingPathRR.Code)
	}

	badSpaceReq := httptest.NewRequest(http.MethodGet, "/api/spaces/..%2Fescape/workbench/status", nil)
	badSpaceRR := httptest.NewRecorder()
	mux.ServeHTTP(badSpaceRR, badSpaceReq)
	if badSpaceRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid space_id, got %d", badSpaceRR.Code)
	}
}
