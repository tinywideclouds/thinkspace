package session_test

import (
	"context"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type dmMockLedgerArchiver struct {
	commits []string
}

func (a *dmMockLedgerArchiver) Init(context.Context) error { return nil }
func (a *dmMockLedgerArchiver) Commit(_ context.Context, message string, _ string) (string, error) {
	a.commits = append(a.commits, message)
	return "mock-commit-sha", nil
}

type dmMockModelClient struct {
	responses       []llm.StreamChunk
	capturedSpecs   []thinkstate.ModelSpec
	capturedPrompts []string
	capturedBundles []cognition.ThinkBundle
}

func (c *dmMockModelClient) GenerateContentStream(
	_ context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	_ *tools.Registry,
	_ thinkstate.Config,
) iter.Seq2[llm.StreamChunk, error] {
	c.capturedSpecs = append(c.capturedSpecs, model)
	c.capturedPrompts = append(c.capturedPrompts, bundle.Trajectory.Catalyst.Content)
	c.capturedBundles = append(c.capturedBundles, bundle)
	return func(yield func(llm.StreamChunk, error) bool) {
		for _, resp := range c.responses {
			yield(resp, nil)
		}
	}
}

type stubThinkStateStore struct {
	thinkState string
}

func (s *stubThinkStateStore) ActiveThinkState() string { return s.thinkState }

type dmMockThinkState struct{}

func (dmMockThinkState) Config() thinkstate.Config {
	return thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Worker: thinkstate.WorkerConfig{Model: "gemini-4-helium", Thinking: "medium"},
			MemoryDistiller: thinkstate.RoleConfig{
				Family:   "gemini",
				Model:    "gemini-4-neon",
				Thinking: "low",
			},
		},
	}
}
func (dmMockThinkState) Verifier() thinkstate.Verifier                           { return nil }
func (dmMockThinkState) Mapbook() thinkstate.Mapbook                             { return nil }
func (dmMockThinkState) Patcher() workbench.Patcher                              { return nil }
func (dmMockThinkState) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (dmMockThinkState) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

func TestDigestManager_CreateManualDigest(t *testing.T) {
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "test-space"
	chatID := "test-digest-thread"

	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, nil, ledger)

	svc := thinkspace.NewService(logger, &mockVersioner{}, workspaceRoot, dispatcher)
	archiver := &dmMockLedgerArchiver{}
	svc.SetLedgerArchiver(archiver)

	chatAddress := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	_ = svc.InitializeChat(context.Background(), chatAddress)

	client := &dmMockModelClient{
		responses: []llm.StreamChunk{{Text: "Manual summary content"}},
	}

	cfg := session.DigestConfig{ManualPrompt: "Instruction: {{.Instruction}}\nContext: {{.Context}}"}
	manager := session.NewDigestManager(logger, client, cfg)

	workbenchItems := []cognition.WorkbenchItem{
		{Path: "src/db.go", Content: "package db", TokenCount: 3},
	}
	mapbook := cognition.Mapbook{
		Maps: map[string]string{"Structural": "src/db.go"},
	}

	distillSpec := thinkstate.ModelSpec{
		Intention: "memory_distillation",
		Family:    "gemini",
		Name:      "gemini-4-neon",
		Thinking:  "low",
	}

	err := manager.CreateManualDigest(context.Background(), svc, chatAddress, "Topic A", []string{"tag1"}, false, "Summarize this", "Context data", workbenchItems, mapbook, distillSpec, "Persona")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0] != distillSpec {
		t.Errorf("expected CreateManualDigest to dispatch %+v, got %+v", distillSpec, client.capturedSpecs)
	}
	if len(archiver.commits) != 1 || archiver.commits[0] != "digest(Topic A): Summarize this" {
		t.Errorf("expected manual digest creation to trigger ledger archive commit, got %v", archiver.commits)
	}
	if len(client.capturedBundles) != 1 || len(client.capturedBundles[0].Workbench) != 1 || client.capturedBundles[0].Workbench[0].Path != "src/db.go" {
		t.Errorf("expected CreateManualDigest to pass active workbench files into LLM bundle")
	}
	if client.capturedBundles[0].Mapbook.Maps["Structural"] != "src/db.go" {
		t.Errorf("expected CreateManualDigest to pass active mapbook layers into LLM bundle")
	}

	digestsDir := filepath.Join(workspaceRoot, spaceID, "chats", chatAddress.ChatID, "ledger", "digests")
	entries, err := os.ReadDir(digestsDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected digest markdown file to be created in %s", digestsDir)
	}

	content, err := os.ReadFile(filepath.Join(digestsDir, entries[0].Name()))
	if err != nil {
		t.Fatalf("failed to read digest file: %v", err)
	}

	contentStr := string(content)
	if !strings.Contains(contentStr, "title: Topic A") ||
		!strings.Contains(contentStr, "Manual summary content") ||
		!strings.Contains(contentStr, "sticky: false") {
		t.Errorf("unexpected markdown frontmatter/body:\n%s", contentStr)
	}
}

