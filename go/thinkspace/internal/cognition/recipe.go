package cognition

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"uuid"
)

// BlobStore defines content-addressed storage for deduplicated text artifacts
// (personas, raw YAML configs, mapbook layers, synthetic worker digests, and workbench snapshots).
type BlobStore interface {
	PutBlob(content string) (string, error)
	GetBlob(sha string) (string, error)
}

// RecipeTurnMeta supplies turn-level provenance attached to a ContextRecipe.
type RecipeTurnMeta struct {
	TargetNodeID     uuid.UUID
	CatalystNodeID   uuid.UUID
	SubGraphName     string
	Role             string
	Intention        string
	ModelFamily      string
	Model            string
	Thinking         string
	ContextStrategy  string
	RouterMode       string
	RoutingReason    string
	CacheAffinityHit bool
	ThinkState       string
	ConfigScope      string
	ConfigRawYAML    string
	Iteration        int
	AsOfUnixNano     int64
	DigestionHorizon uuid.UUID
	WorkbenchHeads   map[string]string
	PrimaryFocus     []string
	RelatedContext   []string
	DormantLenses    []string
	DigestIDs        []uuid.UUID
	SpaceContextIDs  []uuid.UUID
	WorkingNodeIDs   []uuid.UUID
	DroppedDigestIDs []uuid.UUID
	DroppedNodeIDs   []uuid.UUID
	DroppedFilePaths []string
	PromptTokens     int
	CachedTokens     int
	ThoughtsTokens   int
	OutputTokens     int
}

// RecipeTrajectoryItem records a single working-memory beat, catalyst, or in-turn tool exchange in a ContextRecipe.
type RecipeTrajectoryItem struct {
	EventID      uuid.UUID           `json:"event_id,omitempty"`
	Role         string              `json:"role"`
	BlobSHA      string              `json:"blob_sha,omitempty"`
	TokenCount   int                 `json:"token_count"`
	ToolCall     *ToolCallRecord     `json:"tool_call,omitempty"`
	ToolResponse *ToolResponseRecord `json:"tool_response,omitempty"`
}

// RecipeFileItem records a materialized workbench file included in a ThinkBundle.
type RecipeFileItem struct {
	Path       string `json:"path"`
	BlobSHA    string `json:"blob_sha"`
	TokenCount int    `json:"token_count"`
}

// RecipeLayerItem records a compiled Mapbook layer included in a ThinkBundle.
type RecipeLayerItem struct {
	Layer      string `json:"layer"`
	BlobSHA    string `json:"blob_sha"`
	TokenCount int    `json:"token_count"`
}

// RecipeTokenSummary breaks down estimated token consumption across bundle sections
// alongside optional provider-reported prompt, cached-prefix, reasoning, and output counts.
type RecipeTokenSummary struct {
	RulesTokens        int `json:"rules_tokens"`
	MapbookTokens      int `json:"mapbook_tokens"`
	StableMemoryTokens int `json:"stable_memory_tokens,omitempty"`
	RecalledTokens     int `json:"recalled_tokens,omitempty"`
	LongTermTokens     int `json:"long_term_tokens"`
	WorkingMemTokens   int `json:"working_mem_tokens"`
	CatalystTokens     int `json:"catalyst_tokens"`
	InTurnTokens       int `json:"in_turn_tokens,omitempty"`
	WorkbenchTokens    int `json:"workbench_tokens"`
	TotalTokens        int `json:"total_tokens"`
	PromptTokens       int `json:"prompt_tokens,omitempty"`
	CachedTokens       int `json:"cached_tokens,omitempty"`
	ThoughtsTokens     int `json:"thoughts_tokens,omitempty"`
	OutputTokens       int `json:"output_tokens,omitempty"`
}

// ContextRecipe is a compact, deterministic manifest describing the exact inputs
// compiled into a ThinkBundle at dispatch time (T_sent).
type ContextRecipe struct {
	ID               uuid.UUID `json:"id"`
	TargetNodeID     uuid.UUID `json:"target_node_id"`
	CatalystNodeID   uuid.UUID `json:"catalyst_node_id,omitempty"`
	SubGraphName     string    `json:"subgraph_name"`
	Role             string    `json:"role"`
	Intention        string    `json:"intention,omitempty"`
	ModelFamily      string    `json:"model_family,omitempty"`
	Model            string    `json:"model"`
	Thinking         string    `json:"thinking,omitempty"`
	ContextStrategy  string    `json:"context_strategy,omitempty"`
	RouterMode       string    `json:"router_mode,omitempty"`
	RoutingReason    string    `json:"routing_reason,omitempty"`
	CacheAffinityHit bool      `json:"cache_affinity_hit,omitempty"`
	ThinkState       string    `json:"think_state"`
	ConfigScope      string    `json:"config_scope,omitempty"`
	ConfigBlobSHA    string    `json:"config_blob_sha,omitempty"`
	Iteration        int       `json:"iteration"`
	CreatedAt        time.Time `json:"created_at"`
	AsOfUnixNano     int64     `json:"as_of_unix_nano"`
	DigestionHorizon uuid.UUID `json:"digestion_horizon,omitempty"`

	WorkbenchHeads map[string]string `json:"workbench_heads,omitempty"`

	PrimaryFocus   []string `json:"primary_focus,omitempty"`
	RelatedContext []string `json:"related_context,omitempty"`
	DormantLenses  []string `json:"dormant_lenses,omitempty"`
	ActiveTags     []string `json:"active_tags,omitempty"`

	PersonaBlobSHA string            `json:"persona_blob_sha,omitempty"`
	FormatBlobSHA  string            `json:"format_blob_sha,omitempty"`
	MapbookLayers  []RecipeLayerItem `json:"mapbook_layers,omitempty"`

	DigestIDs          []uuid.UUID `json:"digest_ids,omitempty"`
	SpaceContextIDs    []uuid.UUID `json:"space_context_ids,omitempty"`
	HasMemoryPartition bool        `json:"has_memory_partition,omitempty"`
	StableMemorySHAs   []string    `json:"stable_memory_shas,omitempty"`
	RecalledMemorySHAs []string    `json:"recalled_memory_shas,omitempty"`
	LongTermSHAs       []string    `json:"long_term_shas,omitempty"`

	WorkingNodeIDs []uuid.UUID            `json:"working_node_ids,omitempty"`
	WorkingMemory  []RecipeTrajectoryItem `json:"working_memory,omitempty"`
	Catalyst       RecipeTrajectoryItem   `json:"catalyst"`
	InTurnEvents   []RecipeTrajectoryItem `json:"in_turn_events,omitempty"`

	WorkbenchFiles   []RecipeFileItem `json:"workbench_files,omitempty"`
	ContextSources   []ContextSource  `json:"context_sources,omitempty"`
	DroppedDigestIDs []uuid.UUID      `json:"dropped_digest_ids,omitempty"`
	DroppedNodeIDs   []uuid.UUID      `json:"dropped_node_ids,omitempty"`
	DroppedFilePaths []string         `json:"dropped_file_paths,omitempty"`

	TokenSummary RecipeTokenSummary `json:"token_summary"`
}

// EstimateTextTokens returns the standard 4-chars-per-token estimate with a minimum of 1 for non-empty strings.
func EstimateTextTokens(text string) int {
	if len(text) == 0 {
		return 0
	}
	n := len(text) / 4
	if n == 0 {
		return 1
	}
	return n
}

func estimateTrajectoryEventTokens(ev TrajectoryEvent) int {
	tok := EstimateTextTokens(ev.Content)
	if ev.ToolCall != nil {
		rawArgs, _ := json.Marshal(ev.ToolCall.Args)
		callTok := EstimateTextTokens(ev.ToolCall.Name) + EstimateTextTokens(string(rawArgs))
		if callTok > tok {
			tok = callTok
		}
	}
	if ev.ToolResponse != nil {
		respTok := EstimateTextTokens(ev.ToolResponse.Name) + EstimateTextTokens(ev.ToolResponse.Output)
		if respTok > tok {
			tok = respTok
		}
	}
	return tok
}

