package thinkstate

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Runtime identifies whether a SourceRoot executes on the local host or inside an isolated container.
type Runtime string

const (
	RuntimeUnspecified Runtime = ""
	RuntimeLocal       Runtime = "local"
	RuntimeContainer   Runtime = "container"
)

// NormalizeRuntime canonicalizes raw into RuntimeLocal or RuntimeContainer, returning RuntimeUnspecified if unrecognized.
func NormalizeRuntime(raw Runtime) Runtime {
	switch Runtime(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case RuntimeLocal:
		return RuntimeLocal
	case RuntimeContainer:
		return RuntimeContainer
	default:
		return RuntimeUnspecified
	}
}

// EffectiveRuntime resolves the ThinkState's preferred Runtime, defaulting to RuntimeLocal when unset.
func (c Config) EffectiveRuntime() Runtime {
	if norm := NormalizeRuntime(c.Runtime); norm != RuntimeUnspecified {
		return norm
	}
	return RuntimeLocal
}

// SupportsContainerRuntime reports whether the ThinkState is configured to run in a managed container
// (either because its default runtime is "container", its driver is "plugin", or it declares a container image).
func (c Config) SupportsContainerRuntime() bool {
	return c.EffectiveRuntime() == RuntimeContainer ||
		strings.EqualFold(strings.TrimSpace(c.Driver), "plugin") ||
		strings.TrimSpace(c.Plugin.Image) != ""
}

// HasToolchain reports whether the ThinkState declares any verification commands, challenge commands,
// or toolchain requirements (false for pure editorial/prose ThinkStates such as concept or intake).
func (c Config) HasToolchain() bool {
	return len(c.Toolchain.PreVerify) > 0 ||
		len(c.Toolchain.Verify) > 0 ||
		len(c.Toolchain.Requirements) > 0 ||
		(c.Challenge.Enabled && len(c.Challenge.Verify) > 0)
}

// EffectiveDefaultLocalVerify returns the initial local verification level for this ThinkState.
// Non-toolchain ThinkStates return VerifyLevelUnspecified; toolchain ThinkStates honor an explicit
// YAML `local_verify` hint and otherwise default strictly to VerifyLevelSafe.
func (c Config) EffectiveDefaultLocalVerify() LocalVerifyLevel {
	if explicit := NormalizeVerifyLevel(c.LocalVerify); explicit != VerifyLevelUnspecified {
		return explicit
	}
	if !c.HasToolchain() {
		return VerifyLevelUnspecified
	}
	return VerifyLevelSafe
}

// AllVerifyCommands returns the ordered, deduplicated list of all configured pre_verify and verify commands.
func (c Config) AllVerifyCommands() []VerifyCommand {
	seen := make(map[string]bool)
	var out []VerifyCommand
	add := func(cmds []VerifyCommand) {
		for _, entry := range cmds {
			trimmed := strings.TrimSpace(entry.Cmd)
			if trimmed == "" || seen[trimmed] {
				continue
			}
			seen[trimmed] = true
			out = append(out, VerifyCommand{
				Cmd:       trimmed,
				SafeLocal: entry.SafeLocal,
			})
		}
	}
	add(c.Toolchain.PreVerify)
	add(c.Toolchain.Verify)
	return out
}

// CommandsForLevel returns the deduplicated active and skipped command strings across pre_verify and verify at level.
func (c Config) CommandsForLevel(level LocalVerifyLevel) (active []string, skipped []string) {
	return FilterVerifyCommands(c.AllVerifyCommands(), level)
}

// ModelSpec describes the resolved model family, concrete model identifier, semantic intention,
// reasoning effort level, default bundle strategy, and optional pre-chunk fallback model for a cognitive role invocation.
type ModelSpec struct {
	Intention        string         `yaml:"intention,omitempty" json:"intention,omitempty"`
	Family           string         `yaml:"family" json:"family"`
	Name             string         `yaml:"name" json:"name"`
	Thinking         string         `yaml:"thinking,omitempty" json:"thinking,omitempty"`
	BundleStrategy   BundleStrategy `yaml:"bundle_strategy,omitempty" json:"bundle_strategy,omitempty"`
	FallbackFamily   string         `yaml:"fallback_family,omitempty" json:"fallback_family,omitempty"`
	FallbackName     string         `yaml:"fallback_name,omitempty" json:"fallback_name,omitempty"`
	FallbackThinking string         `yaml:"fallback_thinking,omitempty" json:"fallback_thinking,omitempty"`
}

