package viewhttp_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/internal/engine"
	"github.com/tinywideclouds.com/badgerview/internal/viewhttp"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

func TestHandler_ServesStoresTreeEntriesEntryAndHeuristicGraphWithoutDescriptor(t *testing.T) {
	rawDB, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatalf("badger.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })

	_ = rawDB.Update(func(txn *badger.Txn) error {
		_ = txn.Set([]byte("app:node:n1"), []byte(`{"title":"Root"}`))
		_ = txn.Set([]byte("app:node:n2"), []byte(`{"title":"Child","edges":{"parent_id":"n1"}}`))
		return nil
	})

	reg := engine.NewRegistry(engine.Options{})
	if err := reg.Mount("demo", rawDB, false, schema.Descriptor{}); err != nil {
		t.Fatalf("Mount failed: %v", err)
	}

	srv := httptest.NewServer(viewhttp.NewHandler(reg))
	t.Cleanup(srv.Close)

	storesResp, err := http.Get(srv.URL + "/v1/stores")
	if err != nil || storesResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/stores failed: status=%v err=%v", storesResp, err)
	}
	var storesBody viewhttp.StoresResponse
	_ = json.NewDecoder(storesResp.Body).Decode(&storesBody)
	_ = storesResp.Body.Close()
	if len(storesBody.Stores) != 1 || storesBody.Stores[0].Name != "demo" {
		t.Fatalf("unexpected stores payload: %+v", storesBody)
	}

	entryResp, err := http.Get(srv.URL + "/v1/entry?store=demo&key=app:node:n2")
	if err != nil || entryResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/entry failed: %v", err)
	}
	var entry engine.EntryRecord
	_ = json.NewDecoder(entryResp.Body).Decode(&entry)
	_ = entryResp.Body.Close()
	if entry.Encoding != "json" || len(entry.ExtractedEdges) != 1 {
		t.Errorf("expected heuristic parent_id edge on app:node:n2, got %+v", entry)
	}

	graphResp, err := http.Get(srv.URL + "/v1/graph?store=demo&prefix=app:node:")
	if err != nil || graphResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/graph failed: %v", err)
	}
	var snap engine.GraphSnapshot
	_ = json.NewDecoder(graphResp.Body).Decode(&snap)
	_ = graphResp.Body.Close()
	if len(snap.Nodes) != 2 || len(snap.Edges) != 1 {
		t.Errorf("expected 2 nodes and 1 edge in /v1/graph, got %+v", snap)
	}
}
