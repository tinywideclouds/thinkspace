package session_test

import (
	"context"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"uuid"

	"github.com/dgraph-io/badger/v4"
	"gopkg.in/yaml.v3"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/db"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type dmMockChatEngine struct{}

func (m *dmMockChatEngine) InitWorkbench(ctx context.Context, chatID string) error { return nil }
func (m *dmMockChatEngine) Snapshot(ctx context.Context, chatID string, message string) (string, error) {
	return "mock-sha", nil
}
func (m *dmMockChatEngine) SpawnCandidateSandbox(ctx context.Context, chatID string, candidateID string) (workbench.CandidateSandbox, error) {
	return nil, nil
}
func (m *dmMockChatEngine) PreviewCandidate(ctx context.Context, chatID string, candidateID string) error {
	return nil
}
func (m *dmMockChatEngine) Accept(ctx context.Context, chatID string, candidateID string, reason string) error {
	return nil
}
func (m *dmMockChatEngine) Reject(ctx context.Context, chatID string, candidateID string, reason string) error {
	return nil
}
func (m *dmMockChatEngine) ReadCandidateDiff(ctx context.Context, chatID, candidateID string) (string, error) {
	return "+ mock diff", nil
}

type dmMockLedgerArchiver struct {
	commits []string
}

func (a *dmMockLedgerArchiver) Init(ctx context.Context) error { return nil }
func (a *dmMockLedgerArchiver) Commit(ctx context.Context, message string, workbenchHeadSHA string) (string, error) {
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
	ctx context.Context,
	model thinkstate.ModelSpec,
	bundle cognition.ThinkBundle,
	registry *tools.Registry,
	config thinkstate.Config,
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

type dmTestEmitter struct{}

func (emitter *dmTestEmitter) Emit(channel string, event telemetry.Event) {}

func TestDigestManager_CreateManualDigest(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "test-space"
	chatID := "test-digest-thread"

	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, nil, ledger)

	svc := thinkspace.NewService(logger, &dmMockChatEngine{}, workspaceRoot, dispatcher)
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
	if !strings.Contains(contentStr, "title: Topic A") {
		t.Errorf("expected title: Topic A in markdown frontmatter, got:\n%s", contentStr)
	}
	if !strings.Contains(contentStr, "Manual summary content") {
		t.Errorf("expected content match in markdown file, got:\n%s", contentStr)
	}
	if !strings.Contains(contentStr, "sticky: false") {
		t.Errorf("expected sticky: false in markdown frontmatter, got:\n%s", contentStr)
	}
}

func TestDigestManager_CreateBackgroundDigest_ReusesExistingTagsAndDistillEventsFallbackPrompt(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()
	spaceID := "test-space"
	chatID := "test-bg-digest-thread"

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)

	svc := thinkspace.NewService(logger, &dmMockChatEngine{}, workspaceRoot, dispatcher)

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

	jsonResponse := `
	{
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

	// DistillEvents works even when BackgroundPrompt is empty and returns the persisted DigestMeta slice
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

type stubHorizonStore struct {
	thinkState  string
	digestionID uuid.UUID
	evalID      uuid.UUID
}

func (s *stubHorizonStore) ActiveThinkState() string     { return s.thinkState }
func (s *stubHorizonStore) DigestionHorizon() uuid.UUID  { return s.digestionID }
func (s *stubHorizonStore) EvaluationHorizon() uuid.UUID { return s.evalID }
func (s *stubHorizonStore) SetEvaluationHorizon(ctx context.Context, id uuid.UUID) error {
	s.evalID = id
	return nil
}
func (s *stubHorizonStore) SetDigestionHorizon(ctx context.Context, id uuid.UUID) error {
	s.digestionID = id
	return nil
}

type dmMockThinkState struct{}

func (dmMockThinkState) Config() thinkstate.Config {
	return thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Worker: thinkstate.WorkerConfig{Model: "gemini-4-hydrogen", Thinking: "medium"},
			MemoryDistiller: thinkstate.RoleConfig{
				Family:   "gemini",
				Model:    "gemini-4-neon",
				Thinking: "low",
			},
		},
	}
}
func (dmMockThinkState) Verifier() thinkstate.Verifier { return nil }
func (dmMockThinkState) Mapbook() thinkstate.Mapbook   { return nil }
func (dmMockThinkState) Patcher() workbench.Patcher    { return nil }
func (dmMockThinkState) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return nil
}
func (dmMockThinkState) EnrichBundle(ctx context.Context, bundle *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

func TestSessionDigestor_EvaluateAndTriggerAdvancesHorizonsAndUsesMemoryDistillerRole(t *testing.T) {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	workspaceRoot := t.TempDir()

	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	graphDB, err := db.NewBadgerGraph(opts)
	if err != nil {
		t.Fatalf("failed to init badger: %v", err)
	}
	defer graphDB.Close()

	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	ledger := thinkgraph.NewFileLedger(1000, workspaceRoot)
	dispatcher := thinkgraph.NewDispatcher(logger, graphStore, ledger)
	svc := thinkspace.NewService(logger, &dmMockChatEngine{}, workspaceRoot, dispatcher)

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
	store := &stubHorizonStore{thinkState: "golang"}

	digestor := dm.ForSession(store, registry, svc)
	digestor.SetRunner(func(fn func()) { fn() })

	digestor.EvaluateAndTrigger(ctx, addr, thinkstate.MemoryConfig{
		TriggerThreshold: 4,
		MaxVolatile:      10,
		ActiveBuffer:     2,
	})

	if store.evalID != eventIDs[3] {
		t.Errorf("expected EvaluationHorizon to advance to latest event %s, got %s", eventIDs[3], store.evalID)
	}
	if store.digestionID != eventIDs[1] {
		t.Errorf("expected DigestionHorizon to advance to split boundary %s, got %s", eventIDs[1], store.digestionID)
	}
	if len(client.capturedSpecs) != 1 || client.capturedSpecs[0].Name != "gemini-4-neon" || client.capturedSpecs[0].Thinking != "low" {
		t.Errorf("expected SessionDigestor to use memory_distiller ModelSpec gemini-4-neon (low), got %+v", client.capturedSpecs)
	}
}