// FallbackSpec returns the secondary ModelSpec to try when the primary model fails before streaming any chunks.
func (m ModelSpec) FallbackSpec() (ModelSpec, bool) {
	fbName := strings.TrimSpace(m.FallbackName)
	if fbName == "" || fbName == strings.TrimSpace(m.Name) {
		return ModelSpec{}, false
	}
	fbFamily := strings.TrimSpace(m.FallbackFamily)
	if fbFamily == "" {
		fbFamily = strings.TrimSpace(m.Family)
	}
	if fbFamily == "" {
		fbFamily = "gemini"
	}
	fbThinking := strings.TrimSpace(m.FallbackThinking)
	if fbThinking == "" {
		fbThinking = strings.TrimSpace(m.Thinking)
	}
	return ModelSpec{
		Intention:      m.Intention,
		Family:         fbFamily,
		Name:           fbName,
		Thinking:       fbThinking,
		BundleStrategy: m.BundleStrategy,
	}, true
}

// ShortcutConfig defines a ThinkState-scoped UI shortcut that pairs a canned
// core instruction with explicit role/flow routing.
type ShortcutConfig struct {
	ID          string `yaml:"id" json:"id"`
	Slash       string `yaml:"slash,omitempty" json:"slash,omitempty"`
	Label       string `yaml:"label" json:"label"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Role        string `yaml:"role,omitempty" json:"role,omitempty"`
	Flow        string `yaml:"flow,omitempty" json:"flow,omitempty"`
	Prompt      string `yaml:"prompt" json:"prompt"`
}

// PluginConfig configures external gRPC & Docker settings when driver: "plugin" or runtime: "container".
type PluginConfig struct {
	Image               string            `yaml:"image,omitempty" json:"image,omitempty"`
	Endpoint            string            `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	WorkbenchEndpoint   string            `yaml:"workbench_endpoint,omitempty" json:"workbench_endpoint,omitempty"`
	ChallengeFileSuffix string            `yaml:"challenge_file_suffix,omitempty" json:"challenge_file_suffix,omitempty"`
	CacheMounts         map[string]string `yaml:"cache_mounts,omitempty" json:"cache_mounts,omitempty"`
	Env                 map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	MemoryMB            int64             `yaml:"memory_mb,omitempty" json:"memory_mb,omitempty"`
	CPUs                float64           `yaml:"cpus,omitempty" json:"cpus,omitempty"`
}

// Config represents the root YAML configuration for a ThinkState.
type Config struct {
	Type                string                                `yaml:"type"`
	Driver              string                                `yaml:"driver,omitempty"`
	Runtime             Runtime                               `yaml:"runtime,omitempty"`
	LocalVerify         LocalVerifyLevel                      `yaml:"local_verify,omitempty"`
	Name                string                                `yaml:"name"`
	DefaultFlow         string                                `yaml:"default_flow,omitempty"`
	SystemPrompt        string                                `yaml:"system_prompt"`
	ScaffoldDirectories []string                              `yaml:"scaffold_directories,omitempty"`
	Shortcuts           []ShortcutConfig                      `yaml:"shortcuts,omitempty"`
	Timeouts            TimeoutsConfig                        `yaml:"timeouts"`
	Roles               RolesConfig                           `yaml:"roles"`
	Memory              MemoryConfig                          `yaml:"memory"`
	BundleStrategies    map[BundleStrategy]BundleStrategySpec `yaml:"bundle_strategies,omitempty"`
	Options             map[string]any                        `yaml:"options,omitempty"`
	Plugin              PluginConfig                          `yaml:"plugin,omitempty"`
	Toolchain           ToolchainConfig                       `yaml:"toolchain"`
	Challenge           ChallengeConfig                       `yaml:"challenge,omitempty"`
}

type ToolchainConfig struct {
	MarkerFiles  []string               `yaml:"marker_files,omitempty" json:"marker_files,omitempty"`
	Requirements []ToolchainRequirement `yaml:"requirements,omitempty" json:"requirements,omitempty"`
	PreVerify    []VerifyCommand        `yaml:"pre_verify,omitempty" json:"pre_verify,omitempty"`
	Verify       []VerifyCommand        `yaml:"verify,omitempty" json:"verify,omitempty"`
}

func (t ToolchainConfig) Clone() ToolchainConfig {
	return ToolchainConfig{
		MarkerFiles:  slices.Clone(t.MarkerFiles),
		Requirements: slices.Clone(t.Requirements),
		PreVerify:    slices.Clone(t.PreVerify),
		Verify:       slices.Clone(t.Verify),
	}
}

type TimeoutsConfig struct {
	TurnSeconds   int `yaml:"turn_seconds"`
	IdleSeconds   int `yaml:"idle_seconds,omitempty"`
	AgentSeconds  int `yaml:"agent_seconds"`
	VerifySeconds int `yaml:"verify_seconds"`
}

type RoleConfig struct {
	Intention        string         `yaml:"intention,omitempty"`
	Family           string         `yaml:"family,omitempty"`
	Model            string         `yaml:"model,omitempty"`
	Thinking         string         `yaml:"thinking,omitempty"`
	BundleStrategy   BundleStrategy `yaml:"bundle_strategy,omitempty"`
	FallbackFamily   string         `yaml:"fallback_family,omitempty"`
	FallbackModel    string         `yaml:"fallback_model,omitempty"`
	FallbackThinking string         `yaml:"fallback_thinking,omitempty"`
	MaxTokens        int            `yaml:"max_tokens,omitempty"`
	SystemPrompt     string         `yaml:"system_prompt,omitempty"`
}

