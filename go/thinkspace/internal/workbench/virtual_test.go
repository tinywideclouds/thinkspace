package workbench_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"github.com/tinywideclouds.com/webcache/pkg/content"
)

type stubWebCacheSource struct {
	doc content.Document
	err error
}

func (s *stubWebCacheSource) Scheme() string { return "wiki" }

func (s *stubWebCacheSource) Match(rawURI string) (string, bool) {
	if strings.Contains(rawURI, "wikipedia.org/wiki/") || strings.HasPrefix(rawURI, "wiki://") {
		return "wiki://en/Hurrian_songs.md", true
	}
	return "", false
}

func (s *stubWebCacheSource) Fetch(_ context.Context, _ string, _ content.FetchOptions) (content.Document, error) {
	if s.err != nil {
		return content.Document{}, s.err
	}
	return s.doc, nil
}

func TestWebCacheAdapter_CompactionAndFailureStub(t *testing.T) {
	ctx := context.Background()
	reg := workbench.NewVirtualRegistry()

	src := &stubWebCacheSource{
		doc: content.Document{
			URI:        "wiki://en/Hurrian_songs.md",
			SourceURL:  "https://en.wikipedia.org/wiki/Hurrian_songs",
			RevisionID: "991122",
			License:    "CC BY-SA 4.0",
			Title:      "Hurrian songs",
			Format:     content.FormatMarkdown,
			Sections: []content.Section{
				{ID: "Lead", Heading: "Lead", Level: 0, Body: "Lead summary."},
				{ID: "Notation", Heading: "Notation", Level: 2, Body: strings.Repeat("Interval notation details. ", 50)},
			},
		},
	}

	reg.Add(workbench.NewWebCacheAdapter(src, 120, nil))

	// 1. Over-budget article compacts automatically with Section Directory
	item, matched, err := reg.ReadOrFailureStub(ctx, "wikipedia", "https://en.wikipedia.org/wiki/Hurrian_songs", "Hurrian songs", workbench.VirtualReadOptions{})
	if err != nil || !matched {
		t.Fatalf("ReadOrFailureStub failed: matched=%v err=%v", matched, err)
	}
	if !item.Truncated || item.Status != workbench.VirtualStatusOK || !strings.Contains(item.Content, "Section Directory") {
		t.Errorf("expected compacted VirtualItem with Section Directory, got: %+v", item)
	}

	// 2. Non-matching public URL is ignored (left for Gemini URLContext)
	if _, matchedWeb, _ := reg.ReadOrFailureStub(ctx, "web", "https://go.dev/blog/go1.27", "Go 1.27", workbench.VirtualReadOptions{}); matchedWeb {
		t.Errorf("expected non-wiki web URL not to match wiki provider")
	}

	// 3. Upstream + cache miss returns non-breaking FETCH_FAILED stub
	src.err = errors.New("HTTP 503 Service Unavailable")
	failedItem, matchedFail, err := reg.ReadOrFailureStub(ctx, "wikipedia", "https://en.wikipedia.org/wiki/Hurrian_songs", "Hurrian songs", workbench.VirtualReadOptions{})
	if err != nil || !matchedFail {
		t.Fatalf("expected non-breaking stub without error, got matched=%v err=%v", matchedFail, err)
	}
	if failedItem.Status != workbench.VirtualStatusFetchFailed || !strings.Contains(failedItem.Content, "status: FETCH_FAILED") {
		t.Errorf("unexpected failure stub: %+v", failedItem)
	}
}
