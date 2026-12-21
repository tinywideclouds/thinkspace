package turn_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestTurnExecutor_VirtualWorkbenchAttachesCanonicalCitationsAndFailureStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	executor, wsService, client := setupExecutorTest(t, "intake", "test-virtual-wiki")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-virtual-wiki",
		ProjectID: "intake",
		SubGraph: thinkgraph.SubGraph{
			Name:    "main",
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	failedStub := workbench.FormatFailedVirtualStub(
		"wiki://en/Missing_Page.md",
		"Missing Page",
		"https://en.wikipedia.org/wiki/Missing_Page",
		context.DeadlineExceeded,
	)

	bundle := cognition.ThinkBundle{
		Workbench: []cognition.WorkbenchItem{
			{
				Path:    "wiki://en/Hurrian_songs.md",
				Content: "---\nsource: https://en.wikipedia.org/wiki/Hurrian_songs\ntitle: \"Hurrian songs\"\nrevision_id: \"887766\"\nlicense: CC BY-SA 4.0\n---\n\n# Hurrian songs\n\nDedicated to Nikkal.\n",
			},
			{
				Path:    failedStub.URI,
				Content: failedStub.Content,
			},
		},
	}

	var lastRespID uuid.UUID
	for i := 0; i < 25; i++ {
		client.callIndex = 0
		client.responses = []llm.StreamChunk{{
			Text: "See [Hymn No. 6](wiki://en/Hurrian_songs.md#Hurrian_Hymn_No._6) and [Overview](wiki://en/Hurrian_songs) for the Ugarit tablet.",
		}}

		respID := uuid.NewV7()
		lastRespID = respID
		ui := &teTestUI{}
		_, err := executor.Execute(ctx, address, respID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-neon"}, true, &teTestThinkSpace{}, bundle, tools.NewRegistry(), ui, ui, nil)
		if err != nil {
			t.Fatalf("Execute iteration %d failed: %v", i, err)
		}

		nodes, err := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
		if err != nil || len(nodes) != 1 {
			t.Fatalf("GetNodes failed on iteration %d: %v", i, err)
		}
		gotText := nodes[0].Content
		if strings.Contains(gotText, "wiki://") || strings.Contains(gotText, "Hurrian_songs.md") {
			t.Fatalf("iteration %d leaked wiki:// or trailing .md extension after URI rewrite: %q", i, gotText)
		}
		if !strings.Contains(gotText, "https://en.wikipedia.org/wiki/Hurrian_songs#Hurrian_Hymn_No._6") {
			t.Fatalf("iteration %d missing canonical fragment link: %q", i, gotText)
		}
	}

	nodes, err := wsService.Graph().GetNodes(ctx, address, []string{lastRespID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}

	var savedSources []llm.URLSourceStatus
	if err := json.Unmarshal([]byte(nodes[0].Metadata["url_sources"]), &savedSources); err != nil {
		t.Fatalf("unmarshal url_sources failed: %v", err)
	}
	if len(savedSources) != 2 {
		t.Fatalf("expected 2 url_sources (1 OK + 1 FETCH_FAILED), got %+v", savedSources)
	}
	if savedSources[0].URL != "https://en.wikipedia.org/wiki/Hurrian_songs" || savedSources[0].Status != workbench.VirtualStatusOK {
		t.Errorf("unexpected source[0]: %+v", savedSources[0])
	}
	if savedSources[1].URL != "https://en.wikipedia.org/wiki/Missing_Page" || savedSources[1].Status != workbench.VirtualStatusFetchFailed {
		t.Errorf("expected FETCH_FAILED source attached to response, got %+v", savedSources[1])
	}

	var savedCitations []llm.CitationSpan
	if err := json.Unmarshal([]byte(nodes[0].Metadata["citations"]), &savedCitations); err != nil {
		t.Fatalf("unmarshal citations failed: %v", err)
	}
	if len(savedCitations) != 2 || savedCitations[0].URL != "https://en.wikipedia.org/wiki/Hurrian_songs#Hurrian_Hymn_No._6" {
		t.Errorf("unexpected persisted citations: %+v", savedCitations)
	}
}

func TestTurnExecutor_VirtualURIBoundaryHTMLTitleAndBalancedParenthesesCitations(t *testing.T) {
	ctx := context.Background()
	executor, wsService, client := setupExecutorTest(t, "intake", "test-virtual-boundary")
	address := &thinkgraph.ChatAddress{
		ChatID:    "test-virtual-boundary",
		ProjectID: "intake",
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}

	bundle := cognition.ThinkBundle{
		Workbench: []cognition.WorkbenchItem{
			{
				Path:    "wiki://en/Go.md",
				Content: "<article data-uri=\"wiki://en/Go.md\" data-source=\"https://en.wikipedia.org/wiki/Go_(game)\">\n<h1>Go & Baduk</h1>\n<p>Board game.</p>\n</article>\n",
			},
			{
				Path:    "wiki://en/Golang.md",
				Content: "---\nsource: https://en.wikipedia.org/wiki/Go_(programming_language)\ntitle: \"Go (programming language)\"\n---\nLanguage.\n",
			},
		},
	}
	client.responses = []llm.StreamChunk{{
		Text: "Compare [Board](wiki://en/Go) with [Lang](wiki://en/Golang.md#Concurrency) and unloaded wiki://en/Goblin.md.",
	}}

	respID := uuid.NewV7()
	if _, err := executor.Execute(ctx, address, respID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-neon"}, true, nil, bundle, tools.NewRegistry(), &teTestUI{}, &teTestUI{}, nil); err != nil {
		t.Fatalf("Execute(nil thinkState + virtual boundary) failed: %v", err)
	}

	nodes, err := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}
	wantContent := "Compare [Board](https://en.wikipedia.org/wiki/Go_(game)) with [Lang](https://en.wikipedia.org/wiki/Go_(programming_language)#Concurrency) and unloaded wiki://en/Goblin.md."
	if nodes[0].Content != wantContent {
		t.Errorf("virtual URI boundary rewrite mismatch:\ngot:  %q\nwant: %q", nodes[0].Content, wantContent)
	}

	var savedSources []llm.URLSourceStatus
	if err := json.Unmarshal([]byte(nodes[0].Metadata["url_sources"]), &savedSources); err != nil {
		t.Fatalf("unmarshal url_sources failed: %v", err)
	}
	if len(savedSources) != 2 || savedSources[0].Title != "Go & Baduk" {
		t.Errorf("expected unescaped HTML <h1> title 'Go & Baduk', got %+v", savedSources)
	}

	var savedCitations []llm.CitationSpan
	if err := json.Unmarshal([]byte(nodes[0].Metadata["citations"]), &savedCitations); err != nil {
		t.Fatalf("unmarshal citations failed: %v", err)
	}
	if len(savedCitations) != 2 {
		t.Fatalf("expected 2 citations, got %d: %+v", len(savedCitations), savedCitations)
	}
	if savedCitations[0].URL != "https://en.wikipedia.org/wiki/Go_(game)" ||
		savedCitations[1].URL != "https://en.wikipedia.org/wiki/Go_(programming_language)#Concurrency" {
		t.Errorf("unexpected balanced-parentheses citation URLs: %+v", savedCitations)
	}
}