func (r RoleConfig) isConfigured() bool {
	return strings.TrimSpace(r.Intention) != "" ||
		strings.TrimSpace(r.Model) != "" ||
		strings.TrimSpace(r.SystemPrompt) != ""
}

func (r RoleConfig) spec() ModelSpec {
	return ModelSpec{
		Intention:        strings.TrimSpace(r.Intention),
		Family:           strings.TrimSpace(r.Family),
		Name:             strings.TrimSpace(r.Model),
		Thinking:         strings.TrimSpace(r.Thinking),
		BundleStrategy:   NormalizeBundleStrategy(r.BundleStrategy),
		FallbackFamily:   strings.TrimSpace(r.FallbackFamily),
		FallbackName:     strings.TrimSpace(r.FallbackModel),
		FallbackThinking: strings.TrimSpace(r.FallbackThinking),
	}
}

type ChatConfig struct {
	Intention        string         `yaml:"intention,omitempty"`
	Family           string         `yaml:"family,omitempty"`
	Model            string         `yaml:"model,omitempty"`
	Thinking         string         `yaml:"thinking,omitempty"`
	BundleStrategy   BundleStrategy `yaml:"bundle_strategy,omitempty"`
	FallbackFamily   string         `yaml:"fallback_family,omitempty"`
	FallbackModel    string         `yaml:"fallback_model,omitempty"`
	FallbackThinking string         `yaml:"fallback_thinking,omitempty"`
	MaxTokens        int            `yaml:"max_tokens,omitempty"`
	SystemPrompt     string         `yaml:"system_prompt,omitempty"`
	Tools            ToolsConfig    `yaml:"tools"`
}

type ManagerConfig struct {
	Intention        string         `yaml:"intention,omitempty"`
	Family           string         `yaml:"family,omitempty"`
	Model            string         `yaml:"model,omitempty"`
	Thinking         string         `yaml:"thinking,omitempty"`
	BundleStrategy   BundleStrategy `yaml:"bundle_strategy,omitempty"`
	FallbackFamily   string         `yaml:"fallback_family,omitempty"`
	FallbackModel    string         `yaml:"fallback_model,omitempty"`
	FallbackThinking string         `yaml:"fallback_thinking,omitempty"`
	SystemPrompt     string         `yaml:"system_prompt,omitempty"`
	Tools            ToolsConfig    `yaml:"tools"`
}

type WorkerConfig struct {
	Intention                string            `yaml:"intention,omitempty"`
	Family                   string            `yaml:"family,omitempty"`
	Model                    string            `yaml:"model,omitempty"`
	Thinking                 string            `yaml:"thinking,omitempty"`
	BundleStrategy           BundleStrategy    `yaml:"bundle_strategy,omitempty"`
	FallbackFamily           string            `yaml:"fallback_family,omitempty"`
	FallbackModel            string            `yaml:"fallback_model,omitempty"`
	FallbackThinking         string            `yaml:"fallback_thinking,omitempty"`
	MaxTokens                int               `yaml:"max_tokens,omitempty"`
	SystemPrompt             string            `yaml:"system_prompt,omitempty"`
	PatchFormat              string            `yaml:"patch_format,omitempty"`
	PatcherInstructions      string            `yaml:"patcher_instructions,omitempty"`
	ModelPatchFormats        map[string]string `yaml:"model_patch_formats,omitempty"`
	ModelPatcherInstructions map[string]string `yaml:"model_patcher_instructions,omitempty"`
	RetryPrompt              string            `yaml:"retry_prompt,omitempty"`
}

type RolesConfig struct {
	Chat            ChatConfig            `yaml:"chat,omitempty"`
	Manager         ManagerConfig         `yaml:"manager"`
	Planner         RoleConfig            `yaml:"planner,omitempty"`
	WaveReviewer    RoleConfig            `yaml:"wave_reviewer,omitempty"`
	Worker          WorkerConfig          `yaml:"worker"`
	Challenger      RoleConfig            `yaml:"challenger,omitempty"`
	Synthesis       RoleConfig            `yaml:"synthesis,omitempty"`
	Scout           RoleConfig            `yaml:"scout,omitempty"`
	MemoryDistiller RoleConfig            `yaml:"memory_distiller,omitempty"`
	Extra           map[string]RoleConfig `yaml:",inline"`
}