func cloneToolCallRecord(tc *ToolCallRecord) *ToolCallRecord {
	if tc == nil {
		return nil
	}
	out := *tc
	if tc.Args != nil {
		out.Args = maps.Clone(tc.Args)
	}
	if tc.ThoughtSignature != nil {
		out.ThoughtSignature = slices.Clone(tc.ThoughtSignature)
	}
	return &out
}

func cloneToolResponseRecord(tr *ToolResponseRecord) *ToolResponseRecord {
	if tr == nil {
		return nil
	}
	out := *tr
	return &out
}

// HashTextSHA256 computes the hex-encoded SHA-256 digest of text, returning "" for empty strings.
func HashTextSHA256(text string) string {
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func putStringSliceBlobs(blobs BlobStore, items []string) ([]string, int, error) {
	if len(items) == 0 {
		return nil, 0, nil
	}
	shas := make([]string, 0, len(items))
	tokens := 0
	for _, item := range items {
		sha, err := blobs.PutBlob(item)
		if err != nil {
			return nil, 0, err
		}
		shas = append(shas, sha)
		tokens += EstimateTextTokens(item)
	}
	return shas, tokens, nil
}

func getStringSliceBlobs(blobs BlobStore, shas []string) ([]string, error) {
	if len(shas) == 0 {
		return nil, nil
	}
	items := make([]string, 0, len(shas))
	for _, sha := range shas {
		val, err := blobs.GetBlob(sha)
		if err != nil {
			return nil, err
		}
		items = append(items, val)
	}
	return items, nil
}

// BuildRecipeFromBundle stores all text components of bundle (plus optional raw config YAML)
// into blobs (deduplicated by SHA-256) and returns a compact ContextRecipe.
func BuildRecipeFromBundle(blobs BlobStore, meta RecipeTurnMeta, bundle ThinkBundle) (ContextRecipe, error) {
	if blobs == nil {
		return ContextRecipe{}, fmt.Errorf("blob store is nil")
	}

	now := time.Now().UTC()
	asOf := meta.AsOfUnixNano
	if asOf <= 0 {
		asOf = now.UnixNano()
	}

	configSHA, err := blobs.PutBlob(meta.ConfigRawYAML)
	if err != nil {
		return ContextRecipe{}, err
	}
	personaSHA, err := blobs.PutBlob(bundle.Rules.Persona)
	if err != nil {
		return ContextRecipe{}, err
	}
	formatSHA, err := blobs.PutBlob(bundle.Rules.FormattingConstraints)
	if err != nil {
		return ContextRecipe{}, err
	}
	rulesTokens := EstimateTextTokens(bundle.Rules.Persona) + EstimateTextTokens(bundle.Rules.FormattingConstraints)

	var layerNames []string
	for k := range bundle.Mapbook.Maps {
		layerNames = append(layerNames, k)
	}
	sort.Strings(layerNames)

	var mapbookLayers []RecipeLayerItem
	mapbookTokens := 0
	for _, layer := range layerNames {
		val := bundle.Mapbook.Maps[layer]
		sha, putErr := blobs.PutBlob(val)
		if putErr != nil {
			return ContextRecipe{}, putErr
		}
		tok := EstimateTextTokens(val)
		mapbookTokens += tok
		mapbookLayers = append(mapbookLayers, RecipeLayerItem{
			Layer:      layer,
			BlobSHA:    sha,
			TokenCount: tok,
		})
	}

	hasPartition := bundle.Trajectory.HasPartitionedMemory()
	var stableSHAs, recalledSHAs, ltmSHAs []string
	stableTokens, recalledTokens, ltmTokens := 0, 0, 0

	if hasPartition {
		stableSHAs, stableTokens, err = putStringSliceBlobs(blobs, bundle.Trajectory.StableMemory)
		if err != nil {
			return ContextRecipe{}, err
		}
		recalledSHAs, recalledTokens, err = putStringSliceBlobs(blobs, bundle.Trajectory.RecalledMemory)
		if err != nil {
			return ContextRecipe{}, err
		}
		if len(bundle.Trajectory.LongTermMemory) > 0 {
			ltmSHAs, ltmTokens, err = putStringSliceBlobs(blobs, bundle.Trajectory.LongTermMemory)
			if err != nil {
				return ContextRecipe{}, err
			}
		} else {
			ltmSHAs = make([]string, 0, len(stableSHAs)+len(recalledSHAs))
			ltmSHAs = append(ltmSHAs, stableSHAs...)
			ltmSHAs = append(ltmSHAs, recalledSHAs...)
			ltmTokens = stableTokens + recalledTokens
		}
	} else {
		ltmSHAs, ltmTokens, err = putStringSliceBlobs(blobs, bundle.Trajectory.LongTermMemory)
		if err != nil {
			return ContextRecipe{}, err
		}
	}

	var workingMem []RecipeTrajectoryItem
	workingTokens := 0
	for _, ev := range bundle.Trajectory.WorkingMemory {
		sha, putErr := blobs.PutBlob(ev.Content)
		if putErr != nil {
			return ContextRecipe{}, putErr
		}
		tok := EstimateTextTokens(ev.Content)
		workingTokens += tok
		workingMem = append(workingMem, RecipeTrajectoryItem{
			EventID:    ev.ID,
			Role:       ev.Role,
			BlobSHA:    sha,
			TokenCount: tok,
		})
	}

	catSHA, err := blobs.PutBlob(bundle.Trajectory.Catalyst.Content)
	if err != nil {
		return ContextRecipe{}, err
	}
	catTokens := EstimateTextTokens(bundle.Trajectory.Catalyst.Content)
	catID := bundle.Trajectory.Catalyst.ID
	if catID == uuid.Nil() {
		catID = meta.CatalystNodeID
	}
	catalystRef := RecipeTrajectoryItem{
		EventID:    catID,
		Role:       bundle.Trajectory.Catalyst.Role,
		BlobSHA:    catSHA,
		TokenCount: catTokens,
	}

	var inTurnItems []RecipeTrajectoryItem
	inTurnTokens := 0
	for _, ev := range bundle.Trajectory.InTurnEvents {
		sha, putErr := blobs.PutBlob(ev.Content)
		if putErr != nil {
			return ContextRecipe{}, putErr
		}
		var trCopy *ToolResponseRecord
		if ev.ToolResponse != nil {
			cp := *ev.ToolResponse
			if cp.Output != "" && cp.Output == ev.Content {
				cp.Output = ""
			}
			trCopy = &cp
		}
		tok := estimateTrajectoryEventTokens(ev)
		inTurnTokens += tok
		inTurnItems = append(inTurnItems, RecipeTrajectoryItem{
			EventID:      ev.ID,
			Role:         ev.Role,
			BlobSHA:      sha,
			TokenCount:   tok,
			ToolCall:     cloneToolCallRecord(ev.ToolCall),
			ToolResponse: trCopy,
		})
	}

	var wbFiles []RecipeFileItem
	wbTokens := 0
	for _, item := range bundle.Workbench {
		sha, putErr := blobs.PutBlob(item.Content)
		if putErr != nil {
			return ContextRecipe{}, putErr
		}
		tok := item.TokenCount
		if tok <= 0 && item.Content != "" {
			tok = EstimateTextTokens(item.Content)
		}
		wbTokens += tok
		wbFiles = append(wbFiles, RecipeFileItem{
			Path:       item.Path,
			BlobSHA:    sha,
			TokenCount: tok,
		})
	}

	var headsCopy map[string]string
	if len(meta.WorkbenchHeads) > 0 {
		headsCopy = maps.Clone(meta.WorkbenchHeads)
	}

	strategy := strings.TrimSpace(meta.ContextStrategy)
	if strategy == "" {
		strategy = strings.TrimSpace(bundle.ContextStrategy)
	}

	totalTokens := rulesTokens + mapbookTokens + ltmTokens + workingTokens + catTokens + inTurnTokens + wbTokens

	return ContextRecipe{
		ID:                 uuid.NewV7(),
		TargetNodeID:       meta.TargetNodeID,
		CatalystNodeID:     meta.CatalystNodeID,
		SubGraphName:       meta.SubGraphName,
		Role:               meta.Role,
		Intention:          strings.TrimSpace(meta.Intention),
		ModelFamily:        meta.ModelFamily,
		Model:              meta.Model,
		Thinking:           meta.Thinking,
		ContextStrategy:    strategy,
		RouterMode:         strings.TrimSpace(meta.RouterMode),
		RoutingReason:      strings.TrimSpace(meta.RoutingReason),
		CacheAffinityHit:   meta.CacheAffinityHit,
		ThinkState:         meta.ThinkState,
		ConfigScope:        meta.ConfigScope,
		ConfigBlobSHA:      configSHA,
		Iteration:          meta.Iteration,
		CreatedAt:          now,
		AsOfUnixNano:       asOf,
		DigestionHorizon:   meta.DigestionHorizon,
		WorkbenchHeads:     headsCopy,
		PrimaryFocus:       slices.Clone(meta.PrimaryFocus),
		RelatedContext:     slices.Clone(meta.RelatedContext),
		DormantLenses:      slices.Clone(meta.DormantLenses),
		ActiveTags:         slices.Clone(bundle.ActiveTags),
		PersonaBlobSHA:     personaSHA,
		FormatBlobSHA:      formatSHA,
		MapbookLayers:      mapbookLayers,
		DigestIDs:          slices.Clone(meta.DigestIDs),
		SpaceContextIDs:    slices.Clone(meta.SpaceContextIDs),
		HasMemoryPartition: hasPartition,
		StableMemorySHAs:   stableSHAs,
		RecalledMemorySHAs: recalledSHAs,
		LongTermSHAs:       ltmSHAs,
		WorkingNodeIDs:     slices.Clone(meta.WorkingNodeIDs),
		WorkingMemory:      workingMem,
		Catalyst:           catalystRef,
		InTurnEvents:       inTurnItems,
		WorkbenchFiles:     wbFiles,
		ContextSources:     slices.Clone(bundle.ContextSources),
		DroppedDigestIDs:   slices.Clone(meta.DroppedDigestIDs),
		DroppedNodeIDs:     slices.Clone(meta.DroppedNodeIDs),
		DroppedFilePaths:   slices.Clone(meta.DroppedFilePaths),
		TokenSummary: RecipeTokenSummary{
			RulesTokens:        rulesTokens,
			MapbookTokens:      mapbookTokens,
			StableMemoryTokens: stableTokens,
			RecalledTokens:     recalledTokens,
			LongTermTokens:     ltmTokens,
			WorkingMemTokens:   workingTokens,
			CatalystTokens:     catTokens,
			InTurnTokens:       inTurnTokens,
			WorkbenchTokens:    wbTokens,
			TotalTokens:        totalTokens,
			PromptTokens:       meta.PromptTokens,
			CachedTokens:       meta.CachedTokens,
			ThoughtsTokens:     meta.ThoughtsTokens,
			OutputTokens:       meta.OutputTokens,
		},
	}, nil
}

// ReconstructBundleFromRecipe inflates the exact ThinkBundle sent at T_sent from a ContextRecipe and BlobStore.
func ReconstructBundleFromRecipe(blobs BlobStore, recipe ContextRecipe) (ThinkBundle, error) {
	if blobs == nil {
		return ThinkBundle{}, fmt.Errorf("blob store is nil")
	}

	persona, err := blobs.GetBlob(recipe.PersonaBlobSHA)
	if err != nil {
		return ThinkBundle{}, err
	}
	formatting, err := blobs.GetBlob(recipe.FormatBlobSHA)
	if err != nil {
		return ThinkBundle{}, err
	}

	var layerMaps map[string]string
	if len(recipe.MapbookLayers) > 0 {
		layerMaps = make(map[string]string, len(recipe.MapbookLayers))
		for _, layer := range recipe.MapbookLayers {
			val, getErr := blobs.GetBlob(layer.BlobSHA)
			if getErr != nil {
				return ThinkBundle{}, getErr
			}
			layerMaps[layer.Layer] = val
		}
	}

	var stableMem, recalledMem []string
	hasPartition := recipe.HasMemoryPartition || len(recipe.StableMemorySHAs) > 0 || len(recipe.RecalledMemorySHAs) > 0
	if hasPartition {
		stableMem, err = getStringSliceBlobs(blobs, recipe.StableMemorySHAs)
		if err != nil {
			return ThinkBundle{}, err
		}
		recalledMem, err = getStringSliceBlobs(blobs, recipe.RecalledMemorySHAs)
		if err != nil {
			return ThinkBundle{}, err
		}
	}

	ltm, err := getStringSliceBlobs(blobs, recipe.LongTermSHAs)
	if err != nil {
		return ThinkBundle{}, err
	}
	if len(ltm) == 0 && hasPartition && (len(stableMem) > 0 || len(recalledMem) > 0) {
		ltm = make([]string, 0, len(stableMem)+len(recalledMem))
		ltm = append(ltm, stableMem...)
		ltm = append(ltm, recalledMem...)
	}

	var working []TrajectoryEvent
	if len(recipe.WorkingMemory) > 0 {
		working = make([]TrajectoryEvent, 0, len(recipe.WorkingMemory))
		for _, item := range recipe.WorkingMemory {
			val, getErr := blobs.GetBlob(item.BlobSHA)
			if getErr != nil {
				return ThinkBundle{}, getErr
			}
			working = append(working, TrajectoryEvent{
				ID:      item.EventID,
				Role:    item.Role,
				Content: val,
			})
		}
	}

	catText, err := blobs.GetBlob(recipe.Catalyst.BlobSHA)
	if err != nil {
		return ThinkBundle{}, err
	}

	var inTurn []TrajectoryEvent
	if len(recipe.InTurnEvents) > 0 {
		inTurn = make([]TrajectoryEvent, 0, len(recipe.InTurnEvents))
		for _, item := range recipe.InTurnEvents {
			val, getErr := blobs.GetBlob(item.BlobSHA)
			if getErr != nil {
				return ThinkBundle{}, getErr
			}
			trCopy := cloneToolResponseRecord(item.ToolResponse)
			if trCopy != nil && trCopy.Output == "" {
				trCopy.Output = val
			}
			inTurn = append(inTurn, TrajectoryEvent{
				ID:           item.EventID,
				Role:         item.Role,
				Content:      val,
				ToolCall:     cloneToolCallRecord(item.ToolCall),
				ToolResponse: trCopy,
			})
		}
	}

	var wb []WorkbenchItem
	if len(recipe.WorkbenchFiles) > 0 {
		wb = make([]WorkbenchItem, 0, len(recipe.WorkbenchFiles))
		for _, item := range recipe.WorkbenchFiles {
			val, getErr := blobs.GetBlob(item.BlobSHA)
			if getErr != nil {
				return ThinkBundle{}, getErr
			}
			wb = append(wb, WorkbenchItem{
				Path:       item.Path,
				Content:    val,
				TokenCount: item.TokenCount,
			})
		}
	}

	return ThinkBundle{
		Rules: SystemRules{
			Persona:               persona,
			FormattingConstraints: formatting,
		},
		Mapbook: Mapbook{Maps: layerMaps},
		Trajectory: Trajectory{
			StableMemory:   stableMem,
			RecalledMemory: recalledMem,
			LongTermMemory: ltm,
			WorkingMemory:  working,
			Catalyst: TrajectoryEvent{
				ID:      recipe.Catalyst.EventID,
				Role:    recipe.Catalyst.Role,
				Content: catText,
			},
			InTurnEvents: inTurn,
		},
		Workbench:       wb,
		ContextSources:  slices.Clone(recipe.ContextSources),
		ActiveTags:      slices.Clone(recipe.ActiveTags),
		ContextStrategy: recipe.ContextStrategy,
	}, nil
}