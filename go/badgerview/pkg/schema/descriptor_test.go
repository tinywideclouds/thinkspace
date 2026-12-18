package schema_test

import (
	"testing"

	"github.com/tinywideclouds.com/badgerview/pkg/schema"
)

func TestParseYAML_NormalizesOrdersByLongestPrefixAndParsesSequenceAndGraphFlags(t *testing.T) {
	raw := []byte(`
version: 1
store: "kvstore"
namespaces:
  - prefix: "rec"
    label: "Generic Records"
    priority: 10
  - prefix: "rec:detail:"
    label: "Detail Records"
    segments: ["tenant", "stream", "id"]
    value_encoding: "json"
    priority: 20
  - prefix: "idx:seq"
    is_index: true
    sequence_edge:
      group_segments: 2
      target_prefixes: ["rec:detail"]
      scope_segments: 2
      only_if_unlinked: true
      dashed: true
  - prefix: "meta:checkpoint"
    include_in_graph: false
`)

	desc, err := schema.ParseYAML(raw)
	if err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}
	if desc.Delimiter != ":" || len(desc.Namespaces) != 4 {
		t.Fatalf("unexpected parsed descriptor: %+v", desc)
	}
	if desc.Namespaces[0].Prefix != "meta:checkpoint" || desc.Namespaces[0].GraphEnabled() {
		t.Errorf("expected meta:checkpoint ordered first by length with GraphEnabled()=false, got %+v", desc.Namespaces[0])
	}

	var seqSpec *schema.NamespaceSpec
	for i := range desc.Namespaces {
		if desc.Namespaces[i].Prefix == "idx:seq" {
			seqSpec = &desc.Namespaces[i]
		}
	}
	if seqSpec == nil || seqSpec.SequenceEdge == nil || seqSpec.SequenceEdge.Label != "next" {
		t.Fatalf("expected idx:seq sequence_edge with default 'next' label, got %+v", seqSpec)
	}

	dup := []byte(`
version: 1
namespaces:
  - prefix: "rec:a"
  - prefix: "rec:a:"
`)
	if _, err := schema.ParseYAML(dup); err == nil {
		t.Errorf("expected duplicate prefix error")
	}
}
