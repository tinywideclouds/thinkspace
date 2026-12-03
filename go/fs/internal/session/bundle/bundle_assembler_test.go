package bundle

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type baMockGraphRepo struct {
	thinkgraph.GraphRepository
	nodes   []thinkgraph.Node
	digests []thinkgraph.DigestMeta
}

func (m *baMockGraphRepo) WalkSubGraphReverse(ctx context.Context, c *thinkgraph.ChatAddress, graphID thinkgraph.GraphID, startCursor string, fn func(thinkgraph.Node) bool) error {
	for i := len(m.nodes) - 1; i >= 0; i-- {
		if !fn(m.nodes[i]) {
			break
		}
	}
	return nil
}

func (m *baMockGraphRepo) GetStickyDigests(ctx context.Context, c *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	var sticky []thinkgraph.DigestMeta
	for _, d := range m.digests {
		if d.IsSticky {
			sticky = append(sticky, d)
		}
	}
	return sticky, nil
}

func (m *baMockGraphRepo) GetDigests(ctx context.Context, c *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	return m.digests, nil
}

func (m *baMockGraphRepo) GetSpaceContexts(ctx context.Context, c *thinkgraph.ChatAddress) ([]thinkgraph.SpaceContext, error) {
	return nil, nil
}

func (m *baMockGraphRepo) GetNodes(ctx context.Context, c *thinkgraph.ChatAddress, ids []string) ([]thinkgraph.Node, error) {
	var result []thinkgraph.Node
	for _, id := range ids {
		for _, n := range m.nodes {
			if n.ID.String() == id {
				result = append(result, n)
			}
		}
	}
	return result, nil
}

type baMockThinkSpace struct {
	lastMapbookRoot string
}

func (s *baMockThinkSpace) Config() thinkstate.Config {
	cfg := thinkstate.Config{
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{SystemPrompt: "test prompt"},
		},
	}
	cfg.ApplyDefaults()
	return cfg
}
func (s *baMockThinkSpace) Verifier() thinkstate.Verifier { return nil }
func (s *baMockThinkSpace) Mapbook() thinkstate.Mapbook   { return s }
func (s *baMockThinkSpace) GenerateLayers(ctx context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	if workspace != nil {
		s.lastMapbookRoot = workspace.ResolvePath(".")
	}
	return map[thinkstate.MapbookLayer]string{
		thinkstate.LayerStructural: "├── src/go.mod",
	}, nil
}
func (s *baMockThinkSpace) Patcher() workbench.Patcher { return nil }
func (s *baMockThinkSpace) Initialize(ctx context.Context, workspace workbench.WorkspaceFS) error {
	return nil
}
func (s *baMockThinkSpace) EnrichBundle(ctx context.Context, b *cognition.ThinkBundle, focus thinkgraph.AttentionFocus, workspace workbench.WorkspaceFS) error {
	return nil
}

func TestBundleAssembler_ResolvesWorkbenchLocationForMapbook(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	repo := &baMockGraphRepo{
		nodes: []thinkgraph.Node{
			{Event: thinkgraph.Event{ID: uuid.NewV7(), Type: thinkgraph.EventPrompt, Content: "Add auth", Timestamp: time.Now()}},
		},
	}

	assembler := NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), config.NewRegistry(), baseRoot)
	chatObj := &thinkgraph.ChatAddress{ChatID: "chat-1", ProjectID: "space-1"}
	space := &baMockThinkSpace{}

	expectedWorkbenchDir := filepath.Join(baseRoot, "space-1", thinkspace.WorkbenchLocation)

	assembled, _, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), uuid.Nil(), "golang", space)
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	if space.lastMapbookRoot != expectedWorkbenchDir {
		t.Errorf("expected Assemble to generate Mapbook from %q, got %q", expectedWorkbenchDir, space.lastMapbookRoot)
	}
	if assembled.Mapbook.Maps[string(thinkstate.LayerStructural)] != "├── src/go.mod" {
		t.Errorf("expected structural Mapbook layer to be populated, got %+v", assembled.Mapbook.Maps)
	}

	space.lastMapbookRoot = ""
	workerBundle := assembler.AssembleWorkerBundle(ctx, "space-1", space, "rules", "digest", "instruction", nil)
	if space.lastMapbookRoot != expectedWorkbenchDir {
		t.Errorf("expected AssembleWorkerBundle to generate Mapbook from %q, got %q", expectedWorkbenchDir, space.lastMapbookRoot)
	}
	if workerBundle.Mapbook.Maps[string(thinkstate.LayerStructural)] != "├── src/go.mod" {
		t.Errorf("expected worker structural Mapbook layer to be populated, got %+v", workerBundle.Mapbook.Maps)
	}
}

