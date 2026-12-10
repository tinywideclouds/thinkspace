package cognition

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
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
	ModelFamily      string
	Model            string
	Thinking         string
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
	DroppedNodeIDs   []uuid.UUID
	DroppedFilePaths []string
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

// RecipeTokenSummary breaks down estimated token consumption across bundle sections.
type RecipeTokenSummary struct {
	RulesTokens      int `json:"rules_tokens"`
	MapbookTokens    int `json:"mapbook_tokens"`
	LongTermTokens   int `json:"long_term_tokens"`
	WorkingMemTokens int `json:"working_mem_tokens"`
	CatalystTokens   int `json:"catalyst_tokens"`
	InTurnTokens     int `json:"in_turn_tokens,omitempty"`
	WorkbenchTokens  int `json:"workbench_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ContextRecipe is a compact, deterministic manifest describing the exact inputs
// compiled into a ThinkBundle at dispatch time (T_sent).
type ContextRecipe struct {
	ID               uuid.UUID `json:"id"`
	TargetNodeID     uuid.UUID `json:"target_node_id"`
	CatalystNodeID   uuid.UUID `json:"catalyst_node_id,omitempty"`
	SubGraphName     string    `json:"subgraph_name"`
	Role             string    `json:"role"`
	ModelFamily      string    `json:"model_family,omitempty"`
	Model            string    `json:"model"`
	Thinking         string    `json:"thinking,omitempty"`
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

	DigestIDs       []uuid.UUID `json:"digest_ids,omitempty"`
	SpaceContextIDs []uuid.UUID `json:"space_context_ids,omitempty"`
	LongTermSHAs    []string    `json:"long_term_shas,omitempty"`

	WorkingNodeIDs []uuid.UUID            `json:"working_node_ids,omitempty"`
	WorkingMemory  []RecipeTrajectoryItem `json:"working_memory,omitempty"`
	Catalyst       RecipeTrajectoryItem   `json:"catalyst"`
	InTurnEvents   []RecipeTrajectoryItem `json:"in_turn_events,omitempty"`

	WorkbenchFiles   []RecipeFileItem `json:"workbench_files,omitempty"`
	ContextSources   []ContextSource  `json:"context_sources,omitempty"`
	DroppedNodeIDs   []uuid.UUID      `json:"dropped_node_ids,omitempty"`
	DroppedFilePaths []string         `json:"dropped_file_paths,omitempty"`

	TokenSummary RecipeTokenSummary `json:"token_summary"`
}

// FileContextDelta describes how a single workbench file changed between T_sent and T_now.
type FileContextDelta struct {
	Path      string `json:"path"`
	Status    string `json:"status"` // "added", "removed", "modified"
	OldTokens int    `json:"old_tokens"`
	NewTokens int    `json:"new_tokens"`
}

// ContextDelta summarizes exact structural differences between a historical ThinkBundle (T_sent)
// and a newly simulated ThinkBundle (T_now).
type ContextDelta struct {
	Identical             bool               `json:"identical"`
	ConfigChanged         bool               `json:"config_changed"`
	OldConfigScope        string             `json:"old_config_scope,omitempty"`
	NewConfigScope        string             `json:"new_config_scope,omitempty"`
	PersonaChanged        bool               `json:"persona_changed"`
	FormattingChanged     bool               `json:"formatting_changed"`
	ChangedMapbookLayers  []string           `json:"changed_mapbook_layers,omitempty"`
	AddedLongTermCount    int                `json:"added_long_term_count"`
	RemovedLongTermCount  int                `json:"removed_long_term_count"`
	WorkingMemoryOldCount int                `json:"working_memory_old_count"`
	WorkingMemoryNewCount int                `json:"working_memory_new_count"`
	WorkingMemoryChanged  bool               `json:"working_memory_changed"`
	CatalystChanged       bool               `json:"catalyst_changed"`
	InTurnChanged         bool               `json:"in_turn_changed,omitempty"`
	ContextSourcesChanged bool               `json:"context_sources_changed,omitempty"`
	FileDeltas            []FileContextDelta `json:"file_deltas,omitempty"`
	TokenDelta            int                `json:"token_delta"`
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

// FileRecipeStore persists ContextRecipes under <ledgerDir>/recipes/ and deduplicated
// content blobs under <ledgerDir>/blobs/.
type FileRecipeStore struct {
	ledgerDir string
}

func NewFileRecipeStore(ledgerDir string) *FileRecipeStore {
	return &FileRecipeStore{ledgerDir: ledgerDir}
}

func isValidHexSHA256(sha string) bool {
	if len(sha) != 64 {
		return false
	}
	for i := 0; i < len(sha); i++ {
		c := sha[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *FileRecipeStore) PutBlob(content string) (string, error) {
	if content == "" {
		return "", nil
	}
	if s.ledgerDir == "" {
		return "", fmt.Errorf("ledger directory is empty")
	}

	sha := HashTextSHA256(content)
	blobsDir := filepath.Join(s.ledgerDir, "blobs")
	destPath := filepath.Join(blobsDir, sha)

	if _, err := os.Stat(destPath); err == nil {
		return sha, nil
	}

	if err := os.MkdirAll(blobsDir, 0755); err != nil {
		return "", fmt.Errorf("creating blobs directory: %w", err)
	}

	tmpFile, err := os.CreateTemp(blobsDir, ".blob-*")
	if err != nil {
		return "", fmt.Errorf("creating temp blob: %w", err)
	}
	tmpName := tmpFile.Name()

	if _, writeErr := tmpFile.WriteString(content); writeErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("writing temp blob: %w", writeErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("closing temp blob: %w", closeErr)
	}
	if renameErr := os.Rename(tmpName, destPath); renameErr != nil {
		_ = os.Remove(tmpName)
		if _, statErr := os.Stat(destPath); statErr == nil {
			return sha, nil
		}
		return "", fmt.Errorf("renaming temp blob: %w", renameErr)
	}
	return sha, nil
}

func (s *FileRecipeStore) GetBlob(sha string) (string, error) {
	if sha == "" {
		return "", nil
	}
	if !isValidHexSHA256(sha) {
		return "", fmt.Errorf("invalid sha256 blob key: %q", sha)
	}
	path := filepath.Join(s.ledgerDir, "blobs", sha)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading blob %s: %w", sha, err)
	}
	return string(data), nil
}

func (s *FileRecipeStore) SaveRecipe(recipe ContextRecipe) error {
	if s.ledgerDir == "" {
		return fmt.Errorf("ledger directory is empty")
	}
	if recipe.ID == uuid.Nil() {
		return fmt.Errorf("recipe ID cannot be nil")
	}

	recipesDir := filepath.Join(s.ledgerDir, "recipes")
	if err := os.MkdirAll(recipesDir, 0755); err != nil {
		return fmt.Errorf("creating recipes directory: %w", err)
	}

	data, err := json.MarshalIndent(recipe, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling context recipe: %w", err)
	}

	destPath := filepath.Join(recipesDir, recipe.ID.String()+".json")
	tmpFile, err := os.CreateTemp(recipesDir, ".recipe-*")
	if err != nil {
		return fmt.Errorf("creating temp recipe file: %w", err)
	}
	tmpName := tmpFile.Name()

	if _, writeErr := tmpFile.Write(data); writeErr != nil {
		closeErr := tmpFile.Close()
		_ = os.Remove(tmpName)
		return errors.Join(fmt.Errorf("writing temp recipe: %w", writeErr), closeErr)
	}
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("closing temp recipe: %w", closeErr)
	}
	if renameErr := os.Rename(tmpName, destPath); renameErr != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("renaming temp recipe: %w", renameErr)
	}
	return nil
}

func (s *FileRecipeStore) LoadRecipe(recipeID string) (ContextRecipe, error) {
	trimmed := strings.TrimSpace(recipeID)
	if trimmed == "" || filepath.Base(trimmed) != trimmed || strings.Contains(trimmed, "..") {
		return ContextRecipe{}, fmt.Errorf("invalid recipe ID: %q", recipeID)
	}
	if _, err := uuid.Parse(trimmed); err != nil {
		return ContextRecipe{}, fmt.Errorf("invalid recipe UUID %q: %w", recipeID, err)
	}

	path := filepath.Join(s.ledgerDir, "recipes", trimmed+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return ContextRecipe{}, fmt.Errorf("reading context recipe %s: %w", trimmed, err)
	}

	var recipe ContextRecipe
	if err := json.Unmarshal(data, &recipe); err != nil {
		return ContextRecipe{}, fmt.Errorf("unmarshaling context recipe %s: %w", trimmed, err)
	}
	return recipe, nil
}

func (s *FileRecipeStore) ListRecipesForNode(targetNodeID uuid.UUID) ([]ContextRecipe, error) {
	if targetNodeID == uuid.Nil() {
		return nil, nil
	}
	recipesDir := filepath.Join(s.ledgerDir, "recipes")
	entries, err := os.ReadDir(recipesDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading recipes directory: %w", err)
	}

	var matched []ContextRecipe
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		rec, loadErr := s.LoadRecipe(id)
		if loadErr != nil {
			continue
		}
		if rec.TargetNodeID == targetNodeID {
			matched = append(matched, rec)
		}
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].Iteration != matched[j].Iteration {
			return matched[i].Iteration < matched[j].Iteration
		}
		return matched[i].ID.String() < matched[j].ID.String()
	})
	return matched, nil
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

	var ltmSHAs []string
	ltmTokens := 0
	for _, item := range bundle.Trajectory.LongTermMemory {
		sha, putErr := blobs.PutBlob(item)
		if putErr != nil {
			return ContextRecipe{}, putErr
		}
		ltmSHAs = append(ltmSHAs, sha)
		ltmTokens += EstimateTextTokens(item)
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
			// Deduplicate large ToolResponse outputs into BlobStore when Output == Content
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

	totalTokens := rulesTokens + mapbookTokens + ltmTokens + workingTokens + catTokens + inTurnTokens + wbTokens

	return ContextRecipe{
		ID:               uuid.NewV7(),
		TargetNodeID:     meta.TargetNodeID,
		CatalystNodeID:   meta.CatalystNodeID,
		SubGraphName:     meta.SubGraphName,
		Role:             meta.Role,
		ModelFamily:      meta.ModelFamily,
		Model:            meta.Model,
		Thinking:         meta.Thinking,
		ThinkState:       meta.ThinkState,
		ConfigScope:      meta.ConfigScope,
		ConfigBlobSHA:    configSHA,
		Iteration:        meta.Iteration,
		CreatedAt:        now,
		AsOfUnixNano:     asOf,
		DigestionHorizon: meta.DigestionHorizon,
		WorkbenchHeads:   headsCopy,
		PrimaryFocus:     slices.Clone(meta.PrimaryFocus),
		RelatedContext:   slices.Clone(meta.RelatedContext),
		DormantLenses:    slices.Clone(meta.DormantLenses),
		ActiveTags:       slices.Clone(bundle.ActiveTags),
		PersonaBlobSHA:   personaSHA,
		FormatBlobSHA:    formatSHA,
		MapbookLayers:    mapbookLayers,
		DigestIDs:        slices.Clone(meta.DigestIDs),
		SpaceContextIDs:  slices.Clone(meta.SpaceContextIDs),
		LongTermSHAs:     ltmSHAs,
		WorkingNodeIDs:   slices.Clone(meta.WorkingNodeIDs),
		WorkingMemory:    workingMem,
		Catalyst:         catalystRef,
		InTurnEvents:     inTurnItems,
		WorkbenchFiles:   wbFiles,
		ContextSources:   slices.Clone(bundle.ContextSources),
		DroppedNodeIDs:   slices.Clone(meta.DroppedNodeIDs),
		DroppedFilePaths: slices.Clone(meta.DroppedFilePaths),
		TokenSummary: RecipeTokenSummary{
			RulesTokens:      rulesTokens,
			MapbookTokens:    mapbookTokens,
			LongTermTokens:   ltmTokens,
			WorkingMemTokens: workingTokens,
			CatalystTokens:   catTokens,
			InTurnTokens:     inTurnTokens,
			WorkbenchTokens:  wbTokens,
			TotalTokens:      totalTokens,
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

	layerMaps := make(map[string]string, len(recipe.MapbookLayers))
	for _, layer := range recipe.MapbookLayers {
		val, getErr := blobs.GetBlob(layer.BlobSHA)
		if getErr != nil {
			return ThinkBundle{}, getErr
		}
		layerMaps[layer.Layer] = val
	}

	ltm := make([]string, 0, len(recipe.LongTermSHAs))
	for _, sha := range recipe.LongTermSHAs {
		val, getErr := blobs.GetBlob(sha)
		if getErr != nil {
			return ThinkBundle{}, getErr
		}
		ltm = append(ltm, val)
	}

	working := make([]TrajectoryEvent, 0, len(recipe.WorkingMemory))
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

	wb := make([]WorkbenchItem, 0, len(recipe.WorkbenchFiles))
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

	return ThinkBundle{
		Rules: SystemRules{
			Persona:               persona,
			FormattingConstraints: formatting,
		},
		Mapbook: Mapbook{Maps: layerMaps},
		Trajectory: Trajectory{
			LongTermMemory: ltm,
			WorkingMemory:  working,
			Catalyst: TrajectoryEvent{
				ID:      recipe.Catalyst.EventID,
				Role:    recipe.Catalyst.Role,
				Content: catText,
			},
			InTurnEvents: inTurn,
		},
		Workbench:      wb,
		ContextSources: slices.Clone(recipe.ContextSources),
		ActiveTags:     slices.Clone(recipe.ActiveTags),
	}, nil
}

func totalBundleTokens(b ThinkBundle) int {
	total := EstimateTextTokens(b.Rules.Persona) + EstimateTextTokens(b.Rules.FormattingConstraints)
	for _, v := range b.Mapbook.Maps {
		total += EstimateTextTokens(v)
	}
	for _, v := range b.Trajectory.LongTermMemory {
		total += EstimateTextTokens(v)
	}
	for _, v := range b.Trajectory.WorkingMemory {
		total += EstimateTextTokens(v.Content)
	}
	total += EstimateTextTokens(b.Trajectory.Catalyst.Content)
	for _, ev := range b.Trajectory.InTurnEvents {
		total += estimateTrajectoryEventTokens(ev)
	}
	for _, item := range b.Workbench {
		if item.TokenCount > 0 {
			total += item.TokenCount
		} else {
			total += EstimateTextTokens(item.Content)
		}
	}
	return total
}

func inTurnEventsEqual(a, b []TrajectoryEvent) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].Content != b[i].Content {
			return false
		}
		if (a[i].ToolCall == nil) != (b[i].ToolCall == nil) {
			return false
		}
		if a[i].ToolCall != nil {
			if a[i].ToolCall.ID != b[i].ToolCall.ID ||
				a[i].ToolCall.Name != b[i].ToolCall.Name ||
				!bytes.Equal(a[i].ToolCall.ThoughtSignature, b[i].ToolCall.ThoughtSignature) ||
				!reflect.DeepEqual(a[i].ToolCall.Args, b[i].ToolCall.Args) {
				return false
			}
		}
		if (a[i].ToolResponse == nil) != (b[i].ToolResponse == nil) {
			return false
		}
		if a[i].ToolResponse != nil && *a[i].ToolResponse != *b[i].ToolResponse {
			return false
		}
	}
	return true
}

// ComputeContextDelta compares an As-Sent ThinkBundle against a newly simulated As-Now ThinkBundle.
func ComputeContextDelta(asSent, asNow ThinkBundle) ContextDelta {
	delta := ContextDelta{
		PersonaChanged:        asSent.Rules.Persona != asNow.Rules.Persona,
		FormattingChanged:     asSent.Rules.FormattingConstraints != asNow.Rules.FormattingConstraints,
		WorkingMemoryOldCount: len(asSent.Trajectory.WorkingMemory),
		WorkingMemoryNewCount: len(asNow.Trajectory.WorkingMemory),
		CatalystChanged:       asSent.Trajectory.Catalyst.Content != asNow.Trajectory.Catalyst.Content || asSent.Trajectory.Catalyst.Role != asNow.Trajectory.Catalyst.Role,
		InTurnChanged:         !inTurnEventsEqual(asSent.Trajectory.InTurnEvents, asNow.Trajectory.InTurnEvents),
		ContextSourcesChanged: !slices.Equal(asSent.ContextSources, asNow.ContextSources),
		TokenDelta:            totalBundleTokens(asNow) - totalBundleTokens(asSent),
	}

	allLayers := make(map[string]bool)
	for k := range asSent.Mapbook.Maps {
		allLayers[k] = true
	}
	for k := range asNow.Mapbook.Maps {
		allLayers[k] = true
	}
	for layer := range allLayers {
		if asSent.Mapbook.Maps[layer] != asNow.Mapbook.Maps[layer] {
			delta.ChangedMapbookLayers = append(delta.ChangedMapbookLayers, layer)
		}
	}
	sort.Strings(delta.ChangedMapbookLayers)

	sentLTM := make(map[string]int, len(asSent.Trajectory.LongTermMemory))
	for _, item := range asSent.Trajectory.LongTermMemory {
		sentLTM[item]++
	}
	nowLTM := make(map[string]int, len(asNow.Trajectory.LongTermMemory))
	for _, item := range asNow.Trajectory.LongTermMemory {
		nowLTM[item]++
	}
	for item, count := range nowLTM {
		if diff := count - sentLTM[item]; diff > 0 {
			delta.AddedLongTermCount += diff
		}
	}
	for item, count := range sentLTM {
		if diff := count - nowLTM[item]; diff > 0 {
			delta.RemovedLongTermCount += diff
		}
	}

	if len(asSent.Trajectory.WorkingMemory) != len(asNow.Trajectory.WorkingMemory) {
		delta.WorkingMemoryChanged = true
	} else {
		for i := range asSent.Trajectory.WorkingMemory {
			if asSent.Trajectory.WorkingMemory[i].Role != asNow.Trajectory.WorkingMemory[i].Role ||
				asSent.Trajectory.WorkingMemory[i].Content != asNow.Trajectory.WorkingMemory[i].Content {
				delta.WorkingMemoryChanged = true
				break
			}
		}
	}

	sentFiles := make(map[string]WorkbenchItem, len(asSent.Workbench))
	for _, f := range asSent.Workbench {
		sentFiles[f.Path] = f
	}
	nowFiles := make(map[string]WorkbenchItem, len(asNow.Workbench))
	for _, f := range asNow.Workbench {
		nowFiles[f.Path] = f
	}

	allPaths := make(map[string]bool)
	for p := range sentFiles {
		allPaths[p] = true
	}
	for p := range nowFiles {
		allPaths[p] = true
	}

	sortedPaths := make([]string, 0, len(allPaths))
	for p := range allPaths {
		sortedPaths = append(sortedPaths, p)
	}
	sort.Strings(sortedPaths)

	for _, p := range sortedPaths {
		oldF, hadOld := sentFiles[p]
		newF, hasNew := nowFiles[p]
		oldTok := oldF.TokenCount
		if oldTok == 0 && oldF.Content != "" {
			oldTok = EstimateTextTokens(oldF.Content)
		}
		newTok := newF.TokenCount
		if newTok == 0 && newF.Content != "" {
			newTok = EstimateTextTokens(newF.Content)
		}

		switch {
		case !hadOld && hasNew:
			delta.FileDeltas = append(delta.FileDeltas, FileContextDelta{
				Path: p, Status: "added", OldTokens: 0, NewTokens: newTok,
			})
		case hadOld && !hasNew:
			delta.FileDeltas = append(delta.FileDeltas, FileContextDelta{
				Path: p, Status: "removed", OldTokens: oldTok, NewTokens: 0,
			})
		case oldF.Content != newF.Content:
			delta.FileDeltas = append(delta.FileDeltas, FileContextDelta{
				Path: p, Status: "modified", OldTokens: oldTok, NewTokens: newTok,
			})
		}
	}

	delta.Identical = !delta.PersonaChanged &&
		!delta.FormattingChanged &&
		len(delta.ChangedMapbookLayers) == 0 &&
		delta.AddedLongTermCount == 0 &&
		delta.RemovedLongTermCount == 0 &&
		!delta.WorkingMemoryChanged &&
		!delta.CatalystChanged &&
		!delta.InTurnChanged &&
		!delta.ContextSourcesChanged &&
		len(delta.FileDeltas) == 0

	return delta
}

// ApplyConfigProvenanceDelta enriches delta with ThinkState YAML tier/hash drift.
func ApplyConfigProvenanceDelta(delta *ContextDelta, oldScope, oldSHA, newScope, newSHA string) {
	if delta == nil {
		return
	}
	delta.OldConfigScope = oldScope
	delta.NewConfigScope = newScope
	if (oldSHA != "" && newSHA != "" && oldSHA != newSHA) || (oldScope != "" && newScope != "" && oldScope != newScope) {
		delta.ConfigChanged = true
		delta.Identical = false
	}
}
