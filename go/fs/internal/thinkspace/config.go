package thinkspace

import (
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// AppConfig defines the server's global capabilities and supported domain environments.
type AppConfig struct {
	SupportedThinkStates []string `json:"supported_think_states"`
}

// SpaceState stores the persistent environmental configuration for a physical ThinkSpace,
// including optional explicit Runtime selection ("local" vs "container"), SafeLocal execution
// (skipping `unsafe_local: true` commands when running locally without Docker), and Git repo mounts.
type SpaceState struct {
	ThinkState    string                `json:"think_state"`
	Runtime       thinkstate.Runtime    `json:"runtime,omitempty"`
	SafeLocal     bool                  `json:"safe_local,omitempty"`
	RepoURL       string                `json:"repo_url,omitempty"`
	DefaultBranch string                `json:"default_branch,omitempty"`
	Repos         []workbench.RepoMount `json:"repos,omitempty"`
}

// NormalizedRuntime returns RuntimeLocal or RuntimeContainer when explicitly set on the space,
// or RuntimeUnspecified ("") when the space inherits its ThinkState's default runtime.
func (s SpaceState) NormalizedRuntime() thinkstate.Runtime {
	return thinkstate.NormalizeRuntime(s.Runtime)
}

// EffectiveRuntime resolves the space's active runtime, preferring any explicit SpaceState.Runtime
// override before falling back to the ThinkState's configured defaultRuntime (or RuntimeLocal).
func (s SpaceState) EffectiveRuntime(defaultRuntime thinkstate.Runtime) thinkstate.Runtime {
	if explicit := s.NormalizedRuntime(); explicit != thinkstate.RuntimeUnspecified {
		return explicit
	}
	if fallback := thinkstate.NormalizeRuntime(defaultRuntime); fallback != thinkstate.RuntimeUnspecified {
		return fallback
	}
	return thinkstate.RuntimeLocal
}

// IsEffectiveSafeLocal reports true ONLY when the space is executing on the local host (not in a container)
// AND SafeLocal mode is enabled on the space.
func (s SpaceState) IsEffectiveSafeLocal(defaultRuntime thinkstate.Runtime) bool {
	return s.SafeLocal && s.EffectiveRuntime(defaultRuntime) == thinkstate.RuntimeLocal
}

// ReviewPolicySettings controls the human-in-the-loop context review heuristic.
type ReviewPolicySettings struct {
	Active         bool `json:"active"`
	MinTokens      int  `json:"min_tokens"`
	IncludePersona bool `json:"include_persona"`
}

// BundleSettings controls domain-specific prompt and context assembly rules.
type BundleSettings struct {
	MaxWorkingMemoryEvents int  `json:"max_working_memory_events,omitempty"`
	IncludeMapbookOnBoot   bool `json:"include_mapbook_on_boot"`
}

// LLMFallbackSettings stores persisted model fallback preferences and active lease bounds.
type LLMFallbackSettings struct {
	Disabled bool   `json:"disabled,omitempty"`
	Policy   string `json:"policy,omitempty"`
	Until    string `json:"until,omitempty"`
}

// SpaceSettings stores user workflow and UI preferences for a physical ThinkSpace.
// Empty optional structs/strings are omitted on disk and inherit safe defaults when needed.
type SpaceSettings struct {
	ReviewPolicy              ReviewPolicySettings `json:"review_policy"`
	WorkerReviewPolicy        ReviewPolicySettings `json:"worker_review_policy"`
	Bundle                    BundleSettings       `json:"bundle,omitempty"`
	LLMFallback               LLMFallbackSettings  `json:"llm_fallback,omitempty"`
	AllowGuidedEpic           bool                 `json:"allow_guided_epic"`
	AllowAgenticEpic          bool                 `json:"allow_agentic_epic"`
	GuidedAutoContinueSeconds int                  `json:"guided_auto_continue_seconds"`
	ChallengeTrigger          string               `json:"challenge_trigger,omitempty"`
	ChallengeRetention        string               `json:"challenge_retention,omitempty"`
	ImagePolicy               ImagePolicy          `json:"image_policy,omitempty"`
}