func (w WorkerConfig) PatcherSpecForModel(workerModel string, defaultFormat string) (format string, instructions string) {
	format = strings.TrimSpace(w.PatchFormat)
	if format == "" {
		format = defaultFormat
	}
	instructions = w.PatcherInstructions

	trimmedModel := strings.TrimSpace(workerModel)
	if trimmedModel != "" {
		if overrideFmt, ok := w.ModelPatchFormats[trimmedModel]; ok && strings.TrimSpace(overrideFmt) != "" {
			format = strings.TrimSpace(overrideFmt)
		}
		if overrideInstr, ok := w.ModelPatcherInstructions[trimmedModel]; ok && strings.TrimSpace(overrideInstr) != "" {
			instructions = overrideInstr
		}
	}
	return format, instructions
}

type ToolsConfig struct {
	EscalateToArchitect ToolEscalateConfig         `yaml:"escalate_to_architect"`
	ProposeChange       ToolProposeChangeConfig    `yaml:"propose_change"`
	ProposeGuidedEpic   ToolProposeEpicConfig      `yaml:"propose_guided_epic"`
	ProposeEpic         ToolProposeEpicConfig      `yaml:"propose_epic"`
	InspectWorkspace    ToolInspectWorkspaceConfig `yaml:"inspect_workspace"`
	QueryLens           ToolQueryLensConfig        `yaml:"query_lens"`
	CreateDigest        ToolCreateDigestConfig     `yaml:"create_digest"`
}

type ToolInspectWorkspaceConfig struct {
	Description           string `yaml:"description"`
	QuestionDescription   string `yaml:"question_description"`
	PathsDescription      string `yaml:"paths_description"`
	ThinkStateDescription string `yaml:"think_state_description"`
}

type ToolEscalateConfig struct {
	Description                string `yaml:"description"`
	ObjectiveDescription       string `yaml:"objective_description"`
	AssignedTagsDescription    string `yaml:"assigned_tags_description"`
	ContextBriefDescription    string `yaml:"context_brief_description"`
	RecommendedFlowDescription string `yaml:"recommended_flow_description"`
}

type ToolCreateDigestConfig struct {
	Description            string `yaml:"description"`
	TopicNameDescription   string `yaml:"topic_name_description"`
	TagsDescription        string `yaml:"tags_description"`
	InstructionDescription string `yaml:"instruction_description"`
	IsStickyDescription    string `yaml:"is_sticky_description"`
}

type ToolProposeChangeConfig struct {
	MaxAgents                int    `yaml:"max_agents,omitempty"`
	Description              string `yaml:"description"`
	IntentionDescription     string `yaml:"intention_description"`
	AssignedTagsDescription  string `yaml:"assigned_tags_description"`
	AgentCountDescription    string `yaml:"agent_count_description"`
	ContextDigestDescription string `yaml:"context_digest_description"`
	InstructionDescription   string `yaml:"instruction_description"`
	TargetFilesDescription   string `yaml:"target_files_description"`
}

type ToolProposeEpicConfig struct {
	Description             string `yaml:"description"`
	GoalDescription         string `yaml:"goal_description"`
	AssignedTagsDescription string `yaml:"assigned_tags_description"`
	InvariantsDescription   string `yaml:"invariants_description"`
	ScopeFilesDescription   string `yaml:"scope_files_description"`
}

type ToolQueryLensConfig struct {
	Description          string `yaml:"description"`
	TagDescription       string `yaml:"tag_description"`
	ReasoningDescription string `yaml:"reasoning_description"`
}

// TagInheritance controls whether conversational model replies automatically inherit
// active focus tags onto their graph node mutations.
type TagInheritance string

const (
	TagInheritanceUnspecified  TagInheritance = ""
	TagInheritanceActive       TagInheritance = "active"        // Cohesive default: inherit active focus tags
	TagInheritanceUmbrellaOnly TagInheritance = "umbrella_only" // Episodic/Journal: auto-stamp only umbrella tags unless /tag or warm-in is active
	TagInheritanceNone         TagInheritance = "none"          // Manual/Digest-only: do not auto-stamp conversational replies
)

// NormalizeTagInheritance canonicalizes raw into a known TagInheritance mode.
func NormalizeTagInheritance(raw TagInheritance) TagInheritance {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "active", "sticky", "cohesive", "all":
		return TagInheritanceActive
	case "umbrella_only", "umbrella", "episodic":
		return TagInheritanceUmbrellaOnly
	case "none", "off", "manual":
		return TagInheritanceNone
	default:
		return TagInheritanceUnspecified
	}
}

type MemoryConfig struct {
	DigestProfile    string         `yaml:"digest_profile,omitempty"`
	TaxonomyProfile  string         `yaml:"taxonomy_profile,omitempty"`
	TagInheritance   TagInheritance `yaml:"tag_inheritance,omitempty"`
	TriggerThreshold int            `yaml:"trigger_threshold"`
	MaxVolatile      int            `yaml:"max_volatile"`
	ActiveBuffer     int            `yaml:"active_buffer"`
	FocusDepth       int            `yaml:"focus_depth"`
}

