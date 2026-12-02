package thinkspace

import "github.com/tinywideclouds.com/thinkspace/internal/workbench"

// AppConfig defines the server's global capabilities and supported domain environments.
type AppConfig struct {
	SupportedThinkStates []string `json:"supported_think_states"`
}

// SpaceState stores the persistent environmental configuration for a physical ThinkSpace,
// including optional references to one or more external Git repositories mounted in workbench/.
type SpaceState struct {
	ThinkState    string                `json:"think_state"`
	RepoURL       string                `json:"repo_url,omitempty"`
	DefaultBranch string                `json:"default_branch,omitempty"`
	Repos         []workbench.RepoMount `json:"repos,omitempty"`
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

// SpaceSettings stores user workflow and UI preferences for a physical ThinkSpace.
// Empty ChallengeTrigger / ChallengeRetention / ImagePolicy values are omitted on purely local spaces
// and inherit safe defaults when needed.
type SpaceSettings struct {
	ReviewPolicy              ReviewPolicySettings `json:"review_policy"`
	WorkerReviewPolicy        ReviewPolicySettings `json:"worker_review_policy"`
	Bundle                    BundleSettings       `json:"bundle,omitempty"`
	AllowGuidedEpic           bool                 `json:"allow_guided_epic"`
	AllowAgenticEpic          bool                 `json:"allow_agentic_epic"`
	GuidedAutoContinueSeconds int                  `json:"guided_auto_continue_seconds"`
	ChallengeTrigger          string               `json:"challenge_trigger,omitempty"`
	ChallengeRetention        string               `json:"challenge_retention,omitempty"`
	ImagePolicy               ImagePolicy          `json:"image_policy,omitempty"`
}
