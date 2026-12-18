package engine

import (
	"encoding/base64"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

func TestResolveJSONPath_TraversesNestedStringifiedAndBase64Objects(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(`{"fork_id":"ev-9"}`))
	root := map[string]any{
		"nested":      map[string]any{"target": "ev-1"},
		"stringified": `{"tip":"ev-2"}`,
		"encoded":     b64,
	}

	if v, ok := resolveJSONPath(root, "nested.target"); !ok || v != "ev-1" {
		t.Fatalf("expected nested.target=ev-1, got %v (ok=%v)", v, ok)
	}
	if v, ok := resolveJSONPath(root, "stringified.tip"); !ok || v != "ev-2" {
		t.Fatalf("expected stringified.tip=ev-2, got %v (ok=%v)", v, ok)
	}
	if v, ok := resolveJSONPath(root, "encoded.fork_id"); !ok || v != "ev-9" {
		t.Fatalf("expected encoded.fork_id=ev-9, got %v (ok=%v)", v, ok)
	}
	if _, ok := resolveJSONPath(root, "encoded.missing"); ok {
		t.Fatalf("expected missing path to return false")
	}
}

func TestRecordDecoder_DecodesJSONTextBinaryEmptyAndProjectsGraphNode(t *testing.T) {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatalf("badger.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	_ = db.Update(func(txn *badger.Txn) error {
		_ = txn.Set([]byte("rec:item:t1:s1:n1"), []byte(`{"type":"prompt","title":"Hello","content":"Body","tags":["a","b"]}`))
		_ = txn.Set([]byte("rec:text:k1"), []byte("plain text"))
		_ = txn.Set([]byte("rec:bin:k1"), []byte{0x01, 0x00, 0x02})
		_ = txn.Set([]byte("rec:empty:k1"), nil)
		return nil
	})

	specs := []schema.NamespaceSpec{
		{
			Prefix:        "rec:item",
			Delimiter:     ":",
			Segments:      []string{"tenant", "stream", "id"},
			KindField:     "type",
			TitleField:    "title",
			SubtitleField: "content",
			TagsField:     "tags",
			Accent:        "indigo",
		},
	}

	decoder := NewRecordDecoder(":", 1024, NewEdgeExtractor(":"))

	err = db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte("rec:item:t1:s1:n1"))
		if err != nil {
			return err
		}
		rec, err := decoder.Decode(txn, specs, item, true)
		if err != nil {
			return err
		}
		if rec.Encoding != "json" || rec.Segments["tenant"] != "t1" || rec.Segments["id"] != "n1" {
			t.Fatalf("unexpected json decode: %+v", rec)
		}
		node := decoder.ProjectGraphNode(rec, &specs[0])
		if node.Kind != "prompt" || node.Title != "Hello" || node.Subtitle != "Body" || len(node.Tags) != 2 {
			t.Fatalf("unexpected projected GraphNode: %+v", node)
		}

		// Deferred decode skips value read
		defRec, err := decoder.Decode(txn, specs, item, false)
		if err != nil || defRec.Encoding != "deferred" {
			t.Fatalf("expected deferred encoding, got %+v (err=%v)", defRec, err)
		}

		textItem, _ := txn.Get([]byte("rec:text:k1"))
		textRec, _ := decoder.Decode(txn, specs, textItem, true)
		if textRec.Encoding != "text" || textRec.ValuePreview != "plain text" {
			t.Fatalf("unexpected text decode: %+v", textRec)
		}

		binItem, _ := txn.Get([]byte("rec:bin:k1"))
		binRec, _ := decoder.Decode(txn, specs, binItem, true)
		if binRec.Encoding != "hex" || binRec.ValuePreview != "010002" {
			t.Fatalf("unexpected binary decode: %+v", binRec)
		}

		emptyItem, _ := txn.Get([]byte("rec:empty:k1"))
		emptyRec, _ := decoder.Decode(txn, specs, emptyItem, true)
		if emptyRec.Encoding != "empty" {
			t.Fatalf("unexpected empty decode: %+v", emptyRec)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("db.View failed: %v", err)
	}
}
