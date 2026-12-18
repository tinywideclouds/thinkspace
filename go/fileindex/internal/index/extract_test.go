package index_test

import (
	"slices"
	"testing"

	"github.com/tinywideclouds.com/fileindex/internal/index"
)

func TestExtractMetadata_ParsesYAMLFrontmatterHeadingsCodeSymbolsAndBinaryGuard(t *testing.T) {
	md := []byte(`---
title: "The Death of Ur-Nammu (Ur-Namma A, ETCSL c.2.4.1.1)"
overview: "Royal elegy lamenting Ur-Nammu's journey to the Netherworld."
tags: ["ur-3", "literature", "sumerian"]
---

# The Death of Ur-Nammu

## Susa Recension
Lines preserved at Susa.

## Nippur Tablets
Main Nippur witnesses.
`)

	got := index.ExtractMetadata("sumerian/ur-3/death-of-ur-nammu.md", md)
	if got.IsBinary {
		t.Fatalf("expected non-binary markdown")
	}
	if got.Title != "The Death of Ur-Nammu (Ur-Namma A, ETCSL c.2.4.1.1)" {
		t.Errorf("unexpected Title: %q", got.Title)
	}
	if got.Overview != "Royal elegy lamenting Ur-Nammu's journey to the Netherworld." {
		t.Errorf("unexpected Overview: %q", got.Overview)
	}
	if !slices.Equal(got.Tags, []string{"ur-3", "literature", "sumerian"}) {
		t.Errorf("unexpected Tags: %v", got.Tags)
	}
	if !slices.Contains(got.Headings, "Susa Recension") || !slices.Contains(got.Headings, "Nippur Tablets") {
		t.Errorf("expected H2 headings extracted, got %v", got.Headings)
	}

	goCode := []byte("package session\n\ntype OrphanRecoverer struct {}\nfunc (r *OrphanRecoverer) Find() {}\n")
	codeMeta := index.ExtractMetadata("internal/session/orphan_recovery.go", goCode)
	if codeMeta.Title != "orphan_recovery.go" {
		t.Errorf("expected filename fallback title 'orphan_recovery.go', got %q", codeMeta.Title)
	}
	if !slices.Contains(codeMeta.Headings, "OrphanRecoverer") || !slices.Contains(codeMeta.Headings, "Find") {
		t.Errorf("expected Go type/method symbols extracted, got %v", codeMeta.Headings)
	}

	binMeta := index.ExtractMetadata("assets/tablet.png", []byte{0x89, 'P', 'N', 'G', 0x00, 0x01})
	if !binMeta.IsBinary {
		t.Errorf("expected NUL-containing payload to be flagged IsBinary")
	}
}
