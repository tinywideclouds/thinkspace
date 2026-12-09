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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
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

	// Model echoes a stray wiki:// link; TurnExecutor must rewrite it to https://en.wikipedia.org/...
	// and record both VIRTUAL_WORKBENCH_OK and FETCH_FAILED in url_sources metadata.
	client.responses = []llm.StreamChunk{{
		Text: "See [Hymn No. 6](wiki://en/Hurrian_songs.md#Hurrian_Hymn_No._6) for the Ugarit tablet.",
	}}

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

	respID := uuid.NewV7()
	ui := &teTestUI{}
	_, err := executor.Execute(ctx, address, respID, uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-neon"}, true, &teTestThinkSpace{}, bundle, tools.NewRegistry(), ui, ui, nil)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	nodes, err := wsService.Graph().GetNodes(ctx, address, []string{respID.String()})
	if err != nil || len(nodes) != 1 {
		t.Fatalf("GetNodes failed: %v", err)
	}

	if strings.Contains(nodes[0].Content, "wiki://") || !strings.Contains(nodes[0].Content, "https://en.wikipedia.org/wiki/Hurrian_songs#Hurrian_Hymn_No._6") {
		t.Errorf("expected wiki:// rewritten to canonical Wikipedia URL, got: %q", nodes[0].Content)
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
	if len(savedCitations) != 1 || savedCitations[0].URL != "https://en.wikipedia.org/wiki/Hurrian_songs#Hurrian_Hymn_No._6" {
		t.Errorf("unexpected persisted citations: %+v", savedCitations)
	}
}
