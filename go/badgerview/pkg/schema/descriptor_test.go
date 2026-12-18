package schema_test

import (
	"testing"

	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

func TestParseYAML_NormalizesOrdersByLongestPrefixAndRejectsDuplicates(t *testing.T) {
	raw := []byte(`
version: 1
store: "thinkgraph"
namespaces:
  - prefix: "node"
    label: "Generic Nodes"
  - prefix: "node:space_context:"
    label: "Space Contexts"
    segments: ["space", "chat", "id"]
    value_encoding: "json"
  - prefix: "idx:lens"
    is_index: true
`)

	desc, err := schema.ParseYAML(raw)
	if err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}
	if desc.Delimiter != ":" || len(desc.Namespaces) != 3 {
		t.Fatalf("unexpected parsed descriptor: %+v", desc)
	}
	if desc.Namespaces[0].Prefix != "node:space_context" {
		t.Errorf("expected longest prefix 'node:space_context' ordered first, got %q", desc.Namespaces[0].Prefix)
	}
	if desc.Namespaces[1].Prefix != "idx:lens" || desc.Namespaces[1].ValueEncoding != schema.EncodingKeyOnly {
		t.Errorf("expected idx:lens to default to key_only encoding, got %+v", desc.Namespaces[1])
	}

	dup := []byte(`
version: 1
namespaces:
  - prefix: "node:event"
  - prefix: "node:event:"
`)
	if _, err := schema.ParseYAML(dup); err == nil {
		t.Errorf("expected duplicate prefix error")
	}
}
