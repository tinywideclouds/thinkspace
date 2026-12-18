package badgerview_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/pkg/badgerview"
)

func TestServer_MountWithYAMLFileLeavesCallerDBOpenAndServesNamespaces(t *testing.T) {
	rawDB, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatalf("badger.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })

	yamlPath := filepath.Join(t.TempDir(), "navigator.yaml")
	yamlContent := `
version: 1
store: "thinkgraph"
namespaces:
  - prefix: "node:event"
    label: "Graph Events"
    segments: ["space", "chat", "id"]
`
	if err := os.WriteFile(yamlPath, []byte(yamlContent), 0o644); err != nil {
		t.Fatalf("WriteFile(navigator.yaml) failed: %v", err)
	}

	srv := badgerview.New(badgerview.DefaultConfig())
	if err := srv.MountWithYAMLFile("thinkgraph", rawDB, yamlPath); err != nil {
		t.Fatalf("MountWithYAMLFile failed: %v", err)
	}

	hostMux := http.NewServeMux()
	hostMux.Handle("/api/badger/", http.StripPrefix("/api/badger", srv.Handler()))
	ts := httptest.NewServer(hostMux)
	t.Cleanup(ts.Close)

	resp, err := http.Get(ts.URL + "/api/badger/v1/stores")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/badger/v1/stores failed: status=%v err=%v", resp, err)
	}
	var body struct {
		Stores []struct {
			Name       string           `json:"name"`
			Namespaces []map[string]any `json:"namespaces"`
		} `json:"stores"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	_ = resp.Body.Close()

	if len(body.Stores) != 1 || body.Stores[0].Name != "thinkgraph" || len(body.Stores[0].Namespaces) != 1 {
		t.Fatalf("unexpected /v1/stores payload: %+v", body)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("srv.Close failed: %v", err)
	}
	if rawDB.IsClosed() {
		t.Errorf("expected caller-owned *badger.DB to remain open after badgerview.Server.Close()")
	}
}