func TestBundleAssembler_Assemble_CatalystResolution(t *testing.T) {
	ctx := context.Background()

	catalystID := uuid.NewV7()
	oldPromptID := uuid.NewV7()

	mockNodes := []thinkgraph.Node{
		{Event: thinkgraph.Event{ID: oldPromptID, Type: thinkgraph.EventPrompt, Content: "Old prompt", Timestamp: time.Now().Add(-2 * time.Minute)}},
		{Event: thinkgraph.Event{ID: uuid.NewV7(), Type: thinkgraph.EventModel, Content: "Old response", Timestamp: time.Now().Add(-1 * time.Minute)}},
		{Event: thinkgraph.Event{ID: catalystID, Type: thinkgraph.EventPrompt, Content: "Active explicit catalyst", Timestamp: time.Now()}},
	}

	repo := &baMockGraphRepo{nodes: mockNodes}
	registry := config.NewRegistry()
	projecter := thinkgraph.NewContextProjecter()
	assembler := NewBundleAssembler(nil, repo, projecter, registry, "/tmp")

	chatObj := &thinkgraph.ChatAddress{ChatID: "chat-1", ProjectID: "space-1"}
	thinkState := &baMockThinkSpace{}

	t.Run("Resolves Explicit CatalystID and Deduplicates Timeline", func(t *testing.T) {
		assembled, graphData, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), catalystID, "golang", thinkState)
		if err != nil {
			t.Fatalf("Assemble failed: %v", err)
		}

		if assembled.Trajectory.Catalyst.Content != "Active explicit catalyst" {
			t.Errorf("Expected catalyst content 'Active explicit catalyst', got %q", assembled.Trajectory.Catalyst.Content)
		}

		for _, mem := range assembled.Trajectory.WorkingMemory {
			if mem.Content == "Active explicit catalyst" {
				t.Errorf("Catalyst node was not filtered out of working memory")
			}
		}

		if len(assembled.Trajectory.WorkingMemory) != 2 {
			t.Errorf("Expected 2 historical nodes in working memory, got %d", len(assembled.Trajectory.WorkingMemory))
		}

		for _, n := range graphData.Timeline {
			if n.ID == catalystID {
				t.Errorf("Catalyst node leaked into graphData.Timeline")
			}
		}
	})

	t.Run("Falls Back to Timeline Tail When CatalystID is Nil", func(t *testing.T) {
		assembled, _, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), uuid.Nil(), "golang", thinkState)
		if err != nil {
			t.Fatalf("Assemble failed: %v", err)
		}

		if assembled.Trajectory.Catalyst.Content != "Active explicit catalyst" {
			t.Errorf("Expected fallback catalyst content 'Active explicit catalyst', got %q", assembled.Trajectory.Catalyst.Content)
		}
	})
}

func TestBundleAssembler_Assemble_DynamicTagSensitiveDigestsAndDormantLenses(t *testing.T) {
	ctx := context.Background()

	pinnedDigest := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Pinned architecture invariant",
		Tags:     []string{"core-invariant"},
		IsSticky: true,
	}
	time.Sleep(2 * time.Millisecond)
	authDigest := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Bearer auth middleware implemented",
		Tags:     []string{"auth", "middleware"},
		IsSticky: false,
	}
	time.Sleep(2 * time.Millisecond)
	mathDigest := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Internal math package handles arithmetic",
		Tags:     []string{"internal/math", "routing"},
		IsSticky: false,
	}
	time.Sleep(2 * time.Millisecond)
	recent1 := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Recent session milestone 1",
		Tags:     []string{"milestone-1"},
		IsSticky: false,
	}
	time.Sleep(2 * time.Millisecond)
	recent2 := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Recent session milestone 2",
		Tags:     []string{"milestone-2"},
		IsSticky: false,
	}
	time.Sleep(2 * time.Millisecond)
	recent3 := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Recent session milestone 3",
		Tags:     []string{"milestone-3"},
		IsSticky: false,
	}

	mockNodes := []thinkgraph.Node{
		{Event: thinkgraph.Event{
			ID:        uuid.NewV7(),
			Type:      thinkgraph.EventPrompt,
			Content:   "Refactor internal/math endpoints",
			Tags:      []string{"internal/math"},
			Timestamp: time.Now(),
		}},
	}

	repo := &baMockGraphRepo{
		nodes:   mockNodes,
		digests: []thinkgraph.DigestMeta{pinnedDigest, authDigest, mathDigest, recent1, recent2, recent3},
	}

	assembler := NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), config.NewRegistry(), "/tmp")
	chatObj := &thinkgraph.ChatAddress{ChatID: "chat-1", ProjectID: "space-1"}

	assembled, graphData, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), uuid.Nil(), "golang", &baMockThinkSpace{})
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}

	if len(graphData.Digests) != 5 {
		t.Fatalf("expected 5 active digests (pinned + math + 3 recent buffer), got %d: %+v", len(graphData.Digests), graphData.Digests)
	}
	if graphData.Digests[0].ID != pinnedDigest.ID || graphData.Digests[1].ID != mathDigest.ID {
		t.Errorf("unexpected leading active digests selected: %+v", graphData.Digests)
	}

	if !slices.Contains(graphData.Focus.DormantLenses, "auth") || !slices.Contains(graphData.Focus.DormantLenses, "middleware") {
		t.Errorf("expected unselected digest tags [auth, middleware] in DormantLenses, got %v", graphData.Focus.DormantLenses)
	}

	joinedLTM := strings.Join(assembled.Trajectory.LongTermMemory, "\n")
	if !strings.Contains(joinedLTM, "Pinned architecture invariant") {
		t.Errorf("expected sticky digest in LongTermMemory")
	}
	if !strings.Contains(joinedLTM, "Internal math package handles arithmetic") {
		t.Errorf("expected focus-matched non-sticky digest in LongTermMemory")
	}
	if !strings.Contains(joinedLTM, "Recent session milestone 3") {
		t.Errorf("expected recent short-term buffer digest in LongTermMemory")
	}
	if strings.Contains(joinedLTM, "Bearer auth middleware implemented") {
		t.Errorf("expected out-of-focus older non-sticky digest to be excluded from LongTermMemory")
	}
}

func TestBundleAssembler_TagInertiaAcrossUntaggedTurnsAndDigestHorizon(t *testing.T) {
	ctx := context.Background()
	chatObj := &thinkgraph.ChatAddress{ChatID: "chat-inertia", ProjectID: "space-1"}
	space := &baMockThinkSpace{}

	// Case 1: Tagged node 4 turns (8 events) ago followed by 3 untagged conversational turns
	// must stay in PrimaryFocus rather than decaying on blank turns.
	taggedEarly := thinkgraph.Node{
		Event: thinkgraph.Event{
			ID:        uuid.NewV7(),
			Type:      thinkgraph.EventPrompt,
			Content:   "Explore Hittite archives",
			Tags:      []string{"hittites", "archives"},
			Timestamp: time.Now().Add(-10 * time.Minute),
		},
	}
	nodes := []thinkgraph.Node{taggedEarly}
	for i := 0; i < 7; i++ {
		evType := thinkgraph.EventModel
		if i%2 == 1 {
			evType = thinkgraph.EventPrompt
		}
		nodes = append(nodes, thinkgraph.Node{
			Event: thinkgraph.Event{
				ID:        uuid.NewV7(),
				Type:      evType,
				Content:   "Untagged follow-up message",
				Timestamp: time.Now().Add(time.Duration(i-7) * time.Minute),
			},
		})
	}

	repo := &baMockGraphRepo{nodes: nodes}
	assembler := NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), config.NewRegistry(), "/tmp")

	_, graphData1, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), uuid.Nil(), "golang", space)
	if err != nil {
		t.Fatalf("Assemble(case 1) failed: %v", err)
	}
	if !slices.Equal(graphData1.Focus.PrimaryFocus, []string{"archives", "hittites"}) {
		t.Errorf("expected PrimaryFocus [archives hittites] to persist across untagged turns, got %v", graphData1.Focus.PrimaryFocus)
	}

	// Case 2: Once digestionHorizon advances past taggedEarly so only untagged ActiveBuffer turns
	// remain, focus smoothly inherits from the most recent background digests.
	earlyArchivesDigest := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Title:   "Early Provincial Archives",
		Summary: "Tapikka and Sapinuwa tablets",
		Tags:    []string{"archives"},
	}
	time.Sleep(2 * time.Millisecond)
	unrelatedDiplomacy := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Title:   "Kadesh Treaty",
		Summary: "Egyptian treaty",
		Tags:    []string{"diplomacy"},
	}
	time.Sleep(2 * time.Millisecond)
	recent1 := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Title:   "Recent Archives Followup",
		Summary: "Ortakoy archive notes",
		Tags:    []string{"archives", "geography"},
	}
	time.Sleep(2 * time.Millisecond)
	recent2 := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Title:   "Song of Release",
		Summary: "Hurrian-Hittite parables",
		Tags:    []string{"literature"},
	}
	time.Sleep(2 * time.Millisecond)
	recent3 := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Title:   "Nesili Cognates",
		Summary: "Hrozny decipherment",
		Tags:    []string{"hittites", "linguistics"},
	}

	repo.digests = []thinkgraph.DigestMeta{
		earlyArchivesDigest,
		unrelatedDiplomacy,
		recent1,
		recent2,
		recent3,
	}

	// Set digestionHorizon to taggedEarly.ID so all remaining volatile nodes have empty Tags
	_, graphData2, err := assembler.Assemble(ctx, chatObj, taggedEarly.ID, uuid.Nil(), "golang", space)
	if err != nil {
		t.Fatalf("Assemble(case 2) failed: %v", err)
	}

	if !slices.Equal(graphData2.Focus.PrimaryFocus, []string{"hittites", "linguistics"}) {
		t.Errorf("expected PrimaryFocus from newest digest [hittites linguistics], got %v", graphData2.Focus.PrimaryFocus)
	}
	if !slices.Equal(graphData2.Focus.RelatedContext, []string{"archives", "geography", "literature"}) {
		t.Errorf("expected RelatedContext from recent buffer digests [archives geography literature], got %v", graphData2.Focus.RelatedContext)
	}
	if !slices.Equal(graphData2.Focus.DormantLenses, []string{"diplomacy"}) {
		t.Errorf("expected DormantLenses [diplomacy], got %v", graphData2.Focus.DormantLenses)
	}
}

func TestBundleAssembler_SelectActiveDigests(t *testing.T) {
	primaryTags := map[string]bool{"backend": true, "database": true}
	relatedTags := map[string]bool{"ui": true}

	globalDigest := thinkgraph.DigestMeta{ID: uuid.NewV7(), Tags: []string{}}
	time.Sleep(2 * time.Millisecond)
	unrelatedDigest := thinkgraph.DigestMeta{ID: uuid.NewV7(), Tags: []string{"marketing"}}
	time.Sleep(2 * time.Millisecond)
	backendDigest := thinkgraph.DigestMeta{ID: uuid.NewV7(), Tags: []string{"backend", "performance"}}
	time.Sleep(2 * time.Millisecond)
	uiDigest := thinkgraph.DigestMeta{ID: uuid.NewV7(), Tags: []string{"ui"}}
	time.Sleep(2 * time.Millisecond)
	recentMiscDigest := thinkgraph.DigestMeta{ID: uuid.NewV7(), Tags: []string{"ops"}}
	time.Sleep(2 * time.Millisecond)
	stickyUnrelated := thinkgraph.DigestMeta{ID: uuid.NewV7(), Tags: []string{"policy"}, IsSticky: true}

	allDigests := []thinkgraph.DigestMeta{globalDigest, unrelatedDigest, backendDigest, uiDigest, recentMiscDigest, stickyUnrelated}

	active, dormant := selectActiveDigests(allDigests, primaryTags, relatedTags)

	if len(active) != 5 {
		t.Fatalf("Expected exactly 5 active digests, got %d", len(active))
	}

	if !slices.Contains(dormant, "marketing") {
		t.Errorf("Expected 'marketing' to appear in dormant lenses, got %v", dormant)
	}
}

func TestBundleAssembler_FilterActiveContexts(t *testing.T) {
	primaryTags := map[string]bool{"api": true}
	relatedTags := map[string]bool{}

	globalContext := thinkgraph.SpaceContext{ID: uuid.NewV7(), Tags: []string{}}
	apiContext := thinkgraph.SpaceContext{ID: uuid.NewV7(), Tags: []string{"api"}}
	dbContext := thinkgraph.SpaceContext{ID: uuid.NewV7(), Tags: []string{"database"}}

	allContexts := []thinkgraph.SpaceContext{globalContext, apiContext, dbContext}

	active := filterActiveContexts(allContexts, primaryTags, relatedTags)

	if len(active) != 2 {
		t.Fatalf("Expected exactly 2 active contexts, got %d", len(active))
	}
}

func TestBundleAssembler_FormatPersona(t *testing.T) {
	t.Run("Executes Template Successfully", func(t *testing.T) {
		rawPrompt := "Welcome. Here are your routing options:\n{{.AvailableThinkStates}}"
		available := "- golang: Go dev\n- concept: Ideation"

		result := formatPersona(nil, rawPrompt, available, "intake")

		if !strings.Contains(result, available) ||
			!strings.Contains(result, "Active think state is 'intake'") ||
			!strings.Contains(result, "scaffold_thinkstate") {
			t.Errorf("Unexpected formatted persona:\n%s", result)
		}
	})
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
  system_prompt: "Chat config override."
`
	if err := os.WriteFile(filepath.Join(chatCfgDir, "golang.yaml"), []byte(overrideYAML), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	resolved := ResolveEffectiveRegistry(base, svc, addr)
	cfg, ok := resolved.GetConfig("golang")
	if !ok || cfg.SystemPrompt != "Chat config override." {
		t.Errorf("expected chat-scoped override prompt, got %+v", cfg)
	}
}
