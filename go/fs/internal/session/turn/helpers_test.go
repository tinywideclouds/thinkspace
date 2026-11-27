package turn

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubHelperSink struct {
	chunks []thinkspace.NodeChunk
	nodes  []thinkgraph.Node
	ch     chan thinkspace.NodeChunk
}

func (s *stubHelperSink) OnTextChunk(chunk thinkspace.NodeChunk) {
	s.chunks = append(s.chunks, chunk)
}

func (s *stubHelperSink) StreamGraphEvent(_ *thinkgraph.ChatAddress, node thinkgraph.Node) {
	s.nodes = append(s.nodes, node)
}

func (s *stubHelperSink) GetChunkChannel() chan<- thinkspace.NodeChunk {
	return s.ch
}

func TestBuildCandidateReviewOptions_EnrichesFromRecordsAndDiffs(t *testing.T) {
	candidates := []flows.Candidate{
		{
			ID:      "candidate/chat-1-flow-1-synthesis",
			AgentID: "synthesis",
			Passed:  false,
			Trace:   "[VERIFY] go test ./...: FAILED",
		},
		{
			ID:      "chat-1-flow-1-agent-1",
			AgentID: "agent-1",
			Passed:  true,
			Diff: strings.Join([]string{
				"diff --git a/src/math.go b/src/math.go",
				"new file mode 100644",
				"--- /dev/null",
				"+++ b/src/math.go",
				"@@ -0,0 +1,2 @@",
				"+package math",
				"+func Add(a, b int) int { return a + b }",
			}, "\n"),
		},
	}

	records := []flows.AgentRecord{
		{
			AgentID:           "synthesis",
			CandidateID:       "chat-1-flow-1-synthesis",
			Passed:            false,
			VerificationTrace: "fallback trace",
			Files: []workbench.FileChangeRef{
				{Path: "src/merged.go", Status: "modified", Additions: 8, Deletions: 2},
			},
		},
	}

	opts := buildCandidateReviewOptions(candidates, records)
	if len(opts) != 2 {
		t.Fatalf("expected 2 roster options, got %d", len(opts))
	}

	if opts[0].CandidateID != "chat-1-flow-1-synthesis" ||
		!opts[0].IsSynthesis ||
		opts[0].Passed ||
		opts[0].VerificationTrace != "[VERIFY] go test ./...: FAILED" ||
		len(opts[0].Files) != 1 ||
		opts[0].Files[0].Path != "src/merged.go" {
		t.Errorf("unexpected synthesis roster option: %+v", opts[0])
	}

	if opts[1].CandidateID != "chat-1-flow-1-agent-1" ||
		opts[1].IsSynthesis ||
		!opts[1].Passed ||
		len(opts[1].Files) != 1 ||
		opts[1].Files[0].Path != "src/math.go" {
		t.Errorf("expected diff-summarized file pointer on worker option, got %+v", opts[1])
	}

	if got := buildCandidateReviewOptions(nil, nil); got != nil {
		t.Errorf("expected nil for empty candidates, got %+v", got)
	}
}

func TestLeanAgentRecords_StripsHeavyPayloadsAndClonesFiles(t *testing.T) {
	if leanAgentRecords(nil) != nil {
		t.Fatalf("expected nil input to return nil")
	}

	origFiles := []workbench.FileChangeRef{
		{Path: "src/server.go", Status: "modified", Additions: 5, Deletions: 1},
	}
	records := []flows.AgentRecord{
		{
			AgentID:           "agent-1",
			CandidateID:       "cand-1",
			Passed:            true,
			Instruction:       "Build server",
			RawPayload:        `{"thought":"huge raw output"}`,
			StateDelta:        "diff --git a/src/server.go b/src/server.go\n+huge diff",
			VerificationTrace: "ok",
			BaseRef:           "main",
			TargetRef:         "candidate/cand-1",
			Files:             origFiles,
		},
	}

	lean := leanAgentRecords(records)
	if len(lean) != 1 {
		t.Fatalf("expected 1 lean record, got %d", len(lean))
	}
	if lean[0].RawPayload != "" || lean[0].StateDelta != "" {
		t.Errorf("expected RawPayload and StateDelta to be stripped, got %+v", lean[0])
	}
	if lean[0].TargetRef != "candidate/cand-1" || len(lean[0].Files) != 1 {
		t.Errorf("expected VCS pointers preserved, got %+v", lean[0])
	}

	// Mutating original slice must not mutate cloned Files slice
	origFiles[0].Path = "mutated.go"
	if lean[0].Files[0].Path != "src/server.go" {
		t.Errorf("expected Files slice to be defensively cloned")
	}
}

func TestResolveEffectiveRegistry_OverlaysChatConfig(t *testing.T) {
	base, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	root := t.TempDir()
	svc := thinkspace.NewService(nil, nil, root, nil)
	addr := &thinkgraph.ChatAddress{ProjectID: "space-a", ChatID: "chat-1"}

	chatCfgDir := filepath.Join(root, "space-a", "chats", "chat-1", "configs")
	if err := os.MkdirAll(chatCfgDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	overrideYAML := `golang:
  version: 1
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  system_prompt: "Helper test override."
`
	if err := os.WriteFile(filepath.Join(chatCfgDir, "golang.yaml"), []byte(overrideYAML), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	resolved := resolveEffectiveRegistry(base, svc, addr)
	cfg, ok := resolved.GetConfig("golang")
	if !ok || cfg.SystemPrompt != "Helper test override." {
		t.Errorf("expected chat-scoped override prompt, got %+v", cfg)
	}

	if resolveEffectiveRegistry(base, nil, addr) != base {
		t.Errorf("expected nil service to return base registry unchanged")
	}
}

func TestStreamMultiplexer_BuffersAndConditionallyStreams(t *testing.T) {
	ch := make(chan thinkspace.NodeChunk, 1)
	sink := &stubHelperSink{ch: ch}
	nodeID := uuid.NewV7()

	silentMux := &streamMultiplexer{sink: sink, streamTextChunks: false}
	silentMux.OnTextChunk(thinkspace.NodeChunk{NodeID: nodeID, Text: "patch-json"})
	silentMux.StreamGraphEvent(&thinkgraph.ChatAddress{}, thinkgraph.Node{Event: thinkgraph.NewEvent(thinkgraph.EventModel, "node")})

	if silentMux.buffer.String() != "patch-json" {
		t.Errorf("expected buffer 'patch-json', got %q", silentMux.buffer.String())
	}
	if len(sink.chunks) != 0 {
		t.Errorf("expected silent multiplexer not to forward text chunks, got %d", len(sink.chunks))
	}
	if len(sink.nodes) != 1 {
		t.Errorf("expected graph event to still forward, got %d", len(sink.nodes))
	}
	if silentMux.GetChunkChannel() != ch {
		t.Errorf("expected GetChunkChannel to delegate to underlying sink")
	}

	liveMux := &streamMultiplexer{sink: sink, streamTextChunks: true}
	liveMux.OnTextChunk(thinkspace.NodeChunk{NodeID: nodeID, Text: "visible"})
	if len(sink.chunks) != 1 || sink.chunks[0].Text != "visible" {
		t.Errorf("expected live multiplexer to forward text chunk, got %+v", sink.chunks)
	}
}
