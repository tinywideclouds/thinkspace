package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/signals"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/turn"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate/generic"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type tearDownTrackingSandbox struct {
	*recordingCandidateSandbox
	tornDown bool
}

func (s *tearDownTrackingSandbox) TearDown(_ context.Context) error {
	s.tornDown = true
	return nil
}

type twoAttemptVerifySpace struct {
	cfg     thinkstate.Config
	patcher workbench.Patcher
	calls   int
}

func (s *twoAttemptVerifySpace) Config() thinkstate.Config     { return s.cfg }
func (s *twoAttemptVerifySpace) Mapbook() thinkstate.Mapbook   { return nil }
func (s *twoAttemptVerifySpace) Patcher() workbench.Patcher    { return s.patcher }
func (s *twoAttemptVerifySpace) Verifier() thinkstate.Verifier { return s }
func (s *twoAttemptVerifySpace) Verify(context.Context, workbench.CommandRunner) error {
	s.calls++
	if s.calls == 1 {
		return errors.New("attempt 1 test failed")
	}
	return nil
}
func (s *twoAttemptVerifySpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *twoAttemptVerifySpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

func TestTurnAudit_KeepPrebuiltSandboxAndRetryRefreshesWorkbench(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("NewBadgerGraph failed: %v", err)
	}
	defer graphDB.Close()

	svcManager := thinkspace.NewServiceManager(logger, workspaceRoot, func(string) workbench.Versioner {
		return &srMockChatEngine{}
	}, graphDB)
	service := svcManager.GetService("golang")

	chatAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-audit-turn",
		ProjectID: "golang",
		SubGraph:  thinkgraph.SubGraph{Name: "main", GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat)},
	}
	_ = service.InitializeChat(ctx, chatAddr)

	flowID := uuid.NewV7()
	flowAddr := &thinkgraph.ChatAddress{
		ChatID:    "chat-audit-turn",
		ProjectID: "golang",
		SubGraph:  thinkgraph.SubGraph{Name: "flow-" + flowID.String(), GraphID: thinkgraph.GraphID{Prefix: thinkgraph.PrefixFlow, UUID: flowID}},
	}

	prebuilt := &tearDownTrackingSandbox{
		recordingCandidateSandbox: newRecordingCandidateSandbox(t.TempDir()),
	}
	_ = prebuilt.WriteFile(ctx, "docs/spec.md", []byte("Line v0\n"))

	client := &modelCapturingClient{
		responses: []llm.StreamChunk{
			{Text: "### docs/spec.md\n<<<< SEARCH\nLine v0\n====\nLine v1\n>>>> REPLACE"},
			{Text: "### docs/spec.md\n<<<< SEARCH\nLine v1\n====\nLine v2\n>>>> REPLACE"},
		},
	}

	cfg := thinkstate.Config{Name: "concept"}
	cfg.ApplyDefaults()
	space := &twoAttemptVerifySpace{
		cfg:     cfg,
		patcher: generic.NewSearchReplacePatcher(""),
	}

	turnExec := turn.NewTurnExecutor(logger, client, service)
	runner := turn.NewSubAgentRunner(logger, service, turnExec, nil, nil)

	res := runner.Run(ctx, turn.SubAgentRunRequest{
		ChatSession:          chatAddr,
		FlowAddress:          flowAddr,
		Space:                space,
		PrebuiltSandbox:      prebuilt,
		KeepPrebuiltSandbox:  true,
		DeferResolutionEvent: true,
		FlowContext:          flows.FlowContext{FlowID: "flow-" + flowID.String(), SpaceID: "golang"},
		Task: flows.SubAgentTask{
			AgentID:     "agent-1",
			Instruction: "Update spec",
			TargetFiles: []string{"docs/spec.md"},
			RetryPrompt: "Fix: {{.ErrorTrace}}",
		},
		AgentIndex:   1,
		ParentNodeID: uuid.NewV7(),
	})

	if res.Err != nil || !res.Passed {
		t.Fatalf("expected retry against refreshed sandbox Workbench to pass, err=%v passed=%v trace=%q", res.Err, res.Passed, res.Trace)
	}
	if prebuilt.tornDown {
		t.Errorf("expected SubAgentRunner NOT to tear down PrebuiltSandbox when KeepPrebuiltSandbox=true")
	}
	if got := string(prebuilt.files["docs/spec.md"]); !strings.Contains(got, "Line v2") {
		t.Errorf("expected docs/spec.md updated to Line v2 on Attempt 2, got %q", got)
	}
}

func TestTurnAudit_VirtualURIBoundaryHTMLTitleParallelOverlapAndNilGuards(t *testing.T) {
	ctx := context.Background()

	nilClientExec := turn.NewTurnExecutor(nil, nil, nil)
	if _, err := nilClientExec.Execute(ctx, nil, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{}, false, nil, cognition.ThinkBundle{}, nil, nil, nil, nil); err == nil {
		t.Errorf("expected error when TurnExecutor modelClient is nil")
	}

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
				Content: "<article data-uri=\"wiki://en/Go.md\" data-source=\"https://en.wikipedia.org/wiki/Go_(game)\">\n<h1>Go &amp; Baduk</h1>\n<p>Board game.</p>\n</article>\n",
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
	wantCit0 := "https://en.wikipedia.org/wiki/Go_" + "(game)"
	wantCit1 := "https://en.wikipedia.org/wiki/Go_" + "(programming_language)#Concurrency"
	if savedCitations[0].URL != wantCit0 {
		t.Errorf("citation[0].URL = %q, want %q", savedCitations[0].URL, wantCit0)
	}
	if savedCitations[1].URL != wantCit1 {
		t.Errorf("citation[1].URL = %q, want %q", savedCitations[1].URL, wantCit1)
	}

	// Parallel propose_change calls targeting the SAME file must downgrade merged dispatch to ExecutionModeCompetitive
	client.callIndex = 0
	client.responses = []llm.StreamChunk{{
		ToolCalls: []llm.ToolCall{
			{
				ID:   "p1",
				Name: "propose_change",
				Args: map[string]any{
					"intention":      "Approach A",
					"assigned_tags":  []any{"server"},
					"context_digest": "ctx",
					"instruction":    "Edit server A",
					"target_files":   []any{"src/server.go"},
				},
			},
			{
				ID:   "p2",
				Name: "propose_change",
				Args: map[string]any{
					"intention":      "Approach B",
					"assigned_tags":  []any{"server"},
					"context_digest": "ctx",
					"instruction":    "Edit server B",
					"target_files":   []any{"src/server.go"},
				},
			},
		},
	}}
	reg := tools.NewRegistry()
	reg.Register(tools.NewProposeChangeTool())

	sig, err := executor.Execute(ctx, address, uuid.NewV7(), uuid.Nil(), thinkstate.ModelSpec{Name: "gemini-4-carbon"}, true, &teTestThinkSpace{}, cognition.ThinkBundle{}, reg, &teTestUI{}, &teTestUI{}, nil)
	if err != nil {
		t.Fatalf("Execute(parallel propose_change) failed: %v", err)
	}
	disp, ok := sig.(*signals.SignalDispatchFlow)
	if !ok || len(disp.Tasks) != 2 || disp.ExecutionMode != flows.ExecutionModeCompetitive {
		t.Errorf("expected 2 overlapping parallel propose_change calls to resolve to ExecutionModeCompetitive, got %+v", sig)
	}
}