func TestDigestManager_CreateBackgroundDigest_ReusesExistingTagsAndDistillEventsFallbackPrompt(t *testing.T) {
	logger := testLogger()
	workspaceRoot := t.TempDir()
	spaceID := "test-space"
	chatID := "test-bg-digest-thread"
	graphDB := newInMemoryBadger(t)

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
	svc := thinkspace.NewService(logger, &mockVersioner{}, workspaceRoot, dispatcher)

	chatAddress := &thinkgraph.ChatAddress{
		ChatID:    chatID,
		ProjectID: spaceID,
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(context.Background(), chatAddress); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	if err := svc.AppendDigest(context.Background(), chatAddress, "Prior Auth", "Prior auth setup", []string{"auth", "http"}, false, nil); err != nil {
		t.Fatalf("AppendDigest failed: %v", err)
	}

	jsonResponse := `{
		"thought": "I will summarize",
		"digests": [
			{"topic_name": "Auth Login Flow", "tags": ["Security", "#auth"], "summary": "Added login"}
		]
	}`

	client := &dmMockModelClient{
		responses: []llm.StreamChunk{{Text: jsonResponse}},
	}

	cfg := session.DigestConfig{BackgroundPrompt: "Tags: {{.ExistingTags}}\nContext: {{.TargetWindow}}"}
	manager := session.NewDigestManager(logger, client, cfg)

	ev1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Build auth")
	ev2 := thinkgraph.NewEvent(thinkgraph.EventModel, "Sure thing")
	targetWindow := []thinkgraph.Event{ev1, ev2}

	count, err := manager.CreateBackgroundDigest(
		context.Background(),
		svc,
		chatAddress,
		targetWindow,
		nil,
		false,
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-neon", Thinking: "low"},
		"Persona",
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 digest created, got %d", count)
	}
	if len(client.capturedPrompts) == 0 || !strings.Contains(client.capturedPrompts[0], "auth, http") {
		t.Errorf("expected background digest prompt to include existing canonical tags 'auth, http', got: %v", client.capturedPrompts)
	}
	if !strings.Contains(client.capturedPrompts[0], "[0] [prompt]: Build auth") || !strings.Contains(client.capturedPrompts[0], "[1] [model]: Sure thing") {
		t.Errorf("expected 0-based indexed TargetWindow lines, got:\n%s", client.capturedPrompts[0])
	}

	fallbackManager := session.NewDigestManager(logger, client, session.DigestConfig{})
	distilled, err := fallbackManager.DistillEvents(
		context.Background(),
		svc,
		chatAddress,
		targetWindow,
		nil,
		true,
		thinkstate.ModelSpec{Family: "gemini", Name: "gemini-4-neon", Thinking: "low"},
		"Persona",
	)
	if err != nil {
		t.Fatalf("DistillEvents with default fallback prompt failed: %v", err)
	}
	if len(distilled) != 1 || distilled[0].Title != "Auth Login Flow" || distilled[0].ID == uuid.Nil() {
		t.Fatalf("unexpected DistillEvents result: %+v", distilled)
	}

	digestsDir := filepath.Join(workspaceRoot, spaceID, "chats", chatAddress.ChatID, "ledger", "digests")
	entries, err := os.ReadDir(digestsDir)
	if err != nil || len(entries) < 2 {
		t.Fatalf("expected at least 2 digest markdown files in %s", digestsDir)
	}

	foundAddedLogin := false
	for _, entry := range entries {
		content, readErr := os.ReadFile(filepath.Join(digestsDir, entry.Name()))
		if readErr != nil {
			t.Fatalf("failed to read digest file: %v", readErr)
		}
		contentStr := string(content)
		if strings.Contains(contentStr, "Added login") {
			foundAddedLogin = true

			parts := strings.SplitN(strings.ReplaceAll(contentStr, "\r\n", "\n"), "\n---\n", 2)
			if len(parts) != 2 {
				t.Fatalf("expected valid YAML frontmatter delimiters, got:\n%s", contentStr)
			}

			var fm struct {
				Title      string   `yaml:"title"`
				Sticky     bool     `yaml:"sticky"`
				Tags       []string `yaml:"tags"`
				Summarizes []string `yaml:"summarizes"`
			}
			if unmarshalErr := yaml.Unmarshal([]byte(strings.TrimPrefix(parts[0], "---\n")), &fm); unmarshalErr != nil {
				t.Fatalf("failed to unmarshal digest frontmatter: %v", unmarshalErr)
			}

			if fm.Title != "Auth Login Flow" {
				t.Errorf("expected title 'Auth Login Flow', got %q", fm.Title)
			}
			if len(fm.Summarizes) != 2 || fm.Summarizes[0] != ev1.ID.String() || fm.Summarizes[1] != ev2.ID.String() {
				t.Errorf("expected summarizes [%s, %s], got %v", ev1.ID, ev2.ID, fm.Summarizes)
			}
			if len(fm.Tags) != 2 || fm.Tags[0] != "security" || fm.Tags[1] != "auth" {
				t.Errorf("expected normalized tags [security auth], got %v", fm.Tags)
			}
		}
	}
	if !foundAddedLogin {
		t.Errorf("expected new digest containing 'Added login'")
	}
}

func TestSessionDigestor_EvaluateAndTriggerDerivesGraphHorizonAndDebouncesEvalWindow(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
	svc := thinkspace.NewService(logger, &mockVersioner{}, workspaceRoot, dispatcher)

	addr := &thinkgraph.ChatAddress{
		ChatID:    "chat-horizon",
		ProjectID: "space-horizon",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, addr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	var eventIDs []uuid.UUID
	for i := 0; i < 4; i++ {
		ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Message")
		ev.GraphID = addr.GraphID
		if err := dispatcher.AppendEvent(ctx, addr, ev); err != nil {
			t.Fatalf("AppendEvent failed: %v", err)
		}
		eventIDs = append(eventIDs, ev.ID)
	}

	jsonResponse := `{"thought":"Compress","digests":[{"topic_name":"Topic","tags":["core"],"summary":"Compressed summary"}]}`
	client := &dmMockModelClient{responses: []llm.StreamChunk{{Text: jsonResponse}}}
	dm := session.NewDigestManager(logger, client, session.DigestConfig{BackgroundPrompt: "{{.TargetWindow}}"})

	registry := config.NewRegistry()
	registry.RegisterThinkState("golang", dmMockThinkState{})
	store := &stubThinkStateStore{thinkState: "golang"}

	digestor := dm.ForSession(store, registry, svc)
	digestor.SetRunner(func(fn func()) { fn() })

	digestor.EvaluateAndTrigger(ctx, addr, thinkstate.MemoryConfig{
		TriggerThreshold: 4,
		MaxVolatile:      10,
		ActiveBuffer:     2,
	})

	if gotHorizon := digestor.DigestionHorizon(ctx, addr); gotHorizon != eventIDs[1] {
		t.Errorf("expected graph-derived DigestionHorizon at split boundary %s, got %s", eventIDs[1], gotHorizon)
	}
	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0].Name != "gemini-4-neon" || client.capturedSpecs[0].Thinking != "low" {
		t.Errorf("expected SessionDigestor to use memory_distiller ModelSpec gemini-4-neon (low), got %+v", client.capturedSpecs)
	}

	// Anti-thrash debounce: adding only 2 more events (4 volatile total, < 4 substantive since last eval) skips digestion!
	for i := 0; i < 2; i++ {
		ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Debounce check")
		ev.GraphID = addr.GraphID
		_ = dispatcher.AppendEvent(ctx, addr, ev)
	}
	digestor.EvaluateAndTrigger(ctx, addr, thinkstate.MemoryConfig{
		TriggerThreshold: 4,
		MaxVolatile:      10,
		ActiveBuffer:     2,
	})
	if len(client.capturedSpecs) != 1 {
		t.Errorf("expected eval debounce (<4 new events) to suppress premature re-digestion, got %d calls", len(client.capturedSpecs))
	}
}

func TestSessionDigestor_ObserverFiresOnCommitDigestAndBackgroundDigestionAndStripsTopologyEvents(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
	svc := thinkspace.NewService(logger, &mockVersioner{}, workspaceRoot, dispatcher)

	addr := &thinkgraph.ChatAddress{
		ChatID:    "chat-obs",
		ProjectID: "space-obs",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, addr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	client := &dmMockModelClient{
		responses: []llm.StreamChunk{
			{Text: `{"thought":"ok","digests":[{"topic_name":"Observer Topic","tags":["go"],"summary":"Observer summary"}]}`},
		},
	}
	dm := session.NewDigestManager(logger, client, session.DigestConfig{
		ManualPrompt:     "Manual {{.TopicName}}: {{.Context}}",
		BackgroundPrompt: "Events:\n{{.TargetWindow}}",
	})

	var observedMu sync.Mutex
	var observedBatches [][]thinkgraph.DigestMeta
	dm.SetObserver(func(_ *thinkgraph.ChatAddress, digests []thinkgraph.DigestMeta) {
		observedMu.Lock()
		observedBatches = append(observedBatches, append([]thinkgraph.DigestMeta(nil), digests...))
		observedMu.Unlock()
	})

	reg := config.NewRegistry()
	reg.RegisterThinkState("golang", dmMockThinkState{})
	store := &stubThinkStateStore{thinkState: "golang"}
	digestor := dm.ForSession(store, reg, svc)
	digestor.SetRunner(func(fn func()) { fn() })

	for i := 0; i < 2; i++ {
		p := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Substantive prompt")
		p.GraphID = addr.GraphID
		_ = dispatcher.AppendEvent(ctx, addr, p)

		fork := thinkgraph.NewEvent(thinkgraph.EventBranchFork, "TOPOLOGY_FORK_NOISE")
		fork.GraphID = addr.GraphID
		_ = dispatcher.AppendEvent(ctx, addr, fork)

		m := thinkgraph.NewEvent(thinkgraph.EventModel, "Substantive reply")
		m.GraphID = addr.GraphID
		_ = dispatcher.AppendEvent(ctx, addr, m)
	}

	digestor.EvaluateAndTrigger(ctx, &thinkgraph.ChatAddress{
		ChatID:    "chat-obs",
		ProjectID: "space-obs",
		SubGraph:  thinkgraph.SubGraph{Name: "aside-ignored"},
	}, thinkstate.MemoryConfig{TriggerThreshold: 2, MaxVolatile: 4, ActiveBuffer: 1})

	observedMu.Lock()
	if len(observedBatches) != 0 {
		t.Fatalf("expected 0 observer calls for aside-* subgraph, got %d", len(observedBatches))
	}
	observedMu.Unlock()

	digestor.EvaluateAndTrigger(ctx, addr, thinkstate.MemoryConfig{
		TriggerThreshold: 4,
		MaxVolatile:      10,
		ActiveBuffer:     2,
	})

	if len(client.capturedPrompts) != 1 || strings.Contains(client.capturedPrompts[0], "TOPOLOGY_FORK_NOISE") {
		t.Fatalf("expected background prompt to exclude EventBranchFork topology noise, got: %v", client.capturedPrompts)
	}

	observedMu.Lock()
	if len(observedBatches) != 1 || len(observedBatches[0]) != 1 || observedBatches[0][0].EffectiveKind() != thinkgraph.DigestKindMain {
		t.Fatalf("expected 1 observed main digest batch from background digestion, got %+v", observedBatches)
	}
	observedMu.Unlock()

	client.responses = []llm.StreamChunk{{Text: "Manual observer summary"}}
	if err := digestor.CommitDigest(ctx, addr, "Manual Topic", []string{"manual"}, true, "Pin invariant", "Context", nil); err != nil {
		t.Fatalf("CommitDigest failed: %v", err)
	}

	observedMu.Lock()
	defer observedMu.Unlock()
	if len(observedBatches) != 2 ||
		observedBatches[1][0].Title != "Manual Topic" ||
		observedBatches[1][0].EffectiveKind() != thinkgraph.DigestKindMain ||
		!observedBatches[1][0].IsSticky {
		t.Fatalf("expected manual CommitDigest to notify observer with sticky main digest, got %+v", observedBatches)
	}
}

func TestSessionDigestor_PerChatGraphDigestProfileEventIndicesSplitAndFlushBeforeSwitch(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
	svc := thinkspace.NewService(logger, &mockVersioner{}, workspaceRoot, dispatcher)

	addr := &thinkgraph.ChatAddress{
		ProjectID: "movies",
		ChatID:    "noir",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}
	if err := svc.InitializeChat(ctx, addr); err != nil {
		t.Fatalf("InitializeChat failed: %v", err)
	}

	// Write a chat-scoped graph.yaml override under movies/chats/noir/configs/graph.yaml
	chatCfgDir := filepath.Join(workspaceRoot, "movies", "chats", "noir", "configs")
	if err := os.MkdirAll(chatCfgDir, 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	chatGraphYAML := `graph:
  version: 1
  type: "core"
  name: "Film Salon Graph"
  digest:
    default_profile: "episodic"
    profiles:
      episodic:
        trigger_threshold: 6
        max_volatile: 10
        active_buffer: 2
        background_prompt: "CUSTOM_SALON_PROMPT:\n{{.TargetWindow}}"
`
	if err := os.WriteFile(filepath.Join(chatCfgDir, "graph.yaml"), []byte(chatGraphYAML), 0644); err != nil {
		t.Fatalf("WriteFile(chat graph.yaml) failed: %v", err)
	}

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}

	// Seed 4 Bogart events [0..3], 2 Sinners events [4..5] (split across 2 digests), plus 2 activeBuffer events
	var ids []uuid.UUID
	appendEv := func(evType thinkgraph.EventType, text string, meta map[string]string) uuid.UUID {
		ev := thinkgraph.NewEvent(evType, text)
		ev.GraphID = addr.GraphID
		for k, v := range meta {
			ev.Metadata[k] = v
		}
		if aErr := dispatcher.AppendEvent(ctx, addr, ev); aErr != nil {
			t.Fatalf("AppendEvent failed: %v", aErr)
		}
		return ev.ID
	}

	ids = append(ids,
		appendEv(thinkgraph.EventPrompt, "Bogart Q1", nil),
		appendEv(thinkgraph.EventModel, "Bogart A1", nil),
		appendEv(thinkgraph.EventPrompt, "Bogart Q2", nil),
		appendEv(thinkgraph.EventModel, "Bogart A2", nil),
	)
	_ = appendEv(thinkgraph.EventPrompt, "/tag set sinners, blues", map[string]string{"action": "tag_switch"})
	_ = appendEv(thinkgraph.EventSystem, "Epoch shifted", map[string]string{"action": "tag_switch", "tag_mode": "replace"})

	ids = append(ids,
		appendEv(thinkgraph.EventPrompt, "Sinners Q1", nil),
		appendEv(thinkgraph.EventModel, "Sinners A1", nil),
		appendEv(thinkgraph.EventPrompt, "Sinners Q2 (active buffer)", nil),
		appendEv(thinkgraph.EventModel, "Sinners A2 (active buffer)", nil),
	)

	splitJSON := `{
		"thought": "Split at movie switch",
		"digests": [
			{
				"topic_name": "In a Lonely Place",
				"tags": ["film", "in-a-lonely-place", "noir"],
				"summary": "Bogart discussion",
				"event_indices": [0, 1, 2, 3]
			},
			{
				"topic_name": "Sinners Intro",
				"tags": ["film", "sinners", "blues"],
				"summary": "Sinners genre shift",
				"event_indices": [4, 5]
			}
		]
	}`

	client := &dmMockModelClient{responses: []llm.StreamChunk{{Text: splitJSON}}}
	dm := session.NewDigestManager(logger, client, session.DigestConfig{
		BackgroundPrompt: "STARTUP_DEFAULT_PROMPT:\n{{.TargetWindow}}",
	})

	store := &stubThinkStateStore{thinkState: "intake"}
	digestor := dm.ForSession(store, reg, svc)
	digestor.SetRunner(func(fn func()) { fn() })

	digestor.EvaluateAndTrigger(ctx, addr, thinkstate.MemoryConfig{
		TriggerThreshold: 12,
		MaxVolatile:      20,
		ActiveBuffer:     6,
	})

	if len(client.capturedPrompts) != 1 || !strings.HasPrefix(client.capturedPrompts[0], "CUSTOM_SALON_PROMPT:") {
		t.Fatalf("expected chat-scoped graph.yaml episodic prompt to run, got: %v", client.capturedPrompts)
	}
	if strings.Contains(client.capturedPrompts[0], "/tag set") || strings.Contains(client.capturedPrompts[0], "Epoch shifted") {
		t.Errorf("expected tag_switch control nodes stripped from TargetWindow, got:\n%s", client.capturedPrompts[0])
	}

	digests, err := graphDB.GetDigests(ctx, addr)
	if err != nil || len(digests) != 2 {
		t.Fatalf("expected 2 split digests persisted, got %d (err=%v)", len(digests), err)
	}
	sort.Slice(digests, func(i, j int) bool { return digests[i].Title < digests[j].Title })

	if !slices.Equal(digests[0].SummarizedEvents, ids[0:4]) {
		t.Errorf("expected 'In a Lonely Place' SummarizedEvents == %v, got %v", ids[0:4], digests[0].SummarizedEvents)
	}
	if !slices.Equal(digests[1].SummarizedEvents, ids[4:6]) {
		t.Errorf("expected 'Sinners Intro' SummarizedEvents == %v, got %v", ids[4:6], digests[1].SummarizedEvents)
	}
	if gotHorizon := digestor.DigestionHorizon(ctx, addr); gotHorizon != ids[5] {
		t.Errorf("expected graph-derived DigestionHorizon at ids[5] (%s), got %s", ids[5], gotHorizon)
	}

	// FlushBeforeSwitch compresses the remaining 2 post-horizon Sinners active-buffer events (ids[6], ids[7]) immediately!
	client.responses = []llm.StreamChunk{{
		Text: `{"thought":"Flush","digests":[{"topic_name":"Sinners Crossroads","tags":["film","sinners"],"summary":"Sammy and his father","event_indices":[0,1]}]}`,
	}}
	if !digestor.FlushBeforeSwitch(ctx, addr, ids[7]) {
		t.Fatalf("expected FlushBeforeSwitch to trigger on 2 substantive post-horizon events")
	}
	if gotHorizon := digestor.DigestionHorizon(ctx, addr); gotHorizon != ids[7] {
		t.Errorf("expected FlushBeforeSwitch to advance graph-derived DigestionHorizon to ids[7] (%s), got %s", ids[7], gotHorizon)
	}
}