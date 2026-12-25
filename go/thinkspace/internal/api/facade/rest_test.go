package facade_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"uuid"

	"google.golang.org/protobuf/encoding/protojson"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/api/facade"
	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

func TestRESTCodecs_ConfigReposChatsSettingsAndShortcuts(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	// 1. AppConfig
	cfgBytes, err := facade.MarshalRESTAppConfig(thinkspace.AppConfig{
		SupportedThinkStates: []string{"golang", "concept"},
	})
	if err != nil {
		t.Fatalf("MarshalRESTAppConfig failed: %v", err)
	}
	var pbCfg pb.AppConfig
	if err := strict.Unmarshal(cfgBytes, &pbCfg); err != nil {
		t.Fatalf("strict AppConfig unmarshal failed: %v", err)
	}
	cfgRound, err := facade.UnmarshalRESTAppConfig(cfgBytes)
	if err != nil || len(cfgRound.SupportedThinkStates) != 2 || cfgRound.SupportedThinkStates[1] != "concept" {
		t.Errorf("unexpected AppConfig round-trip: %+v (err=%v)", cfgRound, err)
	}

	// 2. SourceRoot, SourceRootList, UpdateSourceRootRequest, and legacy RepoMount
	srcRoot := thinkspace.SourceRoot{
		ID:            "ng-ui",
		Name:          "Angular Frontend",
		Runtime:       thinkstate.RuntimeContainer,
		RepoURL:       "https://github.com/org/ng-ui.git",
		DefaultBranch: "main",
		ThinkStates:   []string{"typescript", "angular"},
	}
	rootBytes, err := facade.MarshalRESTSourceRoot(srcRoot)
	if err != nil {
		t.Fatalf("MarshalRESTSourceRoot failed: %v", err)
	}
	var pbRoot pb.SourceRoot
	if err := strict.Unmarshal(rootBytes, &pbRoot); err != nil {
		t.Fatalf("strict SourceRoot unmarshal failed: %v", err)
	}
	gotRoot, err := facade.UnmarshalRESTSourceRoot(rootBytes)
	if err != nil ||
		gotRoot.ID != "ng-ui" ||
		gotRoot.Runtime != thinkstate.RuntimeContainer ||
		!slices.Equal(gotRoot.ThinkStates, []string{"typescript", "angular"}) {
		t.Errorf("unexpected SourceRoot round-trip: %+v (err=%v)", gotRoot, err)
	}

	rootListBytes, err := facade.MarshalRESTSourceRootList([]thinkspace.SourceRoot{{ID: "main"}, srcRoot})
	if err != nil {
		t.Fatalf("MarshalRESTSourceRootList failed: %v", err)
	}
	gotRoots, err := facade.UnmarshalRESTSourceRootList(rootListBytes)
	if err != nil || len(gotRoots) != 2 || gotRoots[0].ID != "main" || gotRoots[1].ID != "ng-ui" {
		t.Errorf("unexpected SourceRootList round-trip: %+v (err=%v)", gotRoots, err)
	}

	newName := "Updated UI Root"
	updRootBytes, err := facade.MarshalRESTUpdateSourceRootRequest(facade.UpdateSourceRootInput{
		Name:               &newName,
		Runtime:            thinkstate.RuntimeLocal,
		ThinkStates:        []string{"typescript"},
		ReplaceThinkStates: true,
	})
	if err != nil {
		t.Fatalf("MarshalRESTUpdateSourceRootRequest failed: %v", err)
	}
	gotUpdRoot, err := facade.UnmarshalRESTUpdateSourceRootRequest(updRootBytes)
	if err != nil || gotUpdRoot.Name == nil || *gotUpdRoot.Name != newName || gotUpdRoot.Runtime != thinkstate.RuntimeLocal || !gotUpdRoot.ReplaceThinkStates {
		t.Errorf("unexpected UpdateSourceRootRequest round-trip: %+v (err=%v)", gotUpdRoot, err)
	}

	mount := workbench.RepoMount{
		Name:          "go-server",
		RepoURL:       "https://github.com/org/go-server.git",
		DefaultBranch: "main",
		ThinkState:    "golang",
	}
	mountBytes, err := facade.MarshalRESTRepoMount(mount)
	if err != nil {
		t.Fatalf("MarshalRESTRepoMount failed: %v", err)
	}
	if strings.Contains(string(mountBytes), "repo_url") {
		t.Errorf("expected camelCase repoUrl, got: %s", string(mountBytes))
	}
	gotMount, err := facade.UnmarshalRESTRepoMount(mountBytes)
	if err != nil || gotMount != mount {
		t.Errorf("unexpected RepoMount round-trip: %+v (err=%v)", gotMount, err)
	}

	listBytes, err := facade.MarshalRESTRepoMountList([]workbench.RepoMount{mount})
	if err != nil {
		t.Fatalf("MarshalRESTRepoMountList failed: %v", err)
	}
	gotList, err := facade.UnmarshalRESTRepoMountList(listBytes)
	if err != nil || len(gotList) != 1 || gotList[0] != mount {
		t.Errorf("unexpected RepoMountList round-trip: %+v (err=%v)", gotList, err)
	}

	// 3. ChatMeta, ChatMetaList & CreateChatRequest (with sourceRoot + activeThinkState + focusPrompt)
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	chatMeta := thinkspace.ChatMeta{
		ID:               "shuruppak-edition",
		Name:             "Instructions of Shuruppak",
		CreatedAt:        now,
		SourceRoot:       "ng-ui",
		ActiveThinkState: "concept",
		ActiveBranch:     "main",
	}
	chatBytes, err := facade.MarshalRESTChatMeta(chatMeta)
	if err != nil {
		t.Fatalf("MarshalRESTChatMeta failed: %v", err)
	}
	if !strings.Contains(string(chatBytes), `"createdAt"`) || !strings.Contains(string(chatBytes), `"sourceRoot"`) {
		t.Errorf("expected camelCase createdAt & sourceRoot on wire, got: %s", string(chatBytes))
	}
	gotChat, err := facade.UnmarshalRESTChatMeta(chatBytes)
	if err != nil || gotChat.ID != chatMeta.ID || gotChat.SourceRoot != "ng-ui" || !gotChat.CreatedAt.Equal(now) {
		t.Errorf("unexpected ChatMeta round-trip: %+v (err=%v)", gotChat, err)
	}

	chatListBytes, err := facade.MarshalRESTChatMetaList([]thinkspace.ChatMeta{chatMeta})
	if err != nil {
		t.Fatalf("MarshalRESTChatMetaList failed: %v", err)
	}
	gotChats, err := facade.UnmarshalRESTChatMetaList(chatListBytes)
	if err != nil || len(gotChats) != 1 || gotChats[0].Name != "Instructions of Shuruppak" {
		t.Errorf("unexpected ChatMetaList round-trip: %+v (err=%v)", gotChats, err)
	}

	if emptyName, err := facade.UnmarshalRESTCreateChatRequest(nil); err != nil || emptyName != "" {
		t.Errorf("expected empty CreateChatRequest body to return '', got %q (err=%v)", emptyName, err)
	}
	if reqName, err := facade.UnmarshalRESTCreateChatRequest([]byte(`{"name":"Hurrian Hymn"}`)); err != nil || reqName != "Hurrian Hymn" {
		t.Errorf("unexpected CreateChatRequest decode: %q (err=%v)", reqName, err)
	}
	chatOpts, err := facade.UnmarshalRESTCreateChatOptions([]byte(`{"name":"Angular UI","sourceRoot":"ng-ui","activeThinkState":"typescript","focusPrompt":"Place components in libs/llm/ui"}`))
	if err != nil || chatOpts.SourceRoot != "ng-ui" || chatOpts.ActiveThinkState != "typescript" || chatOpts.FocusPrompt != "Place components in libs/llm/ui" {
		t.Errorf("unexpected CreateChatOptions decode: %+v (err=%v)", chatOpts, err)
	}

	// 4. SpaceSettings
	settings := thinkspace.SpaceSettings{
		ReviewPolicy:              thinkspace.ReviewPolicySettings{Active: true, MinTokens: 250, IncludePersona: true},
		WorkerReviewPolicy:        thinkspace.ReviewPolicySettings{Active: false, MinTokens: 100},
		Bundle:                    thinkspace.BundleSettings{MaxWorkingMemoryEvents: 40, IncludeMapbookOnBoot: true},
		LLMFallback:               thinkspace.LLMFallbackSettings{Policy: "lease", Until: "2026-12-09T00:00:00Z"},
		AllowGuidedEpic:           true,
		AllowAgenticEpic:          true,
		GuidedAutoContinueSeconds: 180,
		ChallengeTrigger:          "auto_before_review",
		ChallengeRetention:        "ephemeral",
		ImagePolicy:               thinkspace.PullOnApprove,
	}
	settingsBytes, err := facade.MarshalRESTSpaceSettings(settings)
	if err != nil {
		t.Fatalf("MarshalRESTSpaceSettings failed: %v", err)
	}
	var pbSettings pb.SpaceSettings
	if err := strict.Unmarshal(settingsBytes, &pbSettings); err != nil {
		t.Fatalf("strict SpaceSettings unmarshal failed: %v", err)
	}
	gotSettings, err := facade.UnmarshalRESTSpaceSettings(settingsBytes)
	if err != nil || gotSettings != settings {
		t.Errorf("SpaceSettings round-trip mismatch:\ngot:  %+v\nwant: %+v\nerr:  %v", gotSettings, settings, err)
	}

	// 5. SpaceShortcutsCatalog
	catalog := facade.SpaceShortcutsCatalog{
		SourceRoot:                "ng-ui",
		ThinkState:                "golang",
		HasChatRole:               true,
		SupportsChallenge:         true,
		DefaultChallengeTrigger:   "on_demand",
		DefaultChallengeRetention: "keep_on_fix",
		Shortcuts: []thinkstate.ShortcutConfig{
			{ID: "audit", Slash: "/audit", Label: "Audit", Role: "manager", Flow: "guided_epic", Prompt: "Audit code"},
		},
		Commands: []flows.SlashCommand{
			{
				ID:           "role:architect",
				Slash:        "/architect",
				Aliases:      []string{"/plan"},
				Label:        "Architect",
				Description:  "Lead Architect",
				Kind:         flows.SlashKindMode,
				RoleOverride: "manager",
				RequireArg:   true,
			},
		},
	}
	catBytes, err := facade.MarshalRESTSpaceShortcuts(catalog)
	if err != nil {
		t.Fatalf("MarshalRESTSpaceShortcuts failed: %v", err)
	}
	var pbCat pb.SpaceShortcutsCatalog
	if err := strict.Unmarshal(catBytes, &pbCat); err != nil {
		t.Fatalf("strict SpaceShortcutsCatalog unmarshal failed: %v", err)
	}
	gotCat, err := facade.UnmarshalRESTSpaceShortcuts(catBytes)
	if err != nil ||
		gotCat.SourceRoot != "ng-ui" ||
		gotCat.ThinkState != "golang" ||
		!gotCat.SupportsChallenge ||
		len(gotCat.Shortcuts) != 1 ||
		len(gotCat.Commands) != 1 ||
		gotCat.Commands[0].Aliases[0] != "/plan" {
		t.Errorf("unexpected SpaceShortcutsCatalog round-trip: %+v (err=%v)", gotCat, err)
	}
}

func TestRESTCodecs_GraphDigestsLensesWorkbenchAndRecipes(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	// 1. GraphEvents, Digests, Lenses & Event Mutations
	ev := thinkgraph.NewEvent(thinkgraph.EventPrompt, "Translate Shuruppak")
	node := thinkgraph.Node{Event: ev}

	evBytes, err := facade.MarshalRESTGraphEvents([]thinkgraph.Node{node})
	if err != nil {
		t.Fatalf("MarshalRESTGraphEvents failed: %v", err)
	}
	var pbEvList pb.GraphEventList
	if err := strict.Unmarshal(evBytes, &pbEvList); err != nil || len(pbEvList.Events) != 1 {
		t.Fatalf("strict GraphEventList unmarshal failed: %+v (err=%v)", &pbEvList, err)
	}

	digest := thinkgraph.DigestMeta{
		ID:               uuid.NewV7(),
		Title:            "Sumerian Wisdom Literature",
		Summary:          "Early Dynastic IIIa Abu Salabikh witnesses.",
		IsSticky:         true,
		Tags:             []string{"sumerian", "shuruppak"},
		SummarizedEvents: []uuid.UUID{ev.ID},
	}
	digListBytes, err := facade.MarshalRESTDigestList([]thinkgraph.DigestMeta{digest})
	if err != nil {
		t.Fatalf("MarshalRESTDigestList failed: %v", err)
	}
	var pbDigList pb.DigestList
	if err := strict.Unmarshal(digListBytes, &pbDigList); err != nil ||
		len(pbDigList.Digests) != 1 ||
		!pbDigList.Digests[0].IsSticky ||
		pbDigList.Digests[0].Kind != pb.DigestKind_DIGEST_KIND_MAIN {
		t.Fatalf("strict DigestList unmarshal failed: %+v (err=%v)", &pbDigList, err)
	}

	patchDig, err := facade.UnmarshalRESTPatchDigestRequest([]byte(`{"isSticky":false,"title":"Updated Chapter"}`))
	if err != nil || patchDig.IsSticky == nil || *patchDig.IsSticky || patchDig.Title == nil || *patchDig.Title != "Updated Chapter" {
		t.Errorf("unexpected PatchDigestInput: %+v (err=%v)", patchDig, err)
	}

	pinReq, err := facade.UnmarshalRESTPinEventRequest([]byte(`{"pinUi":true,"pinContext":false}`))
	if err != nil || pinReq.PinUI == nil || !*pinReq.PinUI || pinReq.PinContext == nil || *pinReq.PinContext {
		t.Errorf("unexpected PinEventInput: %+v (err=%v)", pinReq, err)
	}

	if updContent, err := facade.UnmarshalRESTUpdateEventRequest([]byte(`{"content":"Amended text"}`)); err != nil || updContent != "Amended text" {
		t.Errorf("unexpected UpdateEventRequest: %q (err=%v)", updContent, err)
	}

	if detReason, err := facade.UnmarshalRESTDetachEventRequest([]byte(`{"reason":"noise"}`)); err != nil || detReason != "noise" {
		t.Errorf("unexpected DetachEventRequest: %q (err=%v)", detReason, err)
	}

	sc := thinkgraph.SpaceContext{ID: uuid.NewV7(), Content: "Preserve cuneiform Unicode", Tags: []string{"sumerian"}}
	lensBytes, err := facade.MarshalRESTLensResult("sumerian", thinkgraph.LensResult{
		Nodes:         []thinkgraph.Node{node},
		Digests:       []thinkgraph.DigestMeta{digest},
		SpaceContexts: []thinkgraph.SpaceContext{sc},
	})
	if err != nil {
		t.Fatalf("MarshalRESTLensResult failed: %v", err)
	}
	var pbLens pb.LensResult
	if err := strict.Unmarshal(lensBytes, &pbLens); err != nil ||
		pbLens.Tag != "sumerian" ||
		len(pbLens.Events) != 1 ||
		len(pbLens.Digests) != 1 ||
		len(pbLens.SpaceContexts) != 1 {
		t.Fatalf("strict LensResult unmarshal failed: %+v (err=%v)", &pbLens, err)
	}

	// 2. Workbench Status, Tree, FilePreview & CandidateDiff (including explicit SourceRoot)
	wbStatusBytes, err := facade.MarshalRESTWorkbenchStatusForRoot("ng-ui", workbench.Status{
		BaseBranch:         "main",
		CurrentRef:         "candidate/cand-1",
		IsPreview:          true,
		PreviewCandidateID: "cand-1",
		Branches:           []string{"main"},
		ActiveCandidates:   []string{"cand-1"},
		Proposals:          []workbench.ProposalRecord{{CandidateID: "cand-0", Status: "accepted", CommitSHA: "abc", Message: "feat"}},
		Heads:              map[string]string{"ng-ui": "abc123"},
	})
	if err != nil {
		t.Fatalf("MarshalRESTWorkbenchStatusForRoot failed: %v", err)
	}
	var pbWBStatus pb.WorkbenchStatus
	if err := strict.Unmarshal(wbStatusBytes, &pbWBStatus); err != nil ||
		pbWBStatus.SourceRoot != "ng-ui" ||
		!pbWBStatus.IsPreview ||
		len(pbWBStatus.Proposals) != 1 ||
		pbWBStatus.Proposals[0].Status != pb.ProposalStatus_PROPOSAL_STATUS_ACCEPTED {
		t.Fatalf("strict WorkbenchStatus unmarshal failed: %+v (err=%v)", &pbWBStatus, err)
	}

	wbTreeBytes, err := facade.MarshalRESTWorkbenchTreeForRoot("ng-ui", "main", []workbench.TreeEntry{
		{Path: "sumerian/part-1.md", Name: "part-1.md", IsDir: false, SizeBytes: 4096},
	})
	if err != nil {
		t.Fatalf("MarshalRESTWorkbenchTreeForRoot failed: %v", err)
	}
	var pbTree pb.WorkbenchTree
	if err := strict.Unmarshal(wbTreeBytes, &pbTree); err != nil || pbTree.SourceRoot != "ng-ui" || len(pbTree.Entries) != 1 || pbTree.Entries[0].SizeBytes != 4096 {
		t.Fatalf("strict WorkbenchTree unmarshal failed: %+v (err=%v)", &pbTree, err)
	}

	diffBytes, err := facade.MarshalRESTCandidateDiffForRoot("ng-ui", "cand-1", "main", "+line", []workbench.FileChangeRef{
		{Path: "sumerian/part-1.md", OldPath: "draft.md", Status: "renamed", Additions: 10, Deletions: 1},
	})
	if err != nil {
		t.Fatalf("MarshalRESTCandidateDiffForRoot failed: %v", err)
	}
	var pbDiff pb.CandidateDiffResponse
	if err := strict.Unmarshal(diffBytes, &pbDiff); err != nil ||
		pbDiff.SourceRoot != "ng-ui" ||
		len(pbDiff.Files) != 1 ||
		pbDiff.Files[0].OldPath != "draft.md" ||
		pbDiff.Files[0].Status != pb.FileChangeStatus_FILE_CHANGE_STATUS_RENAMED {
		t.Fatalf("strict CandidateDiffResponse unmarshal failed: %+v (err=%v)", &pbDiff, err)
	}

	// 3. Context Recipes (Sent, Compare & List)
	rec := cognition.ContextRecipe{
		ID:             uuid.NewV7(),
		TargetNodeID:   uuid.NewV7(),
		CatalystNodeID: ev.ID,
		SubGraphName:   "main",
		Role:           "manager",
		Model:          "gemini-4-carbon",
		ThinkState:     "concept",
		ConfigScope:    "space",
		CreatedAt:      time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
		TokenSummary:   cognition.RecipeTokenSummary{TotalTokens: 420},
	}
	bundle := cognition.ThinkBundle{
		Rules:   cognition.SystemRules{Persona: "Sumerian philologist"},
		Mapbook: cognition.Mapbook{Maps: map[string]string{"Conceptual": "Abu Salabikh"}},
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{ID: ev.ID, Role: "user", Content: "Translate"},
		},
	}
	cmpBytes, err := facade.MarshalRESTRecipeComparison(
		rec,
		bundle,
		bundle,
		cognition.ContextDelta{Identical: true},
		"space",
		"sha-1",
	)
	if err != nil {
		t.Fatalf("MarshalRESTRecipeComparison failed: %v", err)
	}
	var pbCmp pb.RecipeInspectionResponse
	if err := strict.Unmarshal(cmpBytes, &pbCmp); err != nil ||
		pbCmp.Mode != pb.RecipeInspectionMode_RECIPE_INSPECTION_MODE_COMPARE ||
		pbCmp.CurrentConfigScope != pb.ConfigScope_CONFIG_SCOPE_SPACE ||
		!pbCmp.GetDelta().GetIdentical() {
		t.Fatalf("strict RecipeInspectionResponse unmarshal failed: %+v (err=%v)", &pbCmp, err)
	}

	recListBytes, err := facade.MarshalRESTContextRecipeList([]cognition.ContextRecipe{rec})
	if err != nil {
		t.Fatalf("MarshalRESTContextRecipeList failed: %v", err)
	}
	var pbRecList pb.ContextRecipeList
	if err := strict.Unmarshal(recListBytes, &pbRecList); err != nil || len(pbRecList.Recipes) != 1 {
		t.Fatalf("strict ContextRecipeList unmarshal failed: %+v (err=%v)", &pbRecList, err)
	}
}

func TestRESTCodecs_ModePresetsAndCachedRecipeMetrics(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	cat := facade.SpaceShortcutsCatalog{
		SourceRoot:  "main",
		ThinkState:  "golang",
		HasChatRole: true,
		ModePresets: []facade.ComposerModePreset{
			{ID: "auto", Label: "Auto", DefaultStrategy: "auto"},
			{ID: "chat", Label: "Chat", Role: "chat", Model: "gemini-4-neon", Thinking: "low", DefaultStrategy: "medium"},
			{ID: "architect", Label: "Architect", Role: "manager", Model: "gemini-4-carbon", Thinking: "high", DefaultStrategy: "long"},
		},
	}
	catBytes, err := facade.MarshalRESTSpaceShortcuts(cat)
	if err != nil {
		t.Fatalf("MarshalRESTSpaceShortcuts failed: %v", err)
	}
	var pbCat pb.SpaceShortcutsCatalog
	if err := strict.Unmarshal(catBytes, &pbCat); err != nil {
		t.Fatalf("strict SpaceShortcutsCatalog decode failed: %v", err)
	}
	gotCat, err := facade.UnmarshalRESTSpaceShortcuts(catBytes)
	if err != nil || len(gotCat.ModePresets) != 3 || gotCat.ModePresets[2].Model != "gemini-4-carbon" || gotCat.ModePresets[2].DefaultStrategy != "long" {
		t.Errorf("unexpected ModePresets round-trip: %+v (err=%v)", gotCat.ModePresets, err)
	}

	rec := cognition.ContextRecipe{
		ID:               uuid.NewV7(),
		TargetNodeID:     uuid.NewV7(),
		SubGraphName:     "main",
		Role:             "manager",
		Model:            "gemini-4-carbon",
		Thinking:         "high",
		ContextStrategy:  "long",
		ThinkState:       "golang",
		DroppedDigestIDs: []uuid.UUID{uuid.NewV7()},
		CreatedAt:        time.Now().UTC(),
		TokenSummary: cognition.RecipeTokenSummary{
			StableMemoryTokens: 120,
			RecalledTokens:     240,
			LongTermTokens:     360,
			PromptTokens:       6100,
			CachedTokens:       4900,
			ThoughtsTokens:     180,
			OutputTokens:       90,
			TotalTokens:        950,
		},
	}
	bundle := cognition.ThinkBundle{
		ContextStrategy: "long",
		Trajectory: cognition.Trajectory{
			StableMemory:   []string{"Sticky rule"},
			RecalledMemory: []string{"Tail recall"},
			Catalyst:       cognition.TrajectoryEvent{Role: "user", Content: "Build"},
		},
	}
	sentBytes, err := facade.MarshalRESTRecipeSent(rec, bundle)
	if err != nil {
		t.Fatalf("MarshalRESTRecipeSent failed: %v", err)
	}
	var pbSent pb.RecipeInspectionResponse
	if err := strict.Unmarshal(sentBytes, &pbSent); err != nil {
		t.Fatalf("strict RecipeInspectionResponse decode failed: %v", err)
	}
	if pbSent.GetRecipe().GetContextStrategy() != "long" ||
		pbSent.GetRecipe().GetThinking() != "high" ||
		pbSent.GetRecipe().GetTokenSummary().GetCachedTokens() != 4900 ||
		len(pbSent.GetRecipe().GetDroppedDigestIds()) != 1 ||
		len(pbSent.GetAsSent().GetStableMemory()) != 1 ||
		len(pbSent.GetAsSent().GetRecalledMemory()) != 1 {
		t.Errorf("unexpected serialized recipe/bundle fields: %+v", &pbSent)
	}
}

func TestRESTCodecs_SpaceModelsCatalogAndRecipeRoutingProvenance(t *testing.T) {
	strict := protojson.UnmarshalOptions{DiscardUnknown: false}

	modelsCat := facade.SpaceModelsCatalog{
		DefaultRouter: "deterministic",
		AvailableModels: []thinkstate.AvailableModel{
			{ID: "chat", Family: "gemini", Name: "gemini-4-neon", Description: "Balanced chat"},
			{ID: "deep", Family: "gemini", Name: "gemini-4-carbon", Description: "Deep architect"},
			{ID: "fast", Family: "gemini", Name: "gemini-4-helium", Description: "Fast worker"},
		},
	}
	catBytes, err := facade.MarshalRESTSpaceModels(modelsCat)
	if err != nil {
		t.Fatalf("MarshalRESTSpaceModels failed: %v", err)
	}
	var pbCat pb.SpaceModelsCatalog
	if err := strict.Unmarshal(catBytes, &pbCat); err != nil {
		t.Fatalf("strict SpaceModelsCatalog decode failed: %v", err)
	}
	gotCat, err := facade.UnmarshalRESTSpaceModels(catBytes)
	if err != nil ||
		gotCat.DefaultRouter != "deterministic" ||
		len(gotCat.AvailableModels) != 3 ||
		gotCat.AvailableModels[0].ID != "chat" ||
		gotCat.AvailableModels[0].Name != "gemini-4-neon" {
		t.Errorf("unexpected SpaceModelsCatalog round-trip: %+v (err=%v)", gotCat, err)
	}

	rec := cognition.ContextRecipe{
		ID:               uuid.NewV7(),
		TargetNodeID:     uuid.NewV7(),
		SubGraphName:     "main",
		Role:             "chat",
		Intention:        "simple_chat",
		Model:            "gemini-4-neon",
		Thinking:         "low",
		ContextStrategy:  "medium",
		RouterMode:       "deterministic",
		RoutingReason:    "warm workspace prefix active",
		CacheAffinityHit: true,
		ThinkState:       "golang",
		CreatedAt:        time.Now().UTC(),
	}
	sentBytes, err := facade.MarshalRESTRecipeSent(rec, cognition.ThinkBundle{})
	if err != nil {
		t.Fatalf("MarshalRESTRecipeSent failed: %v", err)
	}
	var pbSent pb.RecipeInspectionResponse
	if err := strict.Unmarshal(sentBytes, &pbSent); err != nil {
		t.Fatalf("strict RecipeInspectionResponse decode failed: %v", err)
	}
	gotRec := pbSent.GetRecipe()
	if gotRec.GetIntention() != "simple_chat" ||
		gotRec.GetRouterMode() != "deterministic" ||
		gotRec.GetRoutingReason() != "warm workspace prefix active" ||
		!gotRec.GetCacheAffinityHit() {
		t.Errorf("unexpected serialized routing provenance on ContextRecipe: %+v", gotRec)
	}
}