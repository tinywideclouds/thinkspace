package text_test

import (
	"strings"
	"testing"

	"github.com/tinywideclouds.com/content/gutenberg/internal/text"
)

func TestStripBoilerplateAndSplitSections_SkipsInlineTOCAndHandlesMixedCaseAndMultiVolume(t *testing.T) {
	prose1 := strings.Repeat("You will rejoice to hear that no disaster has accompanied the commencement of an enterprise. ", 3)
	prose2 := strings.Repeat("I am by birth a Genevese, and my family is one of the most distinguished of that republic. ", 3)
	prose3 := strings.Repeat("It was on a dreary night of November that I beheld the accomplishment of my toils. ", 3)

	raw := "\ufeffThe Project Gutenberg eBook of Frankenstein\r\n" +
		"*** START OF THE PROJECT GUTENBERG EBOOK FRANKENSTEIN ***\r\n\r\n" +
		"Frankenstein;\r\nor, the Modern Prometheus\r\n\r\n" +
		"Contents\r\n\r\n" +
		"Letter 1\r\n" +
		"Chapter 1\r\n" +
		"Chapter 1\r\n\r\n" +
		"Letter 1\r\n\r\n" + prose1 + "\r\n\r\n" +
		"Chapter 1.\r\n\r\n" + prose2 + "\r\n\r\n" +
		"Chapter 1.\r\n\r\n" + prose3 + "\r\n\r\n" +
		"*** END OF THE PROJECT GUTENBERG EBOOK FRANKENSTEIN ***\r\n" +
		"End of Project Gutenberg license boilerplate."

	clean := text.StripBoilerplate(raw)
	if strings.Contains(clean, "license boilerplate") || strings.Contains(clean, "START OF THE PROJECT") {
		t.Fatalf("expected Gutenberg header/footer stripped, got:\n%s", clean)
	}

	secs := text.SplitSections(clean)
	// Expect: frontmatter (title + inline TOC), letter-1, chapter-1, chapter-1-2 (no empty 8-byte TOC stubs!)
	var ids []string
	for _, s := range secs {
		if s.ID != "frontmatter" && s.Bytes < 100 {
			t.Fatalf("inline TOC stub leaked as standalone section: %+v", s)
		}
		ids = append(ids, s.ID)
	}

	wantIDs := []string{"letter-1", "chapter-1", "chapter-1-2"}
	if len(ids) != len(wantIDs) {
		t.Fatalf("section IDs = %v, want %v", ids, wantIDs)
	}
	for i := range wantIDs {
		if ids[i] != wantIDs[i] {
			t.Errorf("section[%d].ID = %q, want %q", i, ids[i], wantIDs[i])
		}
	}
}