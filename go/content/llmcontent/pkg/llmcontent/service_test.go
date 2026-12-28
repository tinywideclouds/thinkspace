package llmcontent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/content/gutenberg/pkg/gutenberg"
	"github.com/tinywideclouds.com/content/llmcontent/pkg/llmcontent"
)

func TestService_SearchAsyncInspectBudgetGuardSectionReadAndHTTPMount(t *testing.T) {
	ctx := context.Background()

	letter1Prose := strings.Repeat("You will rejoice to hear that no disaster has accompanied the commencement of an enterprise. ", 12)
	chapter1Prose := strings.Repeat("I am by birth a Genevese, and my family is one of the most distinguished of that republic. ", 12)

	bookText := strings.Join([]string{
		"*** START OF THE PROJECT GUTENBERG EBOOK FRANKENSTEIN ***",
		"Contents",
		"",
		"Letter 1",
		"Chapter 1",
		"",
		"Letter 1",
		"",
		letter1Prose,
		"",
		"Chapter 1",
		"",
		chapter1Prose,
		"*** END OF THE PROJECT GUTENBERG EBOOK FRANKENSTEIN ***",
	}, "\n")

	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/84/pg84.txt" {
			_, _ = w.Write([]byte(bookText))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(mirrorSrv.Close)

	svc, err := llmcontent.New(llmcontent.Config{
		BaseDir:       t.TempDir(),
		InMemoryDB:    true,
		SoftMaxTokens: 200, // Force book (~550 tokens) to trigger Oversized=true
		GutenbergMirrors: []gutenberg.Mirror{
			gutenberg.NewFlatCacheMirror("test-mirror", mirrorSrv.URL),
		},
	})
	if err != nil {
		t.Fatalf("llmcontent.New failed: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	_, err = svc.Gutenberg().ImportCSV(ctx, strings.NewReader(
		"Text#,Type,Issued,Title,Language,Authors,Subjects,LoCC,Bookshelves\n"+
			`84,Text,1993-10-01,"Frankenstein; Or, The Modern Prometheus",en,"Shelley, Mary Wollstonecraft, 1797-1851","Gothic",PR,"Fiction"`+"\n",
	))
	if err != nil {
		t.Fatalf("ImportCSV failed: %v", err)
	}

	// Mount HTTP handler at /api/content/ just like ThinkSpace server_main.go
	hostMux := http.NewServeMux()
	hostMux.Handle("/api/content/", http.StripPrefix("/api/content", svc.Handler()))
	httpSrv := httptest.NewServer(hostMux)
	t.Cleanup(httpSrv.Close)

	// 1. Phase 1: `!g franken` autocomplete search
	searchResp, err := http.Get(httpSrv.URL + "/api/content/v1/search?source=gutenberg&q=franken&lang=en")
	if err != nil {
		t.Fatalf("GET search failed: %v", err)
	}
	defer searchResp.Body.Close()
	var sr llmcontent.SearchResponse
	if err := json.NewDecoder(searchResp.Body).Decode(&sr); err != nil {
		t.Fatalf("decode SearchResponse failed: %v", err)
	}
	if len(sr.Suggestions) != 1 || sr.Suggestions[0].URI != "gutenberg://84" {
		t.Fatalf("unexpected search suggestions: %+v", sr.Suggestions)
	}

	// 2. Phase 2: Async chip inspect flags Oversized=true and returns real deduplicated sections
	inspResp, err := http.Get(httpSrv.URL + "/api/content/v1/inspect?uri=" + url.QueryEscape("gutenberg://84"))
	if err != nil {
		t.Fatalf("GET inspect failed: %v", err)
	}
	defer inspResp.Body.Close()
	var insp llmcontent.Inspection
	if err := json.NewDecoder(inspResp.Body).Decode(&insp); err != nil {
		t.Fatalf("decode Inspection failed: %v", err)
	}
	if !insp.Oversized || insp.Warning == "" {
		t.Fatalf("expected Oversized=true with warning, got %+v", insp)
	}
	var secIDs []string
	for _, s := range insp.Sections {
		secIDs = append(secIDs, s.ID)
	}
	if len(secIDs) != 2 || secIDs[0] != "letter-1" || secIDs[1] != "chapter-1" {
		t.Fatalf("expected deduplicated sections [letter-1, chapter-1], got %v", secIDs)
	}

	// 3. Un-confirmed read of oversized `gutenberg://84` safely degrades to Table of Contents
	unconfirmedDoc, err := svc.ReadForContext(ctx, "gutenberg://84")
	if err != nil {
		t.Fatalf("ReadForContext(unconfirmed) failed: %v", err)
	}
	if !unconfirmedDoc.Truncated || !strings.Contains(unconfirmedDoc.Content, "Context Budget Guard") || !strings.Contains(unconfirmedDoc.Content, "gutenberg://84.md#letter-1") {
		t.Errorf("expected Context Budget Guard TOC on un-confirmed oversized read, got:\n%s", unconfirmedDoc.Content)
	}

	// 4. Choosing a section (`gutenberg://84.md#letter-1`) delivers Letter 1 cleanly
	letterDoc, err := svc.ReadForContext(ctx, "gutenberg://84.md#letter-1")
	if err != nil {
		t.Fatalf("ReadForContext(#letter-1) failed: %v", err)
	}
	if letterDoc.Truncated || !strings.Contains(letterDoc.Content, "commencement of an enterprise") || strings.Contains(letterDoc.Content, "Genevese") {
		t.Errorf("expected isolated Letter 1 text, got:\n%s", letterDoc.Content)
	}

	// 5. Explicit `#full` confirmation delivers the complete work
	fullDoc, err := svc.ReadForContext(ctx, "gutenberg://84.md#full")
	if err != nil {
		t.Fatalf("ReadForContext(#full) failed: %v", err)
	}
	if fullDoc.Truncated || !strings.Contains(fullDoc.Content, "commencement of an enterprise") || !strings.Contains(fullDoc.Content, "Genevese") {
		t.Errorf("expected full text when #full is explicitly confirmed, got:\n%s", fullDoc.Content)
	}
}