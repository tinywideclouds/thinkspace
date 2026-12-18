package fileindex_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tinywideclouds.com/fileindex/pkg/fileindex"
)

func TestServer_RootLifecycleFileObserverAndMountedHTTPHandler(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()

	urPath := filepath.Join(rootDir, "sumerian", "ur-3", "death-of-ur-nammu.md")
	if err := os.MkdirAll(filepath.Dir(urPath), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(urPath, []byte("---\ntitle: \"The Death of Ur-Nammu\"\n---\n# Ur-Nammu\n"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	srv, err := fileindex.New(fileindex.Config{
		InMemoryDB:      true,
		MinSyncInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("fileindex.New failed: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	var roots fileindex.RootManager = srv
	var files fileindex.FileObserver = srv

	if err := roots.RegisterRoot("mesopotamia", os.DirFS(rootDir)); err != nil {
		t.Fatalf("RegisterRoot failed: %v", err)
	}

	// Mount under /api/fileindex/ exactly like ThinkSpace server_main.go
	hostMux := http.NewServeMux()
	hostMux.Handle("/api/fileindex/", http.StripPrefix("/api/fileindex", srv.Handler()))
	httpSrv := httptest.NewServer(hostMux)
	t.Cleanup(httpSrv.Close)

	querySearch := func(q string) []map[string]any {
		t.Helper()
		resp, getErr := http.Get(httpSrv.URL + "/api/fileindex/v1/search?scope=mesopotamia&q=" + q)
		if getErr != nil {
			t.Fatalf("GET search failed: %v", getErr)
		}
		defer resp.Body.Close()
		var body struct {
			Suggestions []map[string]any `json:"suggestions"`
		}
		if decErr := json.NewDecoder(resp.Body).Decode(&body); decErr != nil {
			t.Fatalf("decode failed: %v", decErr)
		}
		return body.Suggestions
	}

	hits := querySearch("death+of+unama")
	if len(hits) != 1 || hits[0]["path"] != "sumerian/ur-3/death-of-ur-nammu.md" {
		t.Fatalf("expected fuzzy match on mounted handler, got %+v", hits)
	}

	// FileObserver write-through hook
	files.UpsertFile("mesopotamia", "akkadian/gilgamesh.md", []byte("---\ntitle: \"Epic of Gilgamesh\"\n---\n"))
	if got := querySearch("gilgames"); len(got) != 1 {
		t.Fatalf("expected UpsertFile to be immediately searchable, got %+v", got)
	}

	// External disk write + CheckRoot notification
	time.Sleep(2 * time.Millisecond)
	extFile := filepath.Join(rootDir, "sumerian", "ur-3", "shulgi.md")
	if err := os.WriteFile(extFile, []byte("---\ntitle: \"Šulgi Hymn A\"\n---\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(shulgi.md) failed: %v", err)
	}
	if err := roots.CheckRoot(ctx, "mesopotamia"); err != nil {
		t.Fatalf("CheckRoot failed: %v", err)
	}
	if got := querySearch("sulgi+hymn"); len(got) != 1 {
		t.Errorf("expected CheckRoot to pick up external shulgi.md, got %+v", got)
	}
}