func (c Config) HasChatRole() bool {
	return strings.TrimSpace(c.Roles.Chat.Intention) != "" ||
		strings.TrimSpace(c.Roles.Chat.Model) != "" ||
		strings.TrimSpace(c.Roles.Chat.SystemPrompt) != "" ||
		strings.TrimSpace(c.Roles.Chat.Tools.EscalateToArchitect.Description) != "" ||
		strings.TrimSpace(c.Roles.Chat.Tools.InspectWorkspace.Description) != "" ||
		strings.TrimSpace(c.Roles.Chat.Tools.QueryLens.Description) != ""
}

func (c Config) EffectiveInspectWorkspaceTools(role string) ToolInspectWorkspaceConfig {
	if strings.EqualFold(strings.TrimSpace(role), "chat") && c.Roles.Chat.Tools.InspectWorkspace.Description != "" {
		return c.Roles.Chat.Tools.InspectWorkspace
	}
	return c.Roles.Manager.Tools.InspectWorkspace
}

func (c Config) EffectiveQueryLensTools(role string) ToolQueryLensConfig {
	if strings.EqualFold(strings.TrimSpace(role), "chat") && c.Roles.Chat.Tools.QueryLens.Description != "" {
		return c.Roles.Chat.Tools.QueryLens
	}
	return c.Roles.Manager.Tools.QueryLens
}

func (c Config) EffectiveCreateDigestTools(role string) ToolCreateDigestConfig {
	if strings.EqualFold(strings.TrimSpace(role), "chat") && c.Roles.Chat.Tools.CreateDigest.Description != "" {
		return c.Roles.Chat.Tools.CreateDigest
	}
	return c.Roles.Manager.Tools.CreateDigest
}

