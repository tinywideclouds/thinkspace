package fileutils

import (
	"reflect"
	"strings"
	"testing"
)

func rawLines(content string) []string {
	if content == "" {
		return nil
	}
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// assertBlocksValid checks structural invariants and verifies that every block's
// OldLines and NewLines match the exact slices in oldContent and newContent.
func assertBlocksValid(t *testing.T, oldContent, newContent string, blocks []ChangeBlock) {
	t.Helper()

	oldLines := rawLines(oldContent)
	newLines := rawLines(newContent)

	prevOldEnd := 0
	prevNewEnd := 0

	for i, b := range blocks {
		if b.OldStart < 1 || b.NewStart < 1 {
			t.Fatalf("block %d has non-1-based start: %+v", i, b)
		}
		if b.OldCount < 0 || b.NewCount < 0 {
			t.Fatalf("block %d has negative count: %+v", i, b)
		}
		if b.OldCount == 0 && b.NewCount == 0 {
			t.Fatalf("block %d is a no-op with zero old and new count: %+v", i, b)
		}

		oldStartIdx := b.OldStart - 1
		oldEndIdx := oldStartIdx + b.OldCount
		if oldEndIdx > len(oldLines) {
			t.Fatalf("block %d old range [%d:%d] exceeds old line count %d", i, oldStartIdx, oldEndIdx, len(oldLines))
		}

		newStartIdx := b.NewStart - 1
		newEndIdx := newStartIdx + b.NewCount
		if newEndIdx > len(newLines) {
			t.Fatalf("block %d new range [%d:%d] exceeds new line count %d", i, newStartIdx, newEndIdx, len(newLines))
		}

		if oldStartIdx < prevOldEnd {
			t.Fatalf("block %d overlaps previous old range (start %d < prev end %d)", i, oldStartIdx, prevOldEnd)
		}
		if newStartIdx < prevNewEnd {
			t.Fatalf("block %d overlaps previous new range (start %d < prev end %d)", i, newStartIdx, prevNewEnd)
		}

		expectedOld := oldLines[oldStartIdx:oldEndIdx]
		if len(b.OldLines) > 0 && !reflect.DeepEqual(b.OldLines, expectedOld) {
			t.Fatalf("block %d OldLines mismatch:\n got: %#v\nwant: %#v", i, b.OldLines, expectedOld)
		}

		expectedNew := newLines[newStartIdx:newEndIdx]
		if len(b.NewLines) > 0 && !reflect.DeepEqual(b.NewLines, expectedNew) {
			t.Fatalf("block %d NewLines mismatch:\n got: %#v\nwant: %#v", i, b.NewLines, expectedNew)
		}

		prevOldEnd = oldEndIdx
		prevNewEnd = newEndIdx
	}
}

// applyBlocks reconstructs the new line slice from oldLines and ChangeBlocks.
func applyBlocks(oldLines []string, blocks []ChangeBlock) []string {
	var out []string
	cursor := 0

	for _, b := range blocks {
		startIdx := b.OldStart - 1
		if startIdx > cursor {
			out = append(out, oldLines[cursor:startIdx]...)
		}
		switch b.Kind {
		case ChangeAdded:
			out = append(out, b.NewLines...)
			cursor = startIdx
		case ChangeRemoved:
			cursor = startIdx + b.OldCount
		case ChangeReplaced:
			out = append(out, b.NewLines...)
			cursor = startIdx + b.OldCount
		}
	}

	if cursor < len(oldLines) {
		out = append(out, oldLines[cursor:]...)
	}

	return out
}

func TestComputeLineChanges_ReconstructsTargetLines(t *testing.T) {
	before := strings.Join([]string{
		"import { Injectable, signal } from '@angular/core';",
		"",
		"@Injectable({ providedIn: 'root' })",
		"export class SessionStore {",
		"  readonly activeId = signal<string | null>(null);",
		"",
		"  select(id: string): void {",
		"    this.activeId.set(id);",
		"  }",
		"}",
	}, "\n") + "\n"

	after := strings.Join([]string{
		"import { Injectable, computed, signal } from '@angular/core';",
		"",
		"@Injectable({ providedIn: 'root' })",
		"export class SessionStore {",
		"  readonly activeId = signal<string | null>(null);",
		"  readonly hasActive = computed(() => this.activeId() !== null);",
		"",
		"  select(id: string): void {",
		"    this.activeId.set(id.trim() || null);",
		"  }",
		"",
		"  clear(): void {",
		"    this.activeId.set(null);",
		"  }",
		"}",
	}, "\n") + "\n"

	blocks := ComputeLineChanges(before, after)
	if len(blocks) == 0 {
		t.Fatal("expected non-empty change blocks for refactored store")
	}

	assertBlocksValid(t, before, after, blocks)

	reconstructed := applyBlocks(rawLines(before), blocks)
	wantAfter := rawLines(after)
	if !reflect.DeepEqual(reconstructed, wantAfter) {
		t.Fatalf("reconstructed lines do not match target file:\n got: %#v\nwant: %#v", reconstructed, wantAfter)
	}
}

func TestComputeLineChanges_GoHandlerRefactorAndCRLF(t *testing.T) {
	before := "func handleFile(w http.ResponseWriter, r *http.Request) {\r\n" +
		"\tpath := r.URL.Query().Get(\"path\")\r\n" +
		"\tif path == \"\" {\r\n" +
		"\t\thttp.Error(w, \"missing path\", http.StatusBadRequest)\r\n" +
		"\t\treturn\r\n" +
		"\t}\r\n" +
		"\tw.Write([]byte(\"ok\"))\r\n" +
		"}\r\n"

	after := "func handleFile(w http.ResponseWriter, r *http.Request) {\n" +
		"\tpath := strings.TrimSpace(r.URL.Query().Get(\"path\"))\n" +
		"\tif path == \"\" {\n" +
		"\t\thttp.Error(w, \"missing path\", http.StatusBadRequest)\n" +
		"\t\treturn\n" +
		"\t}\n" +
		"\tw.Header().Set(\"Content-Type\", \"text/plain; charset=utf-8\")\n" +
		"\tw.Write([]byte(\"ok\"))\n" +
		"}\n"

	blocks := ComputeLineChanges(before, after)
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks, got %d: %+v", len(blocks), blocks)
	}

	assertBlocksValid(t, before, after, blocks)

	reconstructed := applyBlocks(rawLines(before), blocks)
	wantAfter := rawLines(after)
	if !reflect.DeepEqual(reconstructed, wantAfter) {
		t.Fatalf("reconstructed Go handler lines mismatch:\n got: %#v\nwant: %#v", reconstructed, wantAfter)
	}
}

func TestComputeLineChanges_GoHandlerRefactor(t *testing.T) {
	before := `func handleFile(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "missing path", http.StatusBadRequest)
		return
	}
	w.Write([]byte("ok"))
}
`

	after := `func handleFile(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		http.Error(w, "missing path", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte("ok"))
}
`

	blocks := ComputeLineChanges(before, after)
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks, got %+v", blocks)
	}
	if blocks[0].NewLines[0] != "\tpath := strings.TrimSpace(r.URL.Query().Get(\"path\"))" {
		t.Fatalf("unexpected trimmed path line: %+v", blocks[0].NewLines)
	}
	if blocks[1].Kind != ChangeAdded || blocks[1].NewStart != 7 {
		t.Fatalf("expected Content-Type header added at line 7, got %+v", blocks[1])
	}
}
