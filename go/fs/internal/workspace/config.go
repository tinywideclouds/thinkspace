package workspace

// AppConfig defines the server's global capabilities and supported domain environments.
type AppConfig struct {
	SupportedThinkStates []string `json:"supported_think_states"`
}

// RepoMount describes an external Git repository mounted under <spaceID>/workbench/<Name>/.
type RepoMount struct {
	Name          string `json:"name"`
	RepoURL       string `json:"repo_url"`
	DefaultBranch string `json:"default_branch,omitempty"`
	ThinkState    string `json:"think_state,omitempty"`
}

// SpaceState stores the persistent environmental configuration for a physical ThinkSpace,
// including optional references to one or more external Git repositories mounted in workbench/.
type SpaceState struct {
	ThinkState    string      `json:"think_state"`
	RepoURL       string      `json:"repo_url,omitempty"`
	DefaultBranch string      `json:"default_branch,omitempty"`
	Repos         []RepoMount `json:"repos,omitempty"`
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
type SpaceSettings struct {
	ReviewPolicy       ReviewPolicySettings `json:"review_policy"`
	WorkerReviewPolicy ReviewPolicySettings `json:"worker_review_policy"`
	Bundle             BundleSettings       `json:"bundle,omitempty"`
}
