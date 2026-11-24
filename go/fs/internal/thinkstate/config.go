package thinkstate

import (
	"strings"
	"time"
)

// Config represents the root YAML configuration for a ThinkState.
type Config struct {
	Type                string          `yaml:"type"`
	Driver              string          `yaml:"driver,omitempty"`
	Name                string          `yaml:"name"`
	DefaultFlow         string          `yaml:"default_flow,omitempty"`
	SystemPrompt        string          `yaml:"system_prompt"`
	ScaffoldDirectories []string        `yaml:"scaffold_directories,omitempty"`
	Timeouts            TimeoutsConfig  `yaml:"timeouts"`
	Roles               RolesConfig     `yaml:"roles"`
	Memory              MemoryConfig    `yaml:"memory"`
	Options             map[string]any  `yaml:"options,omitempty"`
	Toolchain           ToolchainConfig `yaml:"toolchain"`
}

type ToolchainConfig struct {
	MarkerFiles []string `yaml:"marker_files,omitempty"`
	PreVerify   []string `yaml:"pre_verify"`
	Verify      []string `yaml:"verify"`
}

type TimeoutsConfig struct {
	TurnSeconds   int `yaml:"turn_seconds"`
	AgentSeconds  int `yaml:"agent_seconds"`
	VerifySeconds int `yaml:"verify_seconds"`
}

// RoleConfig defines the model and persona for a specialized named role (such as "planner" or "critic").
type RoleConfig struct {
	Model        string `yaml:"model"`
	MaxTokens    int    `yaml:"max_tokens,omitempty"`
	SystemPrompt string `yaml:"system_prompt"`
}

type RolesConfig struct {
	Manager ManagerConfig         `yaml:"manager"`
	Worker  WorkerConfig          `yaml:"worker"`
	Extra   map[string]RoleConfig `yaml:",inline"`
}

type ManagerConfig struct {
	Model        string      `yaml:"model"`
	SystemPrompt string      `yaml:"system_prompt"`
	Tools        ToolsConfig `yaml:"tools"`
}

type WorkerConfig struct {
	Model                    string            `yaml:"model"`
	MaxTokens                int               `yaml:"max_tokens"`
	SystemPrompt             string            `yaml:"system_prompt"`
	PatchFormat              string            `yaml:"patch_format,omitempty"`
	PatcherInstructions      string            `yaml:"patcher_instructions"`
	ModelPatchFormats        map[string]string `yaml:"model_patch_formats,omitempty"`
	ModelPatcherInstructions map[string]string `yaml:"model_patcher_instructions,omitempty"`
	RetryPrompt              string            `yaml:"retry_prompt"`
}

// PatcherSpecForModel resolves the effective patch format and formatting instructions for workerModel,
// applying any model-specific YAML overrides before falling back to the worker defaults.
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
	ProposeChange ToolProposeChangeConfig `yaml:"propose_change"`
	ProposeEpic   ToolProposeEpicConfig   `yaml:"propose_epic"`
	QueryLens     ToolQueryLensConfig     `yaml:"query_lens"`
	CreateDigest  ToolCreateDigestConfig  `yaml:"create_digest"`
}

type ToolCreateDigestConfig struct {
	Description            string `yaml:"description"`
	TopicNameDescription   string `yaml:"topic_name_description"`
	TagsDescription        string `yaml:"tags_description"`
	InstructionDescription string `yaml:"instruction_description"`
	IsStickyDescription    string `yaml:"is_sticky_description"`
}

type ToolProposeChangeConfig struct {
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

type MemoryConfig struct {
	TriggerThreshold int `yaml:"trigger_threshold"`
	MaxVolatile      int `yaml:"max_volatile"`
	ActiveBuffer     int `yaml:"active_buffer"`
	FocusDepth       int `yaml:"focus_depth"`
}

func (c *Config) ApplyDefaults() {
	if c.Timeouts.TurnSeconds <= 0 {
		c.Timeouts.TurnSeconds = 300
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
	if c.Roles.Manager.Model == "" {
		c.Roles.Manager.Model = "default-manager-model"
	}
	if c.Roles.Worker.Model == "" {
		c.Roles.Worker.Model = "default-worker-model"
	}
	for name, roleCfg := range c.Roles.Extra {
		if strings.TrimSpace(roleCfg.Model) == "" {
			roleCfg.Model = c.Roles.Manager.Model
			c.Roles.Extra[name] = roleCfg
		}
	}
}

func (c Config) ManagerSystemPrompt() string {
	var parts []string
	if c.SystemPrompt != "" {
		parts = append(parts, c.SystemPrompt)
	}
	if c.Roles.Manager.SystemPrompt != "" {
		parts = append(parts, c.Roles.Manager.SystemPrompt)
	}
	return strings.Join(parts, "\n\n")
}

func (c Config) WorkerSystemPrompt() string {
	var parts []string
	if c.SystemPrompt != "" {
		parts = append(parts, c.SystemPrompt)
	}
	if c.Roles.Worker.SystemPrompt != "" {
		parts = append(parts, c.Roles.Worker.SystemPrompt)
	}
	return strings.Join(parts, "\n\n")
}

// RoleSystemPrompt returns the combined root + role system prompt for any named role
// ("manager", "worker", or custom roles such as "planner" or "critic").
func (c Config) RoleSystemPrompt(role string) string {
	key := strings.ToLower(strings.TrimSpace(role))
	switch key {
	case "", "manager":
		return c.ManagerSystemPrompt()
	case "worker":
		return c.WorkerSystemPrompt()
	default:
		if extra, ok := c.Roles.Extra[key]; ok {
			var parts []string
			if c.SystemPrompt != "" {
				parts = append(parts, c.SystemPrompt)
			}
			if extra.SystemPrompt != "" {
				parts = append(parts, extra.SystemPrompt)
			}
			return strings.Join(parts, "\n\n")
		}
		return c.WorkerSystemPrompt()
	}
}

// RoleModel returns the configured model identifier for any named role, falling back
// to Roles.Manager.Model for non-worker roles without an explicit model.
func (c Config) RoleModel(role string) string {
	key := strings.ToLower(strings.TrimSpace(role))
	switch key {
	case "", "manager":
		return c.Roles.Manager.Model
	case "worker":
		return c.Roles.Worker.Model
	default:
		if extra, ok := c.Roles.Extra[key]; ok && strings.TrimSpace(extra.Model) != "" {
			return extra.Model
		}
		return c.Roles.Manager.Model
	}
}

func (c Config) TurnTimeout() time.Duration {
	return time.Duration(c.Timeouts.TurnSeconds) * time.Second
}

func (c Config) AgentTimeout() time.Duration {
	return time.Duration(c.Timeouts.AgentSeconds) * time.Second
}

func (c Config) VerifyTimeout() time.Duration {
	return time.Duration(c.Timeouts.VerifySeconds) * time.Second
}
