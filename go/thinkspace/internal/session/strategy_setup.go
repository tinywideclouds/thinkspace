package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/llm"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// StrategyScope controls whether `graph.yaml` is written at space scope
// (<space>/chats/configs/graph.yaml) or chat scope (<space>/chats/<chat>/configs/graph.yaml).
type StrategyScope string

const (
	StrategyScopeSpace StrategyScope = "space"
	StrategyScopeChat  StrategyScope = "chat"
)

// StrategyPreset describes a built-in 3-speed graph tagging + digestion preset.
type StrategyPreset struct {
	ID             string
	Label          string
	Description    string
	TaggingProfile string
	DigestProfile  string
	Cadence        config.TagCadence
	AutoStampEpoch bool
	FastDepth      int
}

// BuiltInStrategyPresets returns the ordered catalog of built-in strategy presets.
func BuiltInStrategyPresets() []StrategyPreset {
	return []StrategyPreset{
		{
			ID:             "continuous_research",
			Label:          "Continuous Research & Synthesis",
			Description:    "Builds a cumulative web of linked themes across long research, literature, or exploration sessions.",
			TaggingProfile: "cohesive",
			DigestProfile:  "continuous",
			Cadence:        config.TagCadenceOnAction,
			AutoStampEpoch: true,
			FastDepth:      2,
		},
		{
			ID:             "episodic_salon",
			Label:          "Episodic Salon & Reviews",
			Description:    "Evaluates 3-speed tags on every turn, fencing work/subject epoch tags cleanly across films, books, or case studies.",
			TaggingProfile: "episodic",
			DigestProfile:  "episodic",
			Cadence:        config.TagCadenceOnTurn,
			AutoStampEpoch: false,
			FastDepth:      1,
		},
		{
			ID:             "journal_stream",
			Label:          "Journal & Activity Stream",
			Description:    "Indexes notes and daily reflections on every turn by activity, context (work vs. weekend), or recurring thread.",
			TaggingProfile: "journal",
			DigestProfile:  "journal",
			Cadence:        config.TagCadenceOnTurn,
			AutoStampEpoch: false,
			FastDepth:      1,
		},
		{
			ID:             "engineering_decisions",
			Label:          "Architecture & Engineering",
			Description:    "Compresses package contracts, invariants, root causes, and rejected alternatives with cohesive epoch tags.",
			TaggingProfile: "cohesive",
			DigestProfile:  "decisions",
			Cadence:        config.TagCadenceOnAction,
			AutoStampEpoch: true,
			FastDepth:      2,
		},
	}
}

func lookupStrategyPreset(presetID string) (StrategyPreset, bool) {
	key := strings.ToLower(strings.TrimSpace(presetID))
	for _, p := range BuiltInStrategyPresets() {
		if p.ID == key || p.DigestProfile == key {
			return p, true
		}
	}
	return StrategyPreset{}, false
}

// ApplyStrategyRequest configures a space or chat's `graph.yaml` tagging/digest profiles and
// optional branch-pinned tags, optionally tailoring custom profiles from free-form UserIntent.
type ApplyStrategyRequest struct {
	SpaceID        string
	ChatID         string
	Scope          StrategyScope
	PresetID       string
	TaggingProfile string
	DigestProfile  string
	PinnedTags     []string
	UserIntent     string
	Sink           gate.EventSink
}

// ApplyStrategyResult reports the active profiles, pinned branch tags, written `graph.yaml` path,
// and the human-readable summary recorded on the timeline.
type ApplyStrategyResult struct {
	Scope          StrategyScope
	PresetID       string
	TaggingProfile string
	DigestProfile  string
	PinnedTags     []string
	WrittenFiles   []string
	Summary        string
	Tailored       bool
}

// StrategyConfigurator applies built-in strategy presets (0 LLM calls) or runs a single
// structured tailoring pass when UserIntent is provided, validating `graph.yaml` via ParseConfigBytes.
type StrategyConfigurator struct {
	logger           *slog.Logger
	registry         *config.Registry
	workspaceManager *thinkspace.ServiceManager
	modelClient      llm.ModelClient
}

func NewStrategyConfigurator(
	logger *slog.Logger,
	registry *config.Registry,
	workspaceManager *thinkspace.ServiceManager,
	modelClient llm.ModelClient,
) *StrategyConfigurator {
	return &StrategyConfigurator{
		logger:           logger,
		registry:         registry,
		workspaceManager: workspaceManager,
		modelClient:      modelClient,
	}
}

type tailoredStrategyPayload struct {
	ProfileID              string   `json:"profile_id"`
	Label                  string   `json:"label"`
	Description            string   `json:"description"`
	Cadence                string   `json:"cadence"`
	AutoStampEpoch         bool     `json:"auto_stamp_epoch"`
	FastDepth              int      `json:"fast_depth"`
	TaxonomyRule           string   `json:"taxonomy_rule"`
	DigestBackgroundPrompt string   `json:"digest_background_prompt"`
	TriggerThreshold       int      `json:"trigger_threshold"`
	MaxVolatile            int      `json:"max_volatile"`
	ActiveBuffer           int      `json:"active_buffer"`
	PinnedTags             []string `json:"pinned_tags"`
	Summary                string   `json:"summary"`
}

func (c *StrategyConfigurator) Apply(ctx context.Context, req ApplyStrategyRequest) (ApplyStrategyResult, error) {
	if c == nil || c.workspaceManager == nil {
		return ApplyStrategyResult{}, fmt.Errorf("strategy configurator is not initialized")
	}
	spaceID := strings.TrimSpace(req.SpaceID)
	chatID := strings.TrimSpace(req.ChatID)
	if spaceID == "" {
		return ApplyStrategyResult{}, fmt.Errorf("space_id is required")
	}

	scope := req.Scope
	if scope == "" {
		if chatID != "" {
			scope = StrategyScopeChat
		} else {
			scope = StrategyScopeSpace
		}
	}
	if scope == StrategyScopeChat && chatID == "" {
		return ApplyStrategyResult{}, fmt.Errorf("chat_id is required when scope is 'chat'")
	}

	preset, hasPreset := lookupStrategyPreset(req.PresetID)
	taggingProfile := strings.ToLower(strings.TrimSpace(req.TaggingProfile))
	digestProfile := strings.ToLower(strings.TrimSpace(req.DigestProfile))
	if hasPreset {
		if taggingProfile == "" {
			taggingProfile = preset.TaggingProfile
		}
		if digestProfile == "" {
			digestProfile = preset.DigestProfile
		}
	}

	pinnedTags := thinkspace.NormalizeSemanticTags(req.PinnedTags)
	userIntent := strings.TrimSpace(req.UserIntent)

	var writtenFiles []string
	var summary string
	tailored := false

	if userIntent != "" {
		if c.modelClient == nil {
			return ApplyStrategyResult{}, fmt.Errorf("model client is required to tailor strategy from user intent")
		}
		tailoredPayload, err := c.generateTailoredStrategy(ctx, spaceID, chatID, preset, hasPreset, pinnedTags, userIntent)
		if err != nil {
			return ApplyStrategyResult{}, err
		}

		profileID := thinkspace.NormalizeSemanticTag(tailoredPayload.ProfileID)
		if profileID == "" {
			profileID = "custom"
		}
		profileID = strings.ReplaceAll(profileID, "-", "_")

		written, err := c.writeValidatedGraphYAML(spaceID, chatID, scope, profileID, profileID, &tailoredPayload)
		if err != nil {
			return ApplyStrategyResult{}, err
		}
		writtenFiles = written
		taggingProfile = profileID
		digestProfile = profileID
		if len(pinnedTags) == 0 && len(tailoredPayload.PinnedTags) > 0 {
			pinnedTags = thinkspace.NormalizeSemanticTags(tailoredPayload.PinnedTags)
		}
		summary = strings.TrimSpace(tailoredPayload.Summary)
		if summary == "" {
			summary = fmt.Sprintf("Tailored strategy '%s' (%s)", tailoredPayload.Label, profileID)
		}
		tailored = true
	} else {
		if taggingProfile == "" && digestProfile == "" && len(pinnedTags) == 0 {
			return ApplyStrategyResult{}, fmt.Errorf("preset_id, tagging_profile, digest_profile, pinned_tags, or user_intent is required")
		}
		if taggingProfile != "" || digestProfile != "" {
			written, err := c.writeValidatedGraphYAML(spaceID, chatID, scope, taggingProfile, digestProfile, nil)
			if err != nil {
				return ApplyStrategyResult{}, err
			}
			writtenFiles = written
		}
		if hasPreset {
			summary = fmt.Sprintf("Configured strategy: %s", preset.Label)
		} else {
			summary = fmt.Sprintf("Configured graph profiles (tagging: %s, digest: %s)", taggingProfile, digestProfile)
		}
	}

	if chatID != "" {
		c.appendStrategyGraphEvents(ctx, spaceID, chatID, scope, summary, taggingProfile, digestProfile, pinnedTags, req.Sink)
	}

	return ApplyStrategyResult{
		Scope:          scope,
		PresetID:       preset.ID,
		TaggingProfile: taggingProfile,
		DigestProfile:  digestProfile,
		PinnedTags:     pinnedTags,
		WrittenFiles:   writtenFiles,
		Summary:        summary,
		Tailored:       tailored,
	}, nil
}

func (c *StrategyConfigurator) generateTailoredStrategy(
	ctx context.Context,
	spaceID string,
	chatID string,
	preset StrategyPreset,
	hasPreset bool,
	pinnedTags []string,
	userIntent string,
) (tailoredStrategyPayload, error) {
	effectiveReg := c.registry
	if effectiveReg != nil && c.workspaceManager != nil {
		if resolved, err := effectiveReg.ResolveForChat(c.workspaceManager.WorkspaceRoot(), spaceID, chatID); err == nil && resolved != nil {
			effectiveReg = resolved
		}
	}
	if effectiveReg == nil {
		return tailoredStrategyPayload{}, fmt.Errorf("configuration registry is required to load strategy_tailor_prompt")
	}

	graphRules, hasGraph, err := effectiveReg.GraphRules()
	if err != nil || !hasGraph {
		return tailoredStrategyPayload{}, fmt.Errorf("loading graph rules for strategy tailoring: %w", err)
	}

	spec := thinkstate.ModelSpec{
		Family:   "gemini",
		Name:     "gemini-4-neon",
		Thinking: "low",
	}
	if intakeTS, ok := effectiveReg.GetThinkState("intake"); ok && intakeTS != nil {
		if distillSpec := intakeTS.Config().RoleModelSpec("memory_distiller"); distillSpec.Name != "" {
			spec = distillSpec
		}
	}

	baseline := "none"
	if hasPreset {
		baseline = fmt.Sprintf("%s (tagging=%s, digest=%s, cadence=%s, auto_stamp_epoch=%v)",
			preset.Label, preset.TaggingProfile, preset.DigestProfile, preset.Cadence, preset.AutoStampEpoch)
	}
	pinnedStr := "none"
	if len(pinnedTags) > 0 {
		pinnedStr = strings.Join(pinnedTags, ", ")
	}

	persona, prompt, err := graphRules.RenderStrategyTailorPrompt(config.StrategyTailorData{
		Baseline:   baseline,
		PinnedTags: pinnedStr,
		UserIntent: userIntent,
	})
	if err != nil {
		return tailoredStrategyPayload{}, err
	}

	thinkBundle := cognition.ThinkBundle{
		Rules: cognition.SystemRules{
			Persona: persona,
		},
		Trajectory: cognition.Trajectory{
			Catalyst: cognition.TrajectoryEvent{
				Role:    "user",
				Content: prompt,
			},
		},
	}

	stream := c.modelClient.GenerateContentStream(ctx, spec, thinkBundle, nil, thinkstate.Config{})
	var raw strings.Builder
	for chunk, err := range stream {
		if err != nil {
			return tailoredStrategyPayload{}, fmt.Errorf("tailoring strategy via LLM: %w", err)
		}
		raw.WriteString(chunk.Text)
	}

	rawStr := strings.TrimSpace(raw.String())
	if healer := llm.GetHealerForModel(spec.Name); healer != nil {
		if healed, modified := healer.Heal(rawStr); modified {
			rawStr = healed
		}
	}

	var payload tailoredStrategyPayload
	if err := json.Unmarshal([]byte(rawStr), &payload); err != nil {
		return tailoredStrategyPayload{}, fmt.Errorf("parsing tailored strategy JSON: %w", err)
	}
	if strings.TrimSpace(payload.TaxonomyRule) == "" {
		return tailoredStrategyPayload{}, fmt.Errorf("tailored strategy JSON missing taxonomy_rule")
	}
	if strings.TrimSpace(payload.DigestBackgroundPrompt) == "" {
		return tailoredStrategyPayload{}, fmt.Errorf("tailored strategy JSON missing digest_background_prompt")
	}
	if config.NormalizeTagCadence(config.TagCadence(payload.Cadence)) == config.TagCadenceUnspecified {
		payload.Cadence = string(config.TagCadenceOnTurn)
	}
	if payload.FastDepth <= 0 || payload.FastDepth > 4 {
		payload.FastDepth = 1
	}
	if payload.TriggerThreshold <= 0 {
		payload.TriggerThreshold = 8
	}
	if payload.MaxVolatile <= payload.TriggerThreshold {
		payload.MaxVolatile = payload.TriggerThreshold + 6
	}
	if payload.ActiveBuffer <= 0 || payload.ActiveBuffer >= payload.TriggerThreshold {
		payload.ActiveBuffer = 2
	}
	return payload, nil
}

func (c *StrategyConfigurator) writeValidatedGraphYAML(
	spaceID string,
	chatID string,
	scope StrategyScope,
	taggingProfileID string,
	digestProfileID string,
	tailored *tailoredStrategyPayload,
) ([]string, error) {
	wsRoot := c.workspaceManager.WorkspaceRoot()
	var targetDir string
	if scope == StrategyScopeSpace {
		targetDir = c.workspaceManager.SpaceConfigsDirectory(spaceID)
	} else {
		targetDir = filepath.Join(wsRoot, spaceID, "chats", chatID, thinkspace.ConfigsLocation)
	}

	effectiveReg := c.registry
	if effectiveReg != nil {
		if resolved, err := effectiveReg.ResolveForChat(wsRoot, spaceID, chatID); err == nil && resolved != nil {
			effectiveReg = resolved
		}
	}

	var graphCfg config.GraphCoreConfig
	if effectiveReg != nil {
		if existing, has, err := effectiveReg.GraphRules(); err == nil && has {
			graphCfg = existing.Clone()
		}
	}
	if graphCfg.Type == "" {
		graphCfg.Version = 1
		graphCfg.Type = "core"
		graphCfg.Name = "ThinkGraph Indexing & Compaction"
	}
	if graphCfg.Tagging.Profiles == nil {
		graphCfg.Tagging.Profiles = make(map[string]config.TaggingProfileSpec)
	}
	if graphCfg.Digest.Profiles == nil {
		graphCfg.Digest.Profiles = make(map[string]config.DigestProfileSpec)
	}

	if taggingProfileID != "" {
		graphCfg.Tagging.DefaultProfile = taggingProfileID
		if tailored != nil {
			graphCfg.Tagging.Profiles[taggingProfileID] = config.TaggingProfileSpec{
				Label:          strings.TrimSpace(tailored.Label),
				Description:    strings.TrimSpace(tailored.Description),
				Cadence:        config.NormalizeTagCadence(config.TagCadence(tailored.Cadence)),
				AutoStampEpoch: config.BoolPtr(tailored.AutoStampEpoch),
				FastDepth:      tailored.FastDepth,
				Rule:           strings.TrimSpace(tailored.TaxonomyRule),
			}
		}
	}

	if digestProfileID != "" {
		graphCfg.Digest.DefaultProfile = digestProfileID
		if tailored != nil {
			graphCfg.Digest.Profiles[digestProfileID] = config.DigestProfileSpec{
				Label:            strings.TrimSpace(tailored.Label),
				Description:      strings.TrimSpace(tailored.Description),
				TriggerThreshold: tailored.TriggerThreshold,
				MaxVolatile:      tailored.MaxVolatile,
				ActiveBuffer:     tailored.ActiveBuffer,
				BackgroundPrompt: strings.TrimSpace(tailored.DigestBackgroundPrompt),
			}
		}
	}

	graphBytes, err := yaml.Marshal(map[string]config.GraphCoreConfig{"graph": graphCfg})
	if err != nil {
		return nil, fmt.Errorf("marshaling graph.yaml: %w", err)
	}
	if _, err := config.ParseConfigBytes(graphBytes); err != nil {
		return nil, fmt.Errorf("validating tailored graph.yaml: %w", err)
	}

	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating strategy configs directory: %w", err)
	}
	destPath := filepath.Join(targetDir, "graph.yaml")
	if err := writeStrategyFileAtomic(destPath, graphBytes); err != nil {
		return nil, err
	}
	return []string{filepath.ToSlash(destPath)}, nil
}

func (c *StrategyConfigurator) appendStrategyGraphEvents(
	ctx context.Context,
	spaceID string,
	chatID string,
	scope StrategyScope,
	summary string,
	taggingProfile string,
	digestProfile string,
	pinnedTags []string,
	sink gate.EventSink,
) {
	meta, err := c.workspaceManager.GetChatMeta(spaceID, chatID)
	if err != nil {
		return
	}
	svc := c.workspaceManager.GetServiceForRoot(spaceID, meta.EffectiveSourceRoot())
	if svc == nil || svc.Dispatcher() == nil {
		return
	}

	branch := meta.ActiveBranch
	if branch == "" {
		branch = thinkgraph.MainSubGraphName
	}
	var graphID thinkgraph.GraphID
	if rawGID := meta.BranchGraphIDs[branch]; rawGID != "" {
		if parsed, pErr := thinkgraph.ParseGraphID(rawGID); pErr == nil {
			graphID = parsed
		}
	}
	if graphID.UUID == uuid.Nil() {
		graphID = thinkgraph.NewGraphID(thinkgraph.PrefixChat)
		_ = c.workspaceManager.UpdateChatMeta(spaceID, chatID, func(m *thinkspace.ChatMeta) {
			if m.BranchGraphIDs == nil {
				m.BranchGraphIDs = make(map[string]string)
			}
			if m.BranchGraphIDs[branch] == "" {
				m.BranchGraphIDs[branch] = graphID.String()
			} else if existing, pErr := thinkgraph.ParseGraphID(m.BranchGraphIDs[branch]); pErr == nil {
				graphID = existing
			}
		})
	}

	addr := &thinkgraph.ChatAddress{
		ProjectID: spaceID,
		ChatID:    chatID,
		SubGraph:  thinkgraph.SubGraph{Name: branch, GraphID: graphID},
	}
	broadcaster := topology.NewBroadcasterFromService(c.logger, svc)

	if len(pinnedTags) > 0 {
		pinEv := thinkgraph.NewEvent(thinkgraph.EventSystem, "🏷️ Pinned branch lenses → "+formatHashTagPills(pinnedTags))
		pinEv.Metadata["action"] = "tag_pin"
		pinEv.Tags = slices.Clone(pinnedTags)
		if err := broadcaster.AppendAndStream(ctx, addr, pinEv, sink); err != nil && c.logger != nil {
			c.logger.WarnContext(ctx, "failed appending strategy tag_pin event", "space_id", spaceID, "chat_id", chatID, "error", err)
		}
	}

	msg := "🧭 " + strings.TrimSpace(summary)
	if len(pinnedTags) > 0 {
		msg += " · pinned: " + formatHashTagPills(pinnedTags)
	}
	sysEv := thinkgraph.NewEvent(thinkgraph.EventSystem, msg)
	sysEv.Metadata["action"] = "strategy_setup"
	sysEv.Metadata["strategy_scope"] = string(scope)
	if taggingProfile != "" {
		sysEv.Metadata["tagging_profile"] = taggingProfile
	}
	if digestProfile != "" {
		sysEv.Metadata["digest_profile"] = digestProfile
	}

	if err := broadcaster.AppendAndStream(ctx, addr, sysEv, sink); err != nil && c.logger != nil {
		c.logger.WarnContext(ctx, "failed appending strategy_setup timeline receipt", "space_id", spaceID, "chat_id", chatID, "error", err)
	}
}

func writeStrategyFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmpFile, err := os.CreateTemp(dir, ".tmp-strategy-*")
	if err != nil {
		return fmt.Errorf("creating temp strategy file: %w", err)
	}
	tmpName := tmpFile.Name()
	cleanup := func() { _ = os.Remove(tmpName) }

	if _, wErr := tmpFile.Write(data); wErr != nil {
		cErr := tmpFile.Close()
		cleanup()
		return errors.Join(wErr, cErr)
	}
	if cErr := tmpFile.Close(); cErr != nil {
		cleanup()
		return cErr
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}