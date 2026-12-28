package index_test

import (
	"context"
	"testing"

	"github.com/tinywideclouds.com/fileindex/internal/index"
)

func TestService_RelatedResolvesOutboundLinksBacklinksSiblingsAndTopics(t *testing.T) {
	ctx := context.Background()
	svc := index.NewService(index.Options{})
	t.Cleanup(func() { _ = svc.Close() })

	// 1. Gilgamesh links outbound to Cuneiform and Sumer (Cuneiform is in workbench; Sumer is not yet piped)
	svc.UpsertFile("mesopotamia", "main/references/wiki/en/Epic_of_Gilgamesh.md", []byte(`---
uri: "wiki://en/Epic_of_Gilgamesh.md"
title: "Epic of Gilgamesh"
tokens: 8420
tags: ["mesopotamia", "epic-poetry"]
links:
  - "wiki://en/Cuneiform"
  - "wiki://en/Sumer"
---
# Epic of Gilgamesh

## Standard Babylonian version
Twelve-tablet Akkadian epic.
`))

	// 2. Cuneiform is piped into workbench (matches Gilgamesh's outbound link!)
	svc.UpsertFile("mesopotamia", "main/references/wiki/en/Cuneiform.md", []byte(`---
uri: "wiki://en/Cuneiform.md"
title: "Cuneiform"
tokens: 6100
tags: ["writing-systems"]
---
# Cuneiform

## Decipherment
Rawlinson and Hincks.
`))

	// 3. Flood Myth links *to* Epic_of_Gilgamesh (backlink!)
	svc.UpsertFile("mesopotamia", "main/references/wiki/en/Gilgamesh_flood_myth.md", []byte(`---
uri: "wiki://en/Gilgamesh_flood_myth.md"
title: "Gilgamesh flood myth"
tokens: 3200
links:
  - "wiki://en/Epic_of_Gilgamesh"
---
# Gilgamesh flood myth

## Tablet XI
Utnapishtim's boat.
`))

	// 4. Sibling Gutenberg chapters sharing parent_uri
	svc.UpsertFile("mesopotamia", "main/references/gutenberg/84-frankenstein/letter-1.md", []byte(`---
uri: "gutenberg://84.md#letter-1"
parent_uri: "gutenberg://84.md"
title: "Frankenstein — Letter 1"
tokens: 1400
---
# Frankenstein
## Letter 1
`))
	svc.UpsertFile("mesopotamia", "main/references/gutenberg/84-frankenstein/chapter-1.md", []byte(`---
uri: "gutenberg://84.md#chapter-1"
parent_uri: "gutenberg://84.md"
title: "Frankenstein — Chapter 1"
tokens: 1650
---
# Frankenstein
## Chapter 1
`))

	related, err := svc.Related(ctx, "mesopotamia", "references/wiki/en/Epic_of_Gilgamesh.md", 10)
	if err != nil {
		t.Fatalf("Related failed: %v", err)
	}
	if len(related) != 2 {
		t.Fatalf("expected 2 related workbench files [Cuneiform (outbound), Gilgamesh_flood_myth (backlink)], got %+v", related)
	}
	if related[0].Title != "Cuneiform" || related[0].Relation != index.RelationOutbound || related[0].Tokens != 6100 {
		t.Errorf("expected Cuneiform as top outbound neighbor, got %+v", related[0])
	}
	if related[1].Title != "Gilgamesh flood myth" || related[1].Relation != index.RelationBacklink {
		t.Errorf("expected Gilgamesh flood myth as backlink neighbor, got %+v", related[1])
	}

	siblings, err := svc.Related(ctx, "mesopotamia", "gutenberg://84.md#letter-1", 5)
	if err != nil || len(siblings) != 1 || siblings[0].Relation != index.RelationSibling {
		t.Errorf("expected Chapter 1 as sibling of Letter 1 via parent_uri, got %+v (err=%v)", siblings, err)
	}
}