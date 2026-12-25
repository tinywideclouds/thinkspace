package bundle_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session/bundle"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type baMockGraphRepo struct {
	thinkgraph.GraphRepository
	nodes         []thinkgraph.Node
	digests       []thinkgraph.DigestMeta
	spaceContexts []thinkgraph.SpaceContext
}

func (m *baMockGraphRepo) WalkSubGraphReverse(_ context.Context, _ *thinkgraph.ChatAddress, _ thinkgraph.GraphID, _ string, fn func(thinkgraph.Node) bool) error {
	for i := len(m.nodes) - 1; i >= 0; i-- {
		if !fn(m.nodes[i]) {
			break
		}
	}
	return nil
}

func (m *baMockGraphRepo) GetStickyDigests(_ context.Context, _ *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	var sticky []thinkgraph.DigestMeta
	for _, d := range m.digests {
		if d.IsSticky {
			sticky = append(sticky, d)
		}
	}
	return sticky, nil
}

func (m *baMockGraphRepo) GetDigests(_ context.Context, _ *thinkgraph.ChatAddress) ([]thinkgraph.DigestMeta, error) {
	return m.digests, nil
}

func (m *baMockGraphRepo) GetSpaceContexts(_ context.Context, _ *thinkgraph.ChatAddress) ([]thinkgraph.SpaceContext, error) {
	return m.spaceContexts, nil
}

func (m *baMockGraphRepo) GetNodes(_ context.Context, _ *thinkgraph.ChatAddress, ids []string) ([]thinkgraph.Node, error) {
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
	systemPrompt    string
	lastMapbookRoot string
}

func (s *baMockThinkSpace) Config() thinkstate.Config {
	prompt := s.systemPrompt
	if prompt == "" {
		prompt = "test prompt"
	}
	cfg := thinkstate.Config{
		Name: "golang",
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{SystemPrompt: prompt},
		},
	}
	cfg.ApplyDefaults()
	return cfg
}
func (s *baMockThinkSpace) Verifier() thinkstate.Verifier { return nil }
func (s *baMockThinkSpace) Mapbook() thinkstate.Mapbook   { return s }
func (s *baMockThinkSpace) GenerateLayers(_ context.Context, workspace workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	if workspace != nil {
		s.lastMapbookRoot = workspace.ResolvePath(".")
	}
	return map[thinkstate.MapbookLayer]string{
		thinkstate.LayerStructural: "├── src/go.mod",
	}, nil
}
func (s *baMockThinkSpace) Patcher() workbench.Patcher                              { return nil }
func (s *baMockThinkSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *baMockThinkSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

func TestBundleAssembler_ResolvesWorkbenchLocationAndFormatsPersonaTemplate(t *testing.T) {
	ctx := context.Background()
	baseRoot := t.TempDir()
	repo := &baMockGraphRepo{
		nodes: []thinkgraph.Node{
			{Event: thinkgraph.Event{ID: uuid.NewV7(), Type: thinkgraph.EventPrompt, Content: "Add auth", Timestamp: time.Now()}},
		},
	}

	reg := config.NewRegistry()
	if err := reg.LoadFS(fstest.MapFS{
		"states.yaml": &fstest.MapFile{
			Data: []byte(`
golang:
  type: "thinkstate"
  driver: "golang"
  name: "golang"
  description: "Go development"
`),
		},
	}, "."); err != nil {
		t.Fatalf("LoadFS failed: %v", err)
	}

	assembler := bundle.NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), reg, baseRoot)
	chatObj := &thinkgraph.ChatAddress{ChatID: "chat-1", ProjectID: "space-1"}
	space := &baMockThinkSpace{
		systemPrompt: "Welcome. Routing options:\n{{.AvailableThinkStates}}",
	}

	expectedWorkbenchDir := filepath.Join(baseRoot, "space-1", thinkspace.WorkbenchLocation, thinkspace.DefaultSourceRootID)

	assembled, _, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), uuid.Nil(), "intake", space)
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	if space.lastMapbookRoot != expectedWorkbenchDir {
		t.Errorf("expected Assemble to generate Mapbook from %q, got %q", expectedWorkbenchDir, space.lastMapbookRoot)
	}
	if assembled.Mapbook.Maps[string(thinkstate.LayerStructural)] != "├── src/go.mod" {
		t.Errorf("expected structural Mapbook layer to be populated, got %+v", assembled.Mapbook.Maps)
	}
	if !strings.Contains(assembled.Rules.Persona, "golang") ||
		!strings.Contains(assembled.Rules.Persona, "Active think state is 'intake'") ||
		!strings.Contains(assembled.Rules.Persona, "scaffold_thinkstate") {
		t.Errorf("unexpected formatted persona:\n%s", assembled.Rules.Persona)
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
	assembler := bundle.NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), config.NewRegistry(), "/tmp")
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

func TestBundleAssembler_Assemble_DynamicTagSensitiveDigestsSpaceContextsAndDormantLenses(t *testing.T) {
	ctx := context.Background()

	pinnedDigest := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Pinned architecture invariant",
		Tags:     []string{"core-invariant"},
		IsSticky: true,
	}
	time.Sleep(2 * time.Millisecond)
	globalDigest := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Summary: "Global untagged workspace digest",
		Tags:    []string{},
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
		digests: []thinkgraph.DigestMeta{pinnedDigest, globalDigest, authDigest, mathDigest, recent1, recent2, recent3},
		spaceContexts: []thinkgraph.SpaceContext{
			{ID: uuid.NewV7(), Content: "GLOBAL_SPACE_CONTEXT_DOC", Tags: nil},
			{ID: uuid.NewV7(), Content: "MATH_SPACE_CONTEXT_DOC", Tags: []string{"internal/math"}},
			{ID: uuid.NewV7(), Content: "UNSELECTED_DB_SPACE_CONTEXT", Tags: []string{"database"}},
		},
	}

	assembler := bundle.NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), config.NewRegistry(), "/tmp")
	chatObj := &thinkgraph.ChatAddress{ChatID: "chat-1", ProjectID: "space-1"}

	assembled, graphData, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), uuid.Nil(), "golang", &baMockThinkSpace{})
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}

	if len(graphData.Digests) != 6 {
		t.Fatalf("expected 6 active digests (pinned + global + math + 3 recent buffer), got %d: %+v", len(graphData.Digests), graphData.Digests)
	}
	if !slices.Contains(graphData.Focus.DormantLenses, "auth") || !slices.Contains(graphData.Focus.DormantLenses, "middleware") {
		t.Errorf("expected unselected digest tags [auth, middleware] in DormantLenses, got %v", graphData.Focus.DormantLenses)
	}

	joinedLTM := strings.Join(assembled.Trajectory.LongTermMemory, "\n")
	for _, mustInclude := range []string{
		"Pinned architecture invariant",
		"Global untagged workspace digest",
		"Internal math package handles arithmetic",
		"Recent session milestone 3",
		"GLOBAL_SPACE_CONTEXT_DOC",
		"MATH_SPACE_CONTEXT_DOC",
	} {
		if !strings.Contains(joinedLTM, mustInclude) {
			t.Errorf("expected %q in LongTermMemory, got:\n%s", mustInclude, joinedLTM)
		}
	}
	for _, mustExclude := range []string{
		"Bearer auth middleware implemented",
		"UNSELECTED_DB_SPACE_CONTEXT",
	} {
		if strings.Contains(joinedLTM, mustExclude) {
			t.Errorf("expected out-of-focus item %q excluded from LongTermMemory, got:\n%s", mustExclude, joinedLTM)
		}
	}
}

func TestBundleAssembler_TagInertiaAcrossUntaggedTurnsAndDigestHorizon(t *testing.T) {
	ctx := context.Background()
	chatObj := &thinkgraph.ChatAddress{ChatID: "chat-inertia", ProjectID: "space-1"}
	space := &baMockThinkSpace{}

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
	assembler := bundle.NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), config.NewRegistry(), "/tmp")

	_, graphData1, err := assembler.Assemble(ctx, chatObj, uuid.Nil(), uuid.Nil(), "golang", space)
	if err != nil {
		t.Fatalf("Assemble(case 1) failed: %v", err)
	}
	if !slices.Equal(graphData1.Focus.PrimaryFocus, []string{"archives", "hittites"}) {
		t.Errorf("expected PrimaryFocus [archives hittites] to persist across untagged turns, got %v", graphData1.Focus.PrimaryFocus)
	}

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

type countingMapbookSpace struct {
	cfg   thinkstate.Config
	calls atomic.Int32
}

func (s *countingMapbookSpace) Config() thinkstate.Config                               { return s.cfg }
func (s *countingMapbookSpace) Verifier() thinkstate.Verifier                           { return nil }
func (s *countingMapbookSpace) Patcher() workbench.Patcher                              { return nil }
func (s *countingMapbookSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s *countingMapbookSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}
func (s *countingMapbookSpace) Mapbook() thinkstate.Mapbook { return s }
func (s *countingMapbookSpace) GenerateLayers(context.Context, workbench.WorkspaceFS) (map[thinkstate.MapbookLayer]string, error) {
	n := s.calls.Add(1)
	return map[thinkstate.MapbookLayer]string{
		thinkstate.LayerStructural: "snapshot-" + string(rune('0'+n)),
	}, nil
}

func TestBundleAssembler_CachesMapbookByHeadSHAAndInvalidatesOnCommit(t *testing.T) {
	ctx := context.Background()
	graphDB := newInMemoryBadger(t)

	var currentSHA atomic.Value
	currentSHA.Store("sha-commit-1")

	assembler := bundle.NewBundleAssembler(nil, graphDB, thinkgraph.NewContextProjecter(), nil, t.TempDir())
	assembler.SetHeadResolver(func(_ context.Context, _ string) string {
		return currentSHA.Load().(string)
	})

	cfg := thinkstate.Config{Name: "golang"}
	cfg.ApplyDefaults()
	space := &countingMapbookSpace{cfg: cfg}

	addr := &thinkgraph.ChatAddress{
		ChatID:    "chat-1",
		ProjectID: "space-1",
		SubGraph: thinkgraph.SubGraph{
			Name:    thinkgraph.MainSubGraphName,
			GraphID: thinkgraph.NewGraphID(thinkgraph.PrefixChat),
		},
	}

	catalystEv := thinkgraph.NewEvent(thinkgraph.EventPrompt, "What should we work on next?")
	catalystEv.GraphID = addr.GraphID
	graphStore := thinkgraph.NewGraphStore(graphDB, nil)
	if err := graphStore.AppendEvent(ctx, addr, catalystEv); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}

	b1, _, err := assembler.Assemble(ctx, addr, uuid.Nil(), catalystEv.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble 1 failed: %v", err)
	}
	b2, _, err := assembler.Assemble(ctx, addr, uuid.Nil(), catalystEv.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble 2 failed: %v", err)
	}
	if space.calls.Load() != 1 || b1.Mapbook.Maps["Structural"] != b2.Mapbook.Maps["Structural"] {
		t.Fatalf("expected 1 GenerateLayers call across unchanged HEAD SHA, got %d", space.calls.Load())
	}

	currentSHA.Store("sha-commit-2")
	b3, _, err := assembler.Assemble(ctx, addr, uuid.Nil(), catalystEv.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble 3 failed: %v", err)
	}
	if space.calls.Load() != 2 || b3.Mapbook.Maps["Structural"] == b1.Mapbook.Maps["Structural"] {
		t.Fatalf("expected cache invalidation on new HEAD SHA, calls=%d", space.calls.Load())
	}
}

type compactTestSpace struct{}

func (compactTestSpace) Config() thinkstate.Config {
	cfg := thinkstate.Config{
		Name:         "golang",
		SystemPrompt: "Architect rules.",
		Roles: thinkstate.RolesConfig{
			Manager: thinkstate.ManagerConfig{Model: "gemini-4-carbon"},
			Worker:  thinkstate.WorkerConfig{Model: "gemini-4-helium"},
		},
	}
	cfg.ApplyDefaults()
	return cfg
}
func (compactTestSpace) Verifier() thinkstate.Verifier                           { return nil }
func (compactTestSpace) Mapbook() thinkstate.Mapbook                             { return nil }
func (compactTestSpace) Patcher() workbench.Patcher                              { return nil }
func (compactTestSpace) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (compactTestSpace) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

func TestBundleAssembler_SkipsContextCompactedNodesRespectsPinnedContextAndSplicesJoinedAside(t *testing.T) {
	ctx := context.Background()
	logger := testLogger()
	workspaceRoot := t.TempDir()
	graphDB := newInMemoryBadger(t)

	mainGID := thinkgraph.NewGraphID(thinkgraph.PrefixChat)
	mainAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-compact",
		SubGraph:  thinkgraph.SubGraph{Name: thinkgraph.MainSubGraphName, GraphID: mainGID},
	}

	asideUUID := uuid.NewV7()
	asideName := thinkgraph.AsideSubGraphName(asideUUID)
	asideGID := thinkgraph.GraphID{Prefix: thinkgraph.PrefixAside, UUID: asideUUID}
	asideAddr := &thinkgraph.ChatAddress{
		ProjectID: "golang",
		ChatID:    "chat-compact",
		SubGraph:  thinkgraph.SubGraph{Name: asideName, GraphID: asideGID},
	}

	t0 := time.Now().UTC().Add(-5 * time.Minute)

	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P1: Design storage engine")
	p1.Timestamp = t0
	p1.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: p1})

	anchor := thinkgraph.NewEvent(thinkgraph.EventBranchAnchor, "Fork aside")
	anchor.Timestamp = t0.Add(time.Second)
	anchor.GraphID = asideGID
	anchor.Data, _ = json.Marshal(thinkgraph.BranchAnchor{ParentBranch: "main", ForkPoint: p1.ID})
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: anchor})

	a1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "ASIDE_PROMPT_VERBATIM: Use striped locks")
	a1.Timestamp = t0.Add(2 * time.Second)
	a1.GraphID = asideGID
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: a1})

	a1Reply := thinkgraph.NewEvent(thinkgraph.EventModel, "ASIDE_REPLY_VERBATIM: 256-way striped mutexes work cleanly")
	a1Reply.Timestamp = t0.Add(3 * time.Second)
	a1Reply.GraphID = asideGID
	_ = graphDB.AppendNode(ctx, asideAddr, thinkgraph.Node{Event: a1Reply})

	mDeep := thinkgraph.NewEvent(thinkgraph.EventModel, "COMPACTED_DEEP_TREATISE_RAW_TEXT_5000_TOKENS")
	mDeep.Timestamp = t0.Add(4 * time.Second)
	mDeep.GraphID = mainGID
	mDeep.Metadata["context_compacted"] = "true"
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: mDeep})

	digestID := uuid.NewV7()
	_ = graphDB.SaveDigest(ctx, mainAddr, thinkgraph.DigestMeta{
		ID:               digestID,
		Title:            "Storage Engine Treatise Digest",
		Summary:          "DISTILLED_TREATISE_DIGEST_SUMMARY",
		Tags:             []string{"storage"},
		SummarizedEvents: []uuid.UUID{mDeep.ID},
	})

	join := thinkgraph.NewEvent(thinkgraph.EventBranchJoin, "Rejoined with main_digest")
	join.Timestamp = t0.Add(5 * time.Second)
	join.GraphID = mainGID
	join.Data, _ = json.Marshal(thinkgraph.BranchJoin{
		JoinedBranch:     asideName,
		JoinedGraphID:    asideGID,
		ForkPoint:        p1.ID,
		TipNodeID:        a1Reply.ID,
		Mode:             thinkgraph.BranchJoinMainDigest,
		DigestID:         digestID,
		CompactedNodeIDs: []uuid.UUID{mDeep.ID},
	})
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: join})

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "P2: Now implement FileLedger")
	p2.Timestamp = t0.Add(6 * time.Second)
	p2.Tags = []string{"storage"}
	p2.GraphID = mainGID
	_ = graphDB.AppendNode(ctx, mainAddr, thinkgraph.Node{Event: p2})

	reg := config.NewRegistry()
	space := compactTestSpace{}
	reg.RegisterThinkState("golang", space)
	reg.RegisterConfig("golang", space.Config())

	assembler := bundle.NewBundleAssembler(logger, graphDB, thinkgraph.NewContextProjecter(), reg, workspaceRoot)

	uiTimeline, err := thinkgraph.NewTraversalEngine(graphDB).GetFullTimeline(ctx, mainAddr)
	if err != nil {
		t.Fatalf("GetFullTimeline failed: %v", err)
	}
	foundDeepInUI := false
	for _, n := range uiTimeline {
		if n.ID == mDeep.ID {
			foundDeepInUI = true
		}
	}
	if !foundDeepInUI {
		t.Errorf("expected context_compacted node %s to remain visible in UI timeline", mDeep.ID)
	}

	assembled, _, err := assembler.Assemble(ctx, mainAddr, uuid.Nil(), p2.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}

	var wmJoined strings.Builder
	for _, ev := range assembled.Trajectory.WorkingMemory {
		wmJoined.WriteString(ev.Content)
		wmJoined.WriteByte('\n')
	}
	wmStr := wmJoined.String()

	if strings.Contains(wmStr, "COMPACTED_DEEP_TREATISE_RAW_TEXT_5000_TOKENS") {
		t.Errorf("expected context_compacted node omitted from WorkingMemory, got:\n%s", wmStr)
	}
	if !strings.Contains(wmStr, "ASIDE_PROMPT_VERBATIM") || !strings.Contains(wmStr, "ASIDE_REPLY_VERBATIM") {
		t.Errorf("expected spliced Aside turns verbatim in WorkingMemory, got:\n%s", wmStr)
	}
	if strings.Contains(wmStr, "Fork aside") || strings.Contains(wmStr, "Rejoined with main_digest") {
		t.Errorf("structural EventBranchAnchor / EventBranchJoin text leaked into WorkingMemory:\n%s", wmStr)
	}
	if !strings.Contains(strings.Join(assembled.Trajectory.LongTermMemory, "\n"), "DISTILLED_TREATISE_DIGEST_SUMMARY") {
		t.Errorf("expected distilled treatise digest in LongTermMemory, got: %+v", assembled.Trajectory.LongTermMemory)
	}

	if err := graphDB.SaveMutation(ctx, mainAddr, thinkgraph.MetadataMutation{
		BaseMutation: thinkgraph.BaseMutation{
			TargetID:  mDeep.ID,
			Type:      thinkgraph.MutationMetadata,
			Timestamp: time.Now().UTC(),
		},
		Metadata: map[string]string{"pinned_context": "true"},
	}); err != nil {
		t.Fatalf("SaveMutation(pinned_context) failed: %v", err)
	}

	pinnedBundle, _, err := assembler.Assemble(ctx, mainAddr, uuid.Nil(), p2.ID, "golang", space)
	if err != nil {
		t.Fatalf("Assemble(pinned override) failed: %v", err)
	}
	var pinnedWM strings.Builder
	for _, ev := range pinnedBundle.Trajectory.WorkingMemory {
		pinnedWM.WriteString(ev.Content)
		pinnedWM.WriteByte('\n')
	}
	if !strings.Contains(pinnedWM.String(), "COMPACTED_DEEP_TREATISE_RAW_TEXT_5000_TOKENS") {
		t.Errorf("expected pinned_context='true' to re-include node in WorkingMemory, got:\n%s", pinnedWM.String())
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
  system_prompt: "Chat config override."
`
	if err := os.WriteFile(filepath.Join(chatCfgDir, "golang.yaml"), []byte(overrideYAML), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	resolved := bundle.ResolveEffectiveRegistry(base, svc, addr)
	cfg, ok := resolved.GetConfig("golang")
	if !ok || cfg.SystemPrompt != "Chat config override." {
		t.Errorf("expected chat-scoped override prompt, got %+v", cfg)
	}
}

func TestBundleAssembler_ShortMediumLongStrategiesControlMapbookWorkingTurnsAndRecalls(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	wbDir := filepath.Join(root, "golang", thinkspace.WorkbenchLocation, thinkspace.DefaultSourceRootID)
	if err := os.MkdirAll(filepath.Join(wbDir, "src", "auth"), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wbDir, "src", "go.mod"), []byte("module demo\n\ngo 1.27\n"), 0644); err != nil {
		t.Fatalf("WriteFile(go.mod) failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wbDir, "src", "auth", "token.go"), []byte("package auth\n\ntype Verifier interface { Verify(tok string) bool }\n"), 0644); err != nil {
		t.Fatalf("WriteFile(token.go) failed: %v", err)
	}

	var nodes []thinkgraph.Node
	for turnIdx := 1; turnIdx <= 5; turnIdx++ {
		p := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Prompt "+string(rune('0'+turnIdx)))
		p.Tags = []string{"dependencies"}
		p.Timestamp = time.Now().Add(time.Duration(turnIdx*2-10) * time.Minute)
		m := thinkgraph.NewEvent(thinkgraph.EventModel, "Reply "+string(rune('0'+turnIdx)))
		m.Timestamp = time.Now().Add(time.Duration(turnIdx*2-9) * time.Minute)
		nodes = append(nodes, thinkgraph.Node{Event: p}, thinkgraph.Node{Event: m})
	}
	catalyst := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Current question")
	catalyst.Tags = []string{"dependencies"}
	catalyst.Timestamp = time.Now()
	nodes = append(nodes, thinkgraph.Node{Event: catalyst})

	sticky := thinkgraph.DigestMeta{ID: uuid.NewV7(), Summary: "Sticky invariant", IsSticky: true}
	time.Sleep(2 * time.Millisecond)
	d1 := thinkgraph.DigestMeta{ID: uuid.NewV7(), Summary: "Dep digest 1", Tags: []string{"dependencies"}}
	time.Sleep(2 * time.Millisecond)
	d2 := thinkgraph.DigestMeta{ID: uuid.NewV7(), Summary: "Dep digest 2", Tags: []string{"dependencies"}}

	repo := &baMockGraphRepo{
		nodes:   nodes,
		digests: []thinkgraph.DigestMeta{sticky, d1, d2},
	}

	reg, err := config.NewDefaultRegistry()
	if err != nil {
		t.Fatalf("NewDefaultRegistry failed: %v", err)
	}
	goTS, _ := reg.GetThinkState("golang")
	assembler := bundle.NewBundleAssembler(nil, repo, thinkgraph.NewContextProjecter(), reg, root)
	assembler.SetHeadResolver(func(context.Context, string) string { return "sha-fixed" })
	chatAddr := &thinkgraph.ChatAddress{ChatID: "chat-strat", ProjectID: "golang"}

	// 1. SHORT: omits Mapbook, caps WorkingMemory to 2 turn pairs (4 events), caps recalled digests to 1, skips EnrichBundle (no go.mod auto-load)
	shortBundle, _, err := assembler.AssembleForRoleAndStrategyWithRegistry(
		ctx, chatAddr, uuid.Nil(), catalyst.ID, "chat", thinkstate.BundleStrategyShort, "golang", goTS, reg,
	)
	if err != nil {
		t.Fatalf("Assemble(short) failed: %v", err)
	}
	if shortBundle.ContextStrategy != "short" || len(shortBundle.Mapbook.Maps) != 0 {
		t.Errorf("expected short strategy to omit Mapbook, got strategy=%q maps=%+v", shortBundle.ContextStrategy, shortBundle.Mapbook.Maps)
	}
	if len(shortBundle.Trajectory.WorkingMemory) != 4 {
		t.Errorf("expected short strategy to retain 4 working memory events (2 turns), got %d", len(shortBundle.Trajectory.WorkingMemory))
	}
	if len(shortBundle.Workbench) != 0 {
		t.Errorf("expected short strategy to skip go.mod EnrichBundle, got %+v", shortBundle.Workbench)
	}
	// StableMemory has Sticky; RecalledMemory has HorizonMetadata + newest 1 digest (d2)
	if len(shortBundle.Trajectory.StableMemory) != 1 || len(shortBundle.Trajectory.RecalledMemory) != 2 || !strings.Contains(shortBundle.Trajectory.RecalledMemory[1], "Dep digest 2") {
		t.Errorf("expected short strategy to cap non-sticky recalls at newest 1, got stable=%v recalled=%v",
			shortBundle.Trajectory.StableMemory, shortBundle.Trajectory.RecalledMemory)
	}

	// 2. MEDIUM (default for chat): compact Mapbook (package name only, no interface methods), 4 turns (8 events)
	medBundle, _, err := assembler.AssembleForRoleAndStrategyWithRegistry(
		ctx, chatAddr, uuid.Nil(), catalyst.ID, "chat", thinkstate.BundleStrategyAuto, "golang", goTS, reg,
	)
	if err != nil {
		t.Fatalf("Assemble(medium/auto chat) failed: %v", err)
	}
	if medBundle.ContextStrategy != "medium" {
		t.Errorf("expected auto chat role to resolve 'medium', got %q", medBundle.ContextStrategy)
	}
	medStruct := medBundle.Mapbook.Maps["Structural"]
	if !strings.Contains(medStruct, "src/auth/token.go [package auth]") || strings.Contains(medStruct, "interface Verifier") {
		t.Errorf("expected compact Mapbook on medium strategy without interface methods, got:\n%s", medStruct)
	}
	if len(medBundle.Trajectory.WorkingMemory) != 8 {
		t.Errorf("expected medium strategy to retain 8 working memory events (4 turns), got %d", len(medBundle.Trajectory.WorkingMemory))
	}

	// 3. LONG (default for manager): full contract Mapbook (includes interface Verifier methods), full post-horizon events (10), and EnrichBundle loads src/go.mod
	longBundle, _, err := assembler.AssembleForRoleAndStrategyWithRegistry(
		ctx, chatAddr, uuid.Nil(), catalyst.ID, "manager", thinkstate.BundleStrategyAuto, "golang", goTS, reg,
	)
	if err != nil {
		t.Fatalf("Assemble(long/auto manager) failed: %v", err)
	}
	if longBundle.ContextStrategy != "long" {
		t.Errorf("expected auto manager role to resolve 'long', got %q", longBundle.ContextStrategy)
	}
	longStruct := longBundle.Mapbook.Maps["Structural"]
	if !strings.Contains(longStruct, "interface Verifier { Verify(tok string) bool }") {
		t.Errorf("expected full Mapbook with interface methods on long strategy, got:\n%s", longStruct)
	}
	if len(longBundle.Trajectory.WorkingMemory) != 10 {
		t.Errorf("expected long strategy to retain all 10 post-horizon events, got %d", len(longBundle.Trajectory.WorkingMemory))
	}
	if len(longBundle.Workbench) != 1 || longBundle.Workbench[0].Path != "src/go.mod" {
		t.Errorf("expected long strategy to run EnrichBundle and attach src/go.mod, got %+v", longBundle.Workbench)
	}

	if !strings.HasPrefix(shortBundle.Rules.Persona, thinkstate.DefaultShortStrategyPreamble) {
		t.Errorf("expected short strategy Persona to start with prefix-safe preamble at token 0, got:\n%s", shortBundle.Rules.Persona)
	}
	if strings.HasPrefix(medBundle.Rules.Persona, thinkstate.DefaultShortStrategyPreamble) {
		t.Errorf("expected medium strategy Persona NOT to carry short preamble")
	}
}

func TestBundleAssembler_ProjectGraphData_MatchesAssembleFocusWithoutTouchingWorkspaceOrGitHead(t *testing.T) {
	ctx := context.Background()

	p1 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Explore storage architecture")
	p1.Tags = []string{"storage", "badger"}
	p1.Timestamp = time.Now().Add(-3 * time.Minute)

	m1 := thinkgraph.NewEvent(thinkgraph.EventModel, "Badger stores the read projection.")
	m1.Tags = []string{"cqrs"}
	m1.Timestamp = time.Now().Add(-2 * time.Minute)

	p2 := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Now add cursor pagination")
	p2.Tags = []string{"pagination"}
	p2.Timestamp = time.Now().Add(-1 * time.Minute)

	sticky := thinkgraph.DigestMeta{
		ID:       uuid.NewV7(),
		Summary:  "Sticky CQRS invariant",
		Tags:     []string{"invariant"},
		IsSticky: true,
	}
	time.Sleep(2 * time.Millisecond)
	dormantAuth := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Summary: "Auth token notes",
		Tags:    []string{"auth"},
	}
	time.Sleep(2 * time.Millisecond)
	storageDigest := thinkgraph.DigestMeta{
		ID:      uuid.NewV7(),
		Summary: "Storage shard rollover",
		Tags:    []string{"storage"},
	}

	repo := &baMockGraphRepo{
		nodes: []thinkgraph.Node{
			{Event: p1},
			{Event: m1},
			{Event: p2},
		},
		digests: []thinkgraph.DigestMeta{sticky, dormantAuth, storageDigest},
	}

	var headCalls atomic.Int32
	var fsCalls atomic.Int32
	assembler := bundle.NewBundleAssemblerWithWorkspaceFS(
		nil,
		repo,
		thinkgraph.NewContextProjecter(),
		config.NewRegistry(),
		"/nonexistent-root",
		func(string) workbench.WorkspaceFS {
			fsCalls.Add(1)
			return workbench.New("/nonexistent-root")
		},
	)
	assembler.SetHeadResolver(func(context.Context, string) string {
		headCalls.Add(1)
		return "sha-should-not-be-queried"
	})

	addr := &thinkgraph.ChatAddress{ChatID: "chat-proj", ProjectID: "golang"}

	projected, err := assembler.ProjectGraphData(ctx, addr, uuid.Nil(), 2)
	if err != nil {
		t.Fatalf("ProjectGraphData failed: %v", err)
	}
	if headCalls.Load() != 0 || fsCalls.Load() != 0 {
		t.Fatalf("expected 0 HeadResolver and 0 WorkspaceFS calls during ProjectGraphData, got head=%d fs=%d", headCalls.Load(), fsCalls.Load())
	}
	if len(projected.Timeline) != 3 {
		t.Errorf("expected all 3 post-horizon events retained in projected.Timeline, got %d", len(projected.Timeline))
	}

	// Verify exact Focus & Digests parity against full Assemble with FocusDepth=2
	cfg := thinkstate.Config{
		Name:   "golang",
		Memory: thinkstate.MemoryConfig{FocusDepth: 2},
	}
	cfg.ApplyDefaults()
	space := &countingMapbookSpace{cfg: cfg}

	_, assembledGraphData, err := assembler.Assemble(ctx, addr, uuid.Nil(), uuid.Nil(), "golang", space)
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	if space.calls.Load() != 1 {
		t.Fatalf("expected full Assemble to invoke Mapbook once, got %d", space.calls.Load())
	}

	if !slices.Equal(projected.Focus.PrimaryFocus, assembledGraphData.Focus.PrimaryFocus) ||
		!slices.Equal(projected.Focus.RelatedContext, assembledGraphData.Focus.RelatedContext) ||
		!slices.Equal(projected.Focus.DormantLenses, assembledGraphData.Focus.DormantLenses) {
		t.Errorf("Focus mismatch:\nProjectGraphData=%+v\nAssemble=%+v", projected.Focus, assembledGraphData.Focus)
	}
	if len(projected.Digests) != len(assembledGraphData.Digests) {
		t.Errorf("Digests count mismatch: ProjectGraphData=%d Assemble=%d", len(projected.Digests), len(assembledGraphData.Digests))
	}
}