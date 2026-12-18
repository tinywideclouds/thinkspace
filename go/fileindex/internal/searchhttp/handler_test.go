package searchhttp_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/tinywideclouds.com/fileindex/internal/db"
	"github.com/tinywideclouds.com/fileindex/internal/db/badgerstore"
	"github.com/tinywideclouds.com/fileindex/internal/index"
	"github.com/tinywideclouds.com/fileindex/internal/searchhttp"
)

func TestHandler_ServesFuzzySuggestionsAndSyncsExternalDiskChangesOnPostSync(t *testing.T) {
	wbDir := t.TempDir()
	initialPath := filepath.Join(wbDir, "sumerian", "ur-3", "death-of-ur-nammu.md")
	if err := os.MkdirAll(filepath.Dir(initialPath), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(initialPath, []byte("---\ntitle: \"The Death of Ur-Nammu\"\noverview: \"Elegy of Ur-Nammu.\"\ntags: [\"ur-3\"]\n---\n# The Death of Ur-Nammu\n"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	bStore, err := badgerstore.OpenInMemory()
	if err != nil {
		t.Fatalf("OpenInMemory failed: %v", err)
	}
	svc := index.NewService(index.Options{Store: bStore})
	t.Cleanup(func() { _ = svc.Close() })

	if err := svc.RegisterScope("mesopotamia", os.DirFS(wbDir)); err != nil {
		t.Fatalf("RegisterScope failed: %v", err)
	}

	srv := httptest.NewServer(searchhttp.NewHandler(svc))
	t.Cleanup(srv.Close)

	preflightReq, _ := http.NewRequest(http.MethodOptions, srv.URL+"/v1/search", nil)
	preResp, err := http.DefaultClient.Do(preflightReq)
	if err != nil {
		t.Fatalf("OPTIONS preflight failed: %v", err)
	}
	_ = preResp.Body.Close()
	if preResp.StatusCode != http.StatusNoContent || preResp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("unexpected OPTIONS response: status=%d cors=%q", preResp.StatusCode, preResp.Header.Get("Access-Control-Allow-Origin"))
	}

	resp, err := http.Get(srv.URL + "/v1/search?scope=mesopotamia&q=death+of+unama&limit=5")
	if err != nil {
		t.Fatalf("GET /v1/search failed: %v", err)
	}
	defer resp.Body.Close()

	var decoded searchhttp.SearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		t.Fatalf("decode SearchResponse failed: %v", err)
	}
	if len(decoded.Suggestions) != 1 || decoded.Suggestions[0].Path != "sumerian/ur-3/death-of-ur-nammu.md" {
		t.Fatalf("unexpected SearchResponse: %+v", decoded)
	}

	extPath := filepath.Join(wbDir, "sumerian", "ur-3", "curse-of-agade.md")
	if err := os.WriteFile(extPath, []byte("---\ntitle: \"The Curse of Agade\"\n---\n# Agade\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(curse-of-agade.md) failed: %v", err)
	}

	syncResp, err := http.Post(srv.URL+"/v1/sync?scope=mesopotamia", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /v1/sync failed: %v", err)
	}
	defer syncResp.Body.Close()

	var stats db.SyncStats
	if err := json.NewDecoder(syncResp.Body).Decode(&stats); err != nil {
		t.Fatalf("decode SyncStats failed: %v", err)
	}
	if stats.Added != 1 {
		t.Errorf("expected SyncStats.Added=1 after external write, got %+v", stats)
	}

	agadeResp, err := http.Get(srv.URL + "/v1/search?scope=mesopotamia&q=curse+of+akkad&limit=5")
	if err != nil {
		t.Fatalf("GET /v1/search(agade) failed: %v", err)
	}
	defer agadeResp.Body.Close()
	var agadeDecoded searchhttp.SearchResponse
	_ = json.NewDecoder(agadeResp.Body).Decode(&agadeDecoded)
	if len(agadeDecoded.Suggestions) == 0 || agadeDecoded.Suggestions[0].Path != "sumerian/ur-3/curse-of-agade.md" {
		t.Errorf("expected Curse of Agade indexed after POST /v1/sync, got %+v", agadeDecoded)
	}
}