func (c *Config) ApplyDefaults() {
	if c.Timeouts.TurnSeconds <= 0 {
		c.Timeouts.TurnSeconds = 900
	}
	if c.Timeouts.IdleSeconds <= 0 {
		c.Timeouts.IdleSeconds = 180
	}
	if c.Timeouts.AgentSeconds <= 0 {
		c.Timeouts.AgentSeconds = 60
	}
	if c.Timeouts.VerifySeconds <= 0 {
		c.Timeouts.VerifySeconds = 15
	}
	if c.Memory.TriggerThreshold <= 0 {
		c.Memory.TriggerThreshold = 12
	}
	if c.Memory.MaxVolatile <= 0 {
		c.Memory.MaxVolatile = 20
	}
	if c.Memory.ActiveBuffer <= 0 {
		c.Memory.ActiveBuffer = 6
	}
	if c.Memory.FocusDepth <= 0 {
		c.Memory.FocusDepth = 3
	}
	if len(c.ScaffoldDirectories) == 0 {
		c.ScaffoldDirectories = []string{"docs"}
	}
	c.Runtime = c.EffectiveRuntime()
	c.LocalVerify = NormalizeVerifyLevel(c.LocalVerify)
	c.Plugin.Image = strings.TrimSpace(c.Plugin.Image)
	c.Plugin.Endpoint = strings.TrimSpace(c.Plugin.Endpoint)
	c.Plugin.WorkbenchEndpoint = strings.TrimSpace(c.Plugin.WorkbenchEndpoint)
	c.Plugin.ChallengeFileSuffix = strings.TrimSpace(c.Plugin.ChallengeFileSuffix)
	if len(c.Plugin.CacheMounts) > 0 {
		cleanedMounts := make(map[string]string, len(c.Plugin.CacheMounts))
		for k, v := range c.Plugin.CacheMounts {
			vol := strings.TrimSpace(k)
			target := strings.TrimSpace(v)
			if vol != "" && target != "" {
				cleanedMounts[vol] = target
			}
		}
		c.Plugin.CacheMounts = cleanedMounts
	}
	if len(c.Plugin.Env) > 0 {
		c.Plugin.Env = maps.Clone(c.Plugin.Env)
	}
	if len(c.BundleStrategies) > 0 {
		cleanedStrategies := make(map[BundleStrategy]BundleStrategySpec, len(c.BundleStrategies))
		for rawKey, spec := range c.BundleStrategies {
			normKey := NormalizeBundleStrategy(rawKey)
			if normKey == BundleStrategyUnspecified || normKey == BundleStrategyAuto {
				continue
			}
			spec.Strategy = normKey
			spec.Mapbook = NormalizeMapbookTier(spec.Mapbook)
			spec.LensStability = NormalizeLensStability(spec.LensStability)
			cleanedStrategies[normKey] = spec
		}
		c.BundleStrategies = cleanedStrategies
	}

	for i := range c.Toolchain.Requirements {
		req := &c.Toolchain.Requirements[i]
		req.ID = strings.TrimSpace(req.ID)
		req.Name = strings.TrimSpace(req.Name)
		if req.Name == "" {
			req.Name = req.ID
		}
		req.CheckCmd = strings.TrimSpace(req.CheckCmd)
		req.RequiredFor = req.EffectiveRequiredFor()
		req.InstallHint = strings.TrimSpace(req.InstallHint)
	}

	c.Roles.Chat.BundleStrategy = NormalizeBundleStrategy(c.Roles.Chat.BundleStrategy)
	c.Roles.Manager.BundleStrategy = NormalizeBundleStrategy(c.Roles.Manager.BundleStrategy)
	c.Roles.Worker.BundleStrategy = NormalizeBundleStrategy(c.Roles.Worker.BundleStrategy)
	c.Roles.Planner.BundleStrategy = NormalizeBundleStrategy(c.Roles.Planner.BundleStrategy)
	c.Roles.WaveReviewer.BundleStrategy = NormalizeBundleStrategy(c.Roles.WaveReviewer.BundleStrategy)
	c.Roles.Challenger.BundleStrategy = NormalizeBundleStrategy(c.Roles.Challenger.BundleStrategy)
	c.Roles.Synthesis.BundleStrategy = NormalizeBundleStrategy(c.Roles.Synthesis.BundleStrategy)
	c.Roles.Scout.BundleStrategy = NormalizeBundleStrategy(c.Roles.Scout.BundleStrategy)
	c.Roles.MemoryDistiller.BundleStrategy = NormalizeBundleStrategy(c.Roles.MemoryDistiller.BundleStrategy)

	if strings.TrimSpace(c.Roles.Manager.Model) == "" && strings.TrimSpace(c.Roles.Manager.Intention) == "" {
		c.Roles.Manager.Model = "default-manager-model"
	}
	if strings.TrimSpace(c.Roles.Manager.Family) == "" {
		c.Roles.Manager.Family = "gemini"
	}
	if strings.TrimSpace(c.Roles.Worker.Model) == "" && strings.TrimSpace(c.Roles.Worker.Intention) == "" {
		c.Roles.Worker.Model = "default-worker-model"
	}
	if strings.TrimSpace(c.Roles.Worker.Family) == "" {
		c.Roles.Worker.Family = "gemini"
	}
	if c.HasChatRole() && strings.TrimSpace(c.Roles.Chat.Model) == "" && strings.TrimSpace(c.Roles.Chat.Intention) == "" {
		c.Roles.Chat.Intention = c.Roles.Manager.Intention
		c.Roles.Chat.Family = c.Roles.Manager.Family
		c.Roles.Chat.Model = c.Roles.Manager.Model
		c.Roles.Chat.FallbackFamily = c.Roles.Manager.FallbackFamily
		c.Roles.Chat.FallbackModel = c.Roles.Manager.FallbackModel
		c.Roles.Chat.FallbackThinking = c.Roles.Manager.FallbackThinking
		if strings.TrimSpace(c.Roles.Chat.Thinking) == "" {
			c.Roles.Chat.Thinking = c.Roles.Manager.Thinking
		}
	}
	for name, roleCfg := range c.Roles.Extra {
		roleCfg.BundleStrategy = NormalizeBundleStrategy(roleCfg.BundleStrategy)
		if strings.TrimSpace(roleCfg.Model) == "" && strings.TrimSpace(roleCfg.Intention) == "" {
			roleCfg.Intention = c.Roles.Manager.Intention
			roleCfg.Family = c.Roles.Manager.Family
			roleCfg.Model = c.Roles.Manager.Model
			roleCfg.FallbackFamily = c.Roles.Manager.FallbackFamily
			roleCfg.FallbackModel = c.Roles.Manager.FallbackModel
			roleCfg.FallbackThinking = c.Roles.Manager.FallbackThinking
			if strings.TrimSpace(roleCfg.Thinking) == "" {
				roleCfg.Thinking = c.Roles.Manager.Thinking
			}
		}
		c.Roles.Extra[name] = roleCfg
	}
	c.Challenge.ApplyDefaults()
}

func combinePrompts(rootPrompt string, rolePrompt string) string {
	var parts []string
	if rootPrompt != "" {
		parts = append(parts, rootPrompt)
	}
	if rolePrompt != "" {
		parts = append(parts, rolePrompt)
	}
	return strings.Join(parts, "\n\n")
}

func (c Config) ChatSystemPrompt() string {
	if !c.HasChatRole() {
		return c.ManagerSystemPrompt()
	}
	return combinePrompts(c.SystemPrompt, c.Roles.Chat.SystemPrompt)
}

func (c Config) ManagerSystemPrompt() string {
	return combinePrompts(c.SystemPrompt, c.Roles.Manager.SystemPrompt)
}

func (c Config) WorkerSystemPrompt() string {
	return combinePrompts(c.SystemPrompt, c.Roles.Worker.SystemPrompt)
}

