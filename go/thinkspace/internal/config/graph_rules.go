package config

import (
	"bytes"
	"fmt"
	"maps"
	"sort"
	"strings"
	"text/template"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// TagCadence controls when conversational turns expose and invoke live `update_focus_tags` indexing.
type TagCadence string

const (
	TagCadenceUnspecified TagCadence = ""
	TagCadenceOnTurn      TagCadence = "on_turn"
	TagCadenceOnAction    TagCadence = "on_action"
	TagCadenceManual      TagCadence = "manual"
)

// NormalizeTagCadence canonicalizes raw cadence values, returning TagCadenceUnspecified when unrecognized.
func NormalizeTagCadence(raw TagCadence) TagCadence {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "on_turn", "always", "turn":
		return TagCadenceOnTurn
	case "on_action", "action", "passive":
		return TagCadenceOnAction
	case "manual", "off", "none":
		return TagCadenceManual
	default:
		return TagCadenceUnspecified
	}
}

// TaggingProfileSpec defines a 3-speed (`pinned` / `epoch` / `fast`) live graph-tagging profile inside `graph.yaml`.
type TaggingProfileSpec struct {
	Label          string     `yaml:"label,omitempty" json:"label,omitempty"`
	Description    string     `yaml:"description,omitempty" json:"description,omitempty"`
	Cadence        TagCadence `yaml:"cadence,omitempty" json:"cadence,omitempty"`
	AutoStampEpoch *bool      `yaml:"auto_stamp_epoch,omitempty" json:"auto_stamp_epoch,omitempty"`
	FastDepth      int        `yaml:"fast_depth,omitempty" json:"fast_depth,omitempty"`
	Rule           string     `yaml:"rule" json:"rule"`
}

// ResolvedTaggingProfile holds the effective 3-speed tagging parameters for a turn or bundle assembly.
type ResolvedTaggingProfile struct {
	ID             string
	Label          string
	Description    string
	Cadence        TagCadence
	AutoStampEpoch bool
	FastDepth      int
	RuleTemplate   string
}

// TurnWarmPromptData holds template variables for `graph.tagging.turn_warm_prompt`.
type TurnWarmPromptData struct {
	WarmTurns int
	Cadence   string
}

// GraphTaggingConfig defines the `graph.tagging` block inside `graph.yaml`.
type GraphTaggingConfig struct {
	DefaultProfile string                        `yaml:"default_profile,omitempty"`
	TurnWarmPrompt string                        `yaml:"turn_warm_prompt,omitempty"`
	Profiles       map[string]TaggingProfileSpec `yaml:"profiles,omitempty"`
}

func (c GraphTaggingConfig) Clone() GraphTaggingConfig {
	out := c
	if c.Profiles != nil {
		out.Profiles = make(map[string]TaggingProfileSpec, len(c.Profiles))
		for k, v := range c.Profiles {
			cp := v
			if v.AutoStampEpoch != nil {
				b := *v.AutoStampEpoch
				cp.AutoStampEpoch = &b
			}
			out.Profiles[k] = cp
		}
	}
	return out
}

func (c GraphTaggingConfig) normalizedProfilesMap() map[string]TaggingProfileSpec {
	if len(c.Profiles) == 0 {
		return nil
	}
	out := make(map[string]TaggingProfileSpec, len(c.Profiles))
	for k, v := range c.Profiles {
		if norm := strings.ToLower(strings.TrimSpace(k)); norm != "" {
			out[norm] = v
		}
	}
	return out
}

// SortedProfileIDs returns all configured tagging profile keys in deterministic order.
func (c GraphTaggingConfig) SortedProfileIDs() []string {
	norm := c.normalizedProfilesMap()
	if len(norm) == 0 {
		return nil
	}
	keys := make([]string, 0, len(norm))
	for k := range norm {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// EffectiveDefaultProfile returns the normalized default tagging profile key ("cohesive" when profiles exist and unset).
func (c GraphTaggingConfig) EffectiveDefaultProfile() string {
	if explicit := strings.ToLower(strings.TrimSpace(c.DefaultProfile)); explicit != "" {
		return explicit
	}
	norm := c.normalizedProfilesMap()
	if _, ok := norm["cohesive"]; ok {
		return "cohesive"
	}
	if keys := c.SortedProfileIDs(); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

// ResolveProfile selects requestedProfile (falling back to DefaultProfile) and populates safe 3-speed defaults.
func (c GraphTaggingConfig) ResolveProfile(requestedProfile string) ResolvedTaggingProfile {
	norm := c.normalizedProfilesMap()
	target := strings.ToLower(strings.TrimSpace(requestedProfile))
	if target == "" {
		target = c.EffectiveDefaultProfile()
	} else if len(norm) > 0 {
		if _, ok := norm[target]; !ok {
			target = c.EffectiveDefaultProfile()
		}
	}

	if prof, ok := norm[target]; ok {
		cadence := NormalizeTagCadence(prof.Cadence)
		if cadence == TagCadenceUnspecified {
			cadence = TagCadenceOnAction
		}
		autoStamp := true
		if prof.AutoStampEpoch != nil {
			autoStamp = *prof.AutoStampEpoch
		}
		fastDepth := prof.FastDepth
		if fastDepth <= 0 {
			fastDepth = 2
		}
		return ResolvedTaggingProfile{
			ID:             target,
			Label:          strings.TrimSpace(prof.Label),
			Description:    strings.TrimSpace(prof.Description),
			Cadence:        cadence,
			AutoStampEpoch: autoStamp,
			FastDepth:      fastDepth,
			RuleTemplate:   strings.TrimSpace(prof.Rule),
		}
	}

	return ResolvedTaggingProfile{
		ID:             target,
		Cadence:        TagCadenceOnAction,
		AutoStampEpoch: true,
		FastDepth:      2,
	}
}

// RenderTurnWarmPrompt compiles `graph.tagging.turn_warm_prompt` for turns where `update_focus_tags` is active.
func (c GraphTaggingConfig) RenderTurnWarmPrompt(data TurnWarmPromptData) (string, error) {
	raw := strings.TrimSpace(c.TurnWarmPrompt)
	if raw == "" {
		return "", nil
	}
	tmpl, err := template.New("turn_warm_prompt").Option("missingkey=error").Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parsing graph.tagging.turn_warm_prompt: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("executing graph.tagging.turn_warm_prompt: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}

// DigestProfileSpec defines a named memory-compression & chaptering profile inside `graph.yaml`.
type DigestProfileSpec struct {
	Label            string `yaml:"label,omitempty" json:"label,omitempty"`
	Description      string `yaml:"description,omitempty" json:"description,omitempty"`
	TriggerThreshold int    `yaml:"trigger_threshold,omitempty" json:"trigger_threshold,omitempty"`
	MaxVolatile      int    `yaml:"max_volatile,omitempty" json:"max_volatile,omitempty"`
	ActiveBuffer     int    `yaml:"active_buffer,omitempty" json:"active_buffer,omitempty"`
	ManualPrompt     string `yaml:"manual_prompt,omitempty" json:"manual_prompt,omitempty"`
	BackgroundPrompt string `yaml:"background_prompt,omitempty" json:"background_prompt,omitempty"`
}

// ResolvedDigestProfile holds the effective prompts and sliding-window thresholds for a session.
type ResolvedDigestProfile struct {
	ID               string
	Label            string
	Description      string
	ManualPrompt     string
	BackgroundPrompt string
	TriggerThreshold int
	MaxVolatile      int
	ActiveBuffer     int
}

// GraphDigestConfig defines the `graph.digest` block inside `graph.yaml`.
type GraphDigestConfig struct {
	DefaultProfile   string                       `yaml:"default_profile,omitempty"`
	ManualPrompt     string                       `yaml:"manual_prompt,omitempty"`
	BackgroundPrompt string                       `yaml:"background_prompt,omitempty"`
	Profiles         map[string]DigestProfileSpec `yaml:"profiles,omitempty"`
}

func (c GraphDigestConfig) Clone() GraphDigestConfig {
	out := c
	if c.Profiles != nil {
		out.Profiles = maps.Clone(c.Profiles)
	}
	return out
}

func (c GraphDigestConfig) normalizedProfilesMap() map[string]DigestProfileSpec {
	if len(c.Profiles) == 0 {
		return nil
	}
	out := make(map[string]DigestProfileSpec, len(c.Profiles))
	for k, v := range c.Profiles {
		if norm := strings.ToLower(strings.TrimSpace(k)); norm != "" {
			out[norm] = v
		}
	}
	return out
}

// EffectiveDefaultProfile returns the normalized default digest profile key ("continuous" when profiles exist and unset).
func (c GraphDigestConfig) EffectiveDefaultProfile() string {
	if explicit := strings.ToLower(strings.TrimSpace(c.DefaultProfile)); explicit != "" {
		return explicit
	}
	norm := c.normalizedProfilesMap()
	if _, ok := norm["continuous"]; ok {
		return "continuous"
	}
	if keys := c.SortedProfileIDs(); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

// SortedProfileIDs returns all configured digest profile keys in deterministic order.
func (c GraphDigestConfig) SortedProfileIDs() []string {
	norm := c.normalizedProfilesMap()
	if len(norm) == 0 {
		return nil
	}
	keys := make([]string, 0, len(norm))
	for k := range norm {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ResolveProfile selects requestedProfile (falling back to DefaultProfile and top-level prompts)
// and overlays non-zero profile thresholds onto baseMemory.
func (c GraphDigestConfig) ResolveProfile(requestedProfile string, baseMemory thinkstate.MemoryConfig) ResolvedDigestProfile {
	res := ResolvedDigestProfile{
		ManualPrompt:     strings.TrimSpace(c.ManualPrompt),
		BackgroundPrompt: strings.TrimSpace(c.BackgroundPrompt),
		TriggerThreshold: baseMemory.TriggerThreshold,
		MaxVolatile:      baseMemory.MaxVolatile,
		ActiveBuffer:     baseMemory.ActiveBuffer,
	}

	norm := c.normalizedProfilesMap()
	target := strings.ToLower(strings.TrimSpace(requestedProfile))
	if target == "" {
		target = strings.ToLower(strings.TrimSpace(baseMemory.DigestProfile))
	}
	if target == "" {
		target = c.EffectiveDefaultProfile()
	} else if len(norm) > 0 {
		if _, exists := norm[target]; !exists {
			target = c.EffectiveDefaultProfile()
		}
	}

	if prof, ok := norm[target]; ok {
		res.ID = target
		res.Label = strings.TrimSpace(prof.Label)
		res.Description = strings.TrimSpace(prof.Description)
		if strings.TrimSpace(prof.ManualPrompt) != "" {
			res.ManualPrompt = strings.TrimSpace(prof.ManualPrompt)
		}
		if strings.TrimSpace(prof.BackgroundPrompt) != "" {
			res.BackgroundPrompt = strings.TrimSpace(prof.BackgroundPrompt)
		}
		if prof.TriggerThreshold > 0 {
			res.TriggerThreshold = prof.TriggerThreshold
		}
		if prof.MaxVolatile > 0 {
			res.MaxVolatile = prof.MaxVolatile
		}
		if prof.ActiveBuffer > 0 {
			res.ActiveBuffer = prof.ActiveBuffer
		}
	}

	if res.TriggerThreshold <= 0 {
		res.TriggerThreshold = 12
	}
	if res.MaxVolatile <= 0 {
		res.MaxVolatile = 20
	}
	if res.ActiveBuffer <= 0 {
		res.ActiveBuffer = 6
	}
	return res
}

// StrategyTailorData holds template variables for `graph.strategy_tailor_prompt`.
type StrategyTailorData struct {
	Baseline   string
	PinnedTags string
	UserIntent string
}

// GraphCoreConfig defines the typed schema for `graph.yaml` (`type: "core"`), unifying
// 3-speed live graph tagging, sliding-window digest compaction, and strategy tailoring.
type GraphCoreConfig struct {
	Version               int                `yaml:"version"`
	Type                  string             `yaml:"type"`
	Name                  string             `yaml:"name"`
	Tagging               GraphTaggingConfig `yaml:"tagging,omitempty"`
	Digest                GraphDigestConfig  `yaml:"digest,omitempty"`
	StrategyTailorPersona string             `yaml:"strategy_tailor_persona,omitempty"`
	StrategyTailorPrompt  string             `yaml:"strategy_tailor_prompt,omitempty"`
}

func (c GraphCoreConfig) Clone() GraphCoreConfig {
	out := c
	out.Tagging = c.Tagging.Clone()
	out.Digest = c.Digest.Clone()
	return out
}

func validateOptionalGoTemplate(label, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if _, err := template.New(label).Option("missingkey=error").Parse(trimmed); err != nil {
		return fmt.Errorf("%s has invalid template syntax: %w", label, err)
	}
	return nil
}

// Validate enforces syntactic and cross-profile invariants across `graph.yaml`.
func (c GraphCoreConfig) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("graph core config is missing required field 'name'")
	}

	// 1. Validate tagging section
	if err := validateOptionalGoTemplate("graph.tagging.turn_warm_prompt", c.Tagging.TurnWarmPrompt); err != nil {
		return err
	}
	normTagProfiles := c.Tagging.normalizedProfilesMap()
	if def := strings.ToLower(strings.TrimSpace(c.Tagging.DefaultProfile)); def != "" && len(normTagProfiles) > 0 {
		if _, ok := normTagProfiles[def]; !ok {
			return fmt.Errorf("graph.tagging default_profile %q not found in profiles", c.Tagging.DefaultProfile)
		}
	}
	for key, prof := range normTagProfiles {
		if strings.TrimSpace(prof.Rule) == "" {
			return fmt.Errorf("graph.tagging.profiles[%q] requires non-empty 'rule'", key)
		}
		if err := validateOptionalGoTemplate(fmt.Sprintf("graph.tagging.profiles[%s].rule", key), prof.Rule); err != nil {
			return err
		}
		if rawCad := strings.TrimSpace(string(prof.Cadence)); rawCad != "" && NormalizeTagCadence(prof.Cadence) == TagCadenceUnspecified {
			return fmt.Errorf("graph.tagging.profiles[%q] has invalid cadence %q (must be 'on_turn', 'on_action', or 'manual')", key, prof.Cadence)
		}
		if prof.FastDepth < 0 {
			return fmt.Errorf("graph.tagging.profiles[%q] fast_depth cannot be negative", key)
		}
	}

	// 2. Validate digest section
	if err := validateOptionalGoTemplate("graph.digest.manual_prompt", c.Digest.ManualPrompt); err != nil {
		return err
	}
	if err := validateOptionalGoTemplate("graph.digest.background_prompt", c.Digest.BackgroundPrompt); err != nil {
		return err
	}
	normDigProfiles := c.Digest.normalizedProfilesMap()
	if def := strings.ToLower(strings.TrimSpace(c.Digest.DefaultProfile)); def != "" && len(normDigProfiles) > 0 {
		if _, ok := normDigProfiles[def]; !ok {
			return fmt.Errorf("graph.digest default_profile %q not found in profiles", c.Digest.DefaultProfile)
		}
	}
	for key, prof := range normDigProfiles {
		if prof.TriggerThreshold < 0 || prof.MaxVolatile < 0 || prof.ActiveBuffer < 0 {
			return fmt.Errorf("graph.digest.profiles[%q] thresholds cannot be negative", key)
		}
		if err := validateOptionalGoTemplate(fmt.Sprintf("graph.digest.profiles[%s].manual_prompt", key), prof.ManualPrompt); err != nil {
			return err
		}
		if err := validateOptionalGoTemplate(fmt.Sprintf("graph.digest.profiles[%s].background_prompt", key), prof.BackgroundPrompt); err != nil {
			return err
		}
	}

	// 3. Validate strategy tailoring prompt
	if err := validateOptionalGoTemplate("graph.strategy_tailor_prompt", c.StrategyTailorPrompt); err != nil {
		return err
	}
	return nil
}

// RenderStrategyTailorPrompt compiles `graph.strategy_tailor_prompt` from `graph.yaml`.
func (c GraphCoreConfig) RenderStrategyTailorPrompt(data StrategyTailorData) (persona string, prompt string, err error) {
	rawPrompt := strings.TrimSpace(c.StrategyTailorPrompt)
	if rawPrompt == "" {
		return "", "", fmt.Errorf("graph core config is missing 'strategy_tailor_prompt'")
	}
	tmpl, err := template.New("strategy_tailor_prompt").Option("missingkey=error").Parse(rawPrompt)
	if err != nil {
		return "", "", fmt.Errorf("parsing strategy_tailor_prompt: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", "", fmt.Errorf("executing strategy_tailor_prompt: %w", err)
	}
	return strings.TrimSpace(c.StrategyTailorPersona), strings.TrimSpace(buf.String()), nil
}

// BoolPtr returns a pointer to b (convenience helper for constructing TaggingProfileSpec.AutoStampEpoch).
func BoolPtr(b bool) *bool {
	return &b
}

// GraphRules decodes and validates the active `graph` core config from r, returning
// (cfg, true, nil) when present, (zero, false, nil) when unconfigured, or a validation error.
func (r *Registry) GraphRules() (GraphCoreConfig, bool, error) {
	if r == nil {
		return GraphCoreConfig{}, false, nil
	}
	r.mu.RLock()
	node, exists := r.core["graph"]
	r.mu.RUnlock()
	if !exists {
		return GraphCoreConfig{}, false, nil
	}

	var cfg GraphCoreConfig
	if err := node.Decode(&cfg); err != nil {
		return GraphCoreConfig{}, true, fmt.Errorf("decoding graph core config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return GraphCoreConfig{}, true, err
	}
	return cfg, true, nil
}