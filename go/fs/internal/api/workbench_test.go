package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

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

	manager := thinkspace.NewServiceManager(logger, baseRoot, func(string) workbench.Versioner { return nil }, nil)
	manager.SetInspectorFactory(func(string) workbench.Inspector { return insp })

	wbAPI := api.NewWorkbenchAPI(manager)
	mux := http.NewServeMux()
	wbAPI.RegisterHandlers(mux)

	return mux, spaceID
}

func TestWorkbenchAPI_StatusTreeAndFile(t *testing.T) {
	mux, spaceID := setupWorkbenchAPI(t)

	statusReq := httptest.NewRequest(http.MethodGet, "/api/spaces/"+spaceID+"/workbench/status", nil)
	statusRR := httptest.NewRecorder()
	mux.ServeHTTP(statusRR, statusReq)
	if statusRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for status, got %d (%s)", statusRR.Code, statusRR.Body.String())
	}

	var status workbench.Status
	if err := json.NewDecoder(statusRR.Body).Decode(&status); err != nil {
		t.Fatalf("decode status failed: %v", err)
	}
	if !status.IsPreview || status.PreviewCandidateID != "cand-10" || status.CurrentRef != "candidate/cand-10" {
		t.Fatalf("unexpected status payload: %+v", status)
	}

	treeURL := "/api/spaces/" + spaceID + "/workbench/tree?ref=" + url.QueryEscape("candidate/cand-10")
	treeReq := httptest.NewRequest(http.MethodGet, treeURL, nil)
	treeRR := httptest.NewRecorder()
	mux.ServeHTTP(treeRR, treeReq)
	if treeRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for tree, got %d (%s)", treeRR.Code, treeRR.Body.String())
	}

	var tree []workbench.TreeEntry
	if err := json.NewDecoder(treeRR.Body).Decode(&tree); err != nil {
		t.Fatalf("decode tree failed: %v", err)
	}
	if len(tree) != 2 || tree[1].Path != "src/app.go" {
		t.Fatalf("unexpected tree entries: %+v", tree)
	}

	fileURL := "/api/spaces/" + spaceID + "/workbench/file?ref=" + url.QueryEscape("candidate/cand-10") + "&path=" + url.QueryEscape("src/app.go")
	fileReq := httptest.NewRequest(http.MethodGet, fileURL, nil)
	fileRR := httptest.NewRecorder()
	mux.ServeHTTP(fileRR, fileReq)
	if fileRR.Code != http.StatusOK {
		t.Fatalf("expected 200 for file, got %d (%s)", fileRR.Code, fileRR.Body.String())
	}

	var preview workbench.FilePreview
	if err := json.NewDecoder(fileRR.Body).Decode(&preview); err != nil {
		t.Fatalf("decode preview failed: %v", err)
	}
	if preview.Path != "src/app.go" || preview.Ref != "candidate/cand-10" || preview.Language != "go" || preview.Content != "package main\n// candidate 10\n" {
		t.Fatalf("unexpected file preview: %+v", preview)
	}

	// Archived proposal tag remains inspectable after branch cleanup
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

	badSpaceReq := httptest.NewRequest(http.MethodGet, "/api/spaces/../escape/workbench/status", nil)
	badSpaceRR := httptest.NewRecorder()
	mux.ServeHTTP(badSpaceRR, badSpaceReq)
	if badSpaceRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid space_id, got %d", badSpaceRR.Code)
	}
}