const defaultScoutSystemPrompt = `You are a Read-Only Codebase & Workspace Scout.
Answer the caller's exact question concisely and accurately using ONLY the materialized workspace files and mapbook in your context.
Cite concrete file paths, types, functions, and implementation details, and explicitly state if any requested detail is absent from the inspected files. Do not propose or generate patch blocks.`

func (c Config) RoleSystemPrompt(role string) string {
	key := strings.ToLower(strings.TrimSpace(role))
	switch key {
	case "", "manager", "milestone_summary", "synthesis_review":
		return c.ManagerSystemPrompt()
	case "chat":
		return c.ChatSystemPrompt()
	case "planner":
		if strings.TrimSpace(c.Roles.Planner.SystemPrompt) != "" {
			return combinePrompts(c.SystemPrompt, c.Roles.Planner.SystemPrompt)
		}
		return c.ManagerSystemPrompt()
	case "wave_reviewer":
		if strings.TrimSpace(c.Roles.WaveReviewer.SystemPrompt) != "" {
			return combinePrompts(c.SystemPrompt, c.Roles.WaveReviewer.SystemPrompt)
		}
		return c.ManagerSystemPrompt()
	case "worker":
		return c.WorkerSystemPrompt()
	case "challenger":
		if strings.TrimSpace(c.Roles.Challenger.SystemPrompt) != "" {
			return combinePrompts(c.SystemPrompt, c.Roles.Challenger.SystemPrompt)
		}
		return c.WorkerSystemPrompt()
	case "synthesis":
		if strings.TrimSpace(c.Roles.Synthesis.SystemPrompt) != "" {
			return combinePrompts(c.SystemPrompt, c.Roles.Synthesis.SystemPrompt)
		}
		return c.WorkerSystemPrompt()
	case "scout":
		if strings.TrimSpace(c.Roles.Scout.SystemPrompt) != "" {
			return combinePrompts(c.SystemPrompt, c.Roles.Scout.SystemPrompt)
		}
		return combinePrompts(c.SystemPrompt, defaultScoutSystemPrompt)
	case "memory_distiller":
		if strings.TrimSpace(c.Roles.MemoryDistiller.SystemPrompt) != "" {
			return combinePrompts(c.SystemPrompt, c.Roles.MemoryDistiller.SystemPrompt)
		}
		return c.WorkerSystemPrompt()
	default:
		if extra, ok := c.Roles.Extra[key]; ok {
			return combinePrompts(c.SystemPrompt, extra.SystemPrompt)
		}
		return c.WorkerSystemPrompt()
	}
}

func inheritSpec(candidate ModelSpec, fallback ModelSpec) ModelSpec {
	out := candidate
	if out.Name == "" && out.Intention == "" {
		out = fallback
	}
	if out.Family == "" {
		out.Family = fallback.Family
	}
	if out.Family == "" {
		out.Family = "gemini"
	}
	if out.Thinking == "" && out.Intention == "" && out.Name == fallback.Name {
		out.Thinking = fallback.Thinking
	}
	if NormalizeBundleStrategy(out.BundleStrategy) == BundleStrategyUnspecified && out.Name == fallback.Name {
		out.BundleStrategy = NormalizeBundleStrategy(fallback.BundleStrategy)
	}
	if out.FallbackName == "" && out.Name == fallback.Name {
		out.FallbackFamily = fallback.FallbackFamily
		out.FallbackName = fallback.FallbackName
		out.FallbackThinking = fallback.FallbackThinking
	}
	return out
}

func (c Config) RoleModelSpec(role string) ModelSpec {
	mgrSpec := ModelSpec{
		Intention:        strings.TrimSpace(c.Roles.Manager.Intention),
		Family:           strings.TrimSpace(c.Roles.Manager.Family),
		Name:             strings.TrimSpace(c.Roles.Manager.Model),
		Thinking:         strings.TrimSpace(c.Roles.Manager.Thinking),
		BundleStrategy:   NormalizeBundleStrategy(c.Roles.Manager.BundleStrategy),
		FallbackFamily:   strings.TrimSpace(c.Roles.Manager.FallbackFamily),
		FallbackName:     strings.TrimSpace(c.Roles.Manager.FallbackModel),
		FallbackThinking: strings.TrimSpace(c.Roles.Manager.FallbackThinking),
	}
	if mgrSpec.Family == "" {
		mgrSpec.Family = "gemini"
	}

	wrkSpec := ModelSpec{
		Intention:        strings.TrimSpace(c.Roles.Worker.Intention),
		Family:           strings.TrimSpace(c.Roles.Worker.Family),
		Name:             strings.TrimSpace(c.Roles.Worker.Model),
		Thinking:         strings.TrimSpace(c.Roles.Worker.Thinking),
		BundleStrategy:   NormalizeBundleStrategy(c.Roles.Worker.BundleStrategy),
		FallbackFamily:   strings.TrimSpace(c.Roles.Worker.FallbackFamily),
		FallbackName:     strings.TrimSpace(c.Roles.Worker.FallbackModel),
		FallbackThinking: strings.TrimSpace(c.Roles.Worker.FallbackThinking),
	}
	if wrkSpec.Family == "" {
		wrkSpec.Family = "gemini"
	}

	chatSpec := ModelSpec{
		Intention:        strings.TrimSpace(c.Roles.Chat.Intention),
		Family:           strings.TrimSpace(c.Roles.Chat.Family),
		Name:             strings.TrimSpace(c.Roles.Chat.Model),
		Thinking:         strings.TrimSpace(c.Roles.Chat.Thinking),
		BundleStrategy:   NormalizeBundleStrategy(c.Roles.Chat.BundleStrategy),
		FallbackFamily:   strings.TrimSpace(c.Roles.Chat.FallbackFamily),
		FallbackName:     strings.TrimSpace(c.Roles.Chat.FallbackModel),
		FallbackThinking: strings.TrimSpace(c.Roles.Chat.FallbackThinking),
	}

	key := strings.ToLower(strings.TrimSpace(role))
	switch key {
	case "", "manager", "milestone_summary", "synthesis_review":
		return mgrSpec
	case "chat":
		return inheritSpec(chatSpec, mgrSpec)
	case "planner":
		return inheritSpec(c.Roles.Planner.spec(), mgrSpec)
	case "wave_reviewer":
		return inheritSpec(c.Roles.WaveReviewer.spec(), mgrSpec)
	case "worker":
		return wrkSpec
	case "challenger":
		return inheritSpec(c.Roles.Challenger.spec(), wrkSpec)
	case "synthesis":
		return inheritSpec(c.Roles.Synthesis.spec(), wrkSpec)
	case "scout":
		fallback := c.Roles.MemoryDistiller.spec()
		if fallback.Name == "" && fallback.Intention == "" {
			fallback = chatSpec
		}
		return inheritSpec(c.Roles.Scout.spec(), inheritSpec(fallback, wrkSpec))
	case "memory_distiller":
		return inheritSpec(c.Roles.MemoryDistiller.spec(), wrkSpec)
	default:
		if extra, ok := c.Roles.Extra[key]; ok {
			return inheritSpec(extra.spec(), mgrSpec)
		}
		return mgrSpec
	}
}

func (c Config) RoleModel(role string) string {
	spec := c.RoleModelSpec(role)
	if spec.Name != "" {
		return spec.Name
	}
	return spec.Intention
}

// RoleBundleStrategy returns the effective BundleStrategy for role (accounting for aside lanes
// and optional per-turn overrides). Aside lanes always default to "short" unless turnOverride
// explicitly chooses a concrete strategy ("short", "medium", or "long").
func (c Config) RoleBundleStrategy(role string, isAside bool, turnOverride BundleStrategy) BundleStrategy {
	if isAside {
		return ResolveEffectiveStrategy("aside", true, BundleStrategyShort, turnOverride)
	}
	configured := c.RoleModelSpec(role).BundleStrategy
	return ResolveEffectiveStrategy(role, false, configured, turnOverride)
}

// ResolveBundleStrategySpec resolves the concrete BundleStrategySpec for role and turnOverride,
// applying any ThinkState-scoped `bundle_strategies` overrides on Config.
func (c Config) ResolveBundleStrategySpec(
	role string,
	isAside bool,
	turnOverride BundleStrategy,
) BundleStrategySpec {
	effective := c.RoleBundleStrategy(role, isAside, turnOverride)
	spec := DefaultBundleStrategySpec(effective)
	if len(c.BundleStrategies) > 0 {
		if custom, ok := c.BundleStrategies[effective]; ok {
			spec = spec.WithOverrides(custom, nil)
		}
	}
	return spec
}

func (c Config) TurnTimeout() time.Duration {
	if c.Timeouts.TurnSeconds <= 0 {
		return 900 * time.Second
	}
	return time.Duration(c.Timeouts.TurnSeconds) * time.Second
}

func (c Config) IdleTimeout() time.Duration {
	idle := c.Timeouts.IdleSeconds
	if idle <= 0 {
		idle = 180
	}
	d := time.Duration(idle) * time.Second
	if maxTurn := c.TurnTimeout(); maxTurn > 0 && d > maxTurn {
		return maxTurn
	}
	return d
}

func (c Config) AgentTimeout() time.Duration {
	if c.Timeouts.AgentSeconds <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.Timeouts.AgentSeconds) * time.Second
}

func (c Config) VerifyTimeout() time.Duration {
	if c.Timeouts.VerifySeconds <= 0 {
		return 15 * time.Second
	}
	return time.Duration(c.VerifySecondsOrDefault()) * time.Second
}

func (c Config) VerifySecondsOrDefault() int {
	if c.Timeouts.VerifySeconds <= 0 {
		return 15
	}
	return c.Timeouts.VerifySeconds
}