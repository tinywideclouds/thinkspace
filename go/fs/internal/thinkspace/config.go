package thinkspace

import (
	"slices"
	"strings"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// AppConfig defines the server's global capabilities and supported domain environments.
type AppConfig struct {
	SupportedThinkStates []string `json:"supported_think_states"`
}

// SourceRoot describes a physical Git artifact root inside <spaceID>/workbench/<ID>/.
// Each SourceRoot owns its own Git history and runtime execution boundary ("local" vs "container"),
// while SafeLocal command filtering is configured per ThinkState in SpaceState.ThinkStates.
type SourceRoot struct {
	ID            string             `json:"id"`
	Name          string             `json:"name,omitempty"`
	Runtime       thinkstate.Runtime `json:"runtime,omitempty"`
	RepoURL       string             `json:"repo_url,omitempty"`
	DefaultBranch string             `json:"default_branch,omitempty"`
	ThinkStates   []string           `json:"think_states,omitempty"`
}

func normalizeUniqueThinkStates(states []string) []string {
	if len(states) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(states))
	var out []string
	for _, raw := range states {
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	return out
}

func (r SourceRoot) NormalizedID() string {
	return NormalizeSourceRootID(r.ID)
}

func (r SourceRoot) DisplayName() string {
	if trimmed := strings.TrimSpace(r.Name); trimmed != "" {
		return trimmed
	}
	return r.NormalizedID()
}

func (r SourceRoot) NormalizedRuntime() thinkstate.Runtime {
	return thinkstate.NormalizeRuntime(r.Runtime)
}

func (r SourceRoot) EffectiveRuntime(defaultRuntime thinkstate.Runtime) thinkstate.Runtime {
	if explicit := r.NormalizedRuntime(); explicit != thinkstate.RuntimeUnspecified {
		return explicit
	}
	if fallback := thinkstate.NormalizeRuntime(defaultRuntime); fallback != thinkstate.RuntimeUnspecified {
		return fallback
	}
	return thinkstate.RuntimeLocal
}

func (r SourceRoot) EffectiveDefaultBranch() string {
	if trimmed := strings.TrimSpace(r.DefaultBranch); trimmed != "" {
		return trimmed
	}
	return workbench.DefaultBaseBranch
}

func (r SourceRoot) Clone() SourceRoot {
	out := r
	out.ID = r.NormalizedID()
	out.Name = strings.TrimSpace(r.Name)
	out.Runtime = r.NormalizedRuntime()
	out.RepoURL = strings.TrimSpace(r.RepoURL)
	out.DefaultBranch = strings.TrimSpace(r.DefaultBranch)
	out.ThinkStates = normalizeUniqueThinkStates(r.ThinkStates)
	return out
}

// ThinkStatePolicy stores the persisted, user-editable per-ThinkState posture in space.json,
// seeded from the ThinkState YAML's `safe_local` hint when first scaffolded or configured.
type ThinkStatePolicy struct {
	SafeLocal *bool `json:"safe_local,omitempty"`
}

func (p ThinkStatePolicy) Clone() ThinkStatePolicy {
	if p.SafeLocal == nil {
		return ThinkStatePolicy{}
	}
	v := *p.SafeLocal
	return ThinkStatePolicy{SafeLocal: &v}
}

// SpaceState stores the persistent environmental configuration for a ThinkSpace:
//   - Name: optional human-readable display name for the ThinkSpace.
//   - Roots: 1..N SourceRoot entries under <spaceID>/workbench/<rootID>/ (owning local vs container runtime).
//   - ThinkStates: per-ThinkState policies such as SafeLocal execution on the local host.
type SpaceState struct {
	Name        string                      `json:"name,omitempty"`
	ThinkState  string                      `json:"think_state,omitempty"`
	Roots       []SourceRoot                `json:"roots,omitempty"`
	ThinkStates map[string]ThinkStatePolicy `json:"think_states,omitempty"`

	// Deprecated: alpha single-root fields migrated into Roots and ThinkStates by migrate_alpha.go.
	Runtime       thinkstate.Runtime    `json:"runtime,omitempty"`
	SafeLocal     bool                  `json:"safe_local,omitempty"`
	RepoURL       string                `json:"repo_url,omitempty"`
	DefaultBranch string                `json:"default_branch,omitempty"`
	Repos         []workbench.RepoMount `json:"repos,omitempty"`
}

// DisplayName returns the space's human-readable Name when set, falling back to fallbackID.
func (s SpaceState) DisplayName(fallbackID string) string {
	if trimmed := strings.TrimSpace(s.Name); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(fallbackID)
}

func (s SpaceState) synthesizedMainRoot() SourceRoot {
	var states []string
	if ts := strings.TrimSpace(s.ThinkState); ts != "" && ts != "intake" {
		states = []string{ts}
	}
	return SourceRoot{
		ID:            DefaultSourceRootID,
		Runtime:       thinkstate.NormalizeRuntime(s.Runtime),
		RepoURL:       strings.TrimSpace(s.RepoURL),
		DefaultBranch: strings.TrimSpace(s.DefaultBranch),
		ThinkStates:   states,
	}
}

// EffectiveRoots returns all configured SourceRoots in the Workbench, always including
// at least the default "main" root even on a brand-new unconfigured ThinkSpace.
func (s SpaceState) EffectiveRoots() []SourceRoot {
	if len(s.Roots) == 0 {
		return []SourceRoot{s.synthesizedMainRoot()}
	}
	out := make([]SourceRoot, 0, len(s.Roots)+1)
	hasMain := false
	for _, r := range s.Roots {
		cloned := r.Clone()
		if cloned.ID == DefaultSourceRootID {
			hasMain = true
		}
		out = append(out, cloned)
	}
	if !hasMain {
		out = slices.Insert(out, 0, SourceRoot{ID: DefaultSourceRootID})
	}
	return out
}

// Root looks up rootID (defaulting empty to "main") among configured or default roots.
func (s SpaceState) Root(rootID string) (SourceRoot, bool) {
	target := NormalizeSourceRootID(rootID)
	for _, r := range s.Roots {
		if r.NormalizedID() == target {
			return r.Clone(), true
		}
	}
	if target == DefaultSourceRootID {
		return s.synthesizedMainRoot(), true
	}
	return SourceRoot{}, false
}

// EffectiveRoot resolves rootID, returning a clean zero-value SourceRoot for rootID if not yet persisted.
func (s SpaceState) EffectiveRoot(rootID string) SourceRoot {
	if r, ok := s.Root(rootID); ok {
		return r
	}
	return SourceRoot{ID: NormalizeSourceRootID(rootID)}
}

// UpsertRoot inserts or updates a SourceRoot by its normalized ID.
func (s *SpaceState) UpsertRoot(root SourceRoot) {
	if s == nil {
		return
	}
	clean := root.Clone()
	for i := range s.Roots {
		if s.Roots[i].NormalizedID() == clean.ID {
			s.Roots[i] = clean
			return
		}
	}
	s.Roots = append(s.Roots, clean)
}

// AddThinkStateToRoot records thinkStateID on rootID's ThinkStates list if not already present.
func (s *SpaceState) AddThinkStateToRoot(rootID string, thinkStateID string) {
	if s == nil {
		return
	}
	ts := strings.TrimSpace(thinkStateID)
	if ts == "" || ts == "intake" {
		return
	}
	cur := s.EffectiveRoot(rootID)
	if !slices.Contains(cur.ThinkStates, ts) {
		cur.ThinkStates = append(cur.ThinkStates, ts)
	}
	s.UpsertRoot(cur)
}

// ThinkStateSafeLocal resolves the persisted SafeLocal reality for thinkStateID from space.json,
// falling back to yamlDefaultHint when thinkStateID has no explicit entry in space.json yet.
func (s SpaceState) ThinkStateSafeLocal(thinkStateID string, yamlDefaultHint bool) (safeLocal bool, persisted bool) {
	key := strings.TrimSpace(thinkStateID)
	if key != "" && s.ThinkStates != nil {
		if pol, ok := s.ThinkStates[key]; ok && pol.SafeLocal != nil {
			return *pol.SafeLocal, true
		}
	}
	if s.SafeLocal {
		return true, true
	}
	return yamlDefaultHint, false
}

// SetThinkStateSafeLocal persists the authoritative SafeLocal boolean for thinkStateID in space.json.
func (s *SpaceState) SetThinkStateSafeLocal(thinkStateID string, safeLocal bool) {
	if s == nil {
		return
	}
	key := strings.TrimSpace(thinkStateID)
	if key == "" {
		return
	}
	if s.ThinkStates == nil {
		s.ThinkStates = make(map[string]ThinkStatePolicy)
	}
	val := safeLocal
	s.ThinkStates[key] = ThinkStatePolicy{SafeLocal: &val}
}

// IsEffectiveRootSafeLocal reports true ONLY when rootID executes on the local host (not in a container)
// AND thinkStateID's SafeLocal policy (from space.json or cfg.DefaultSafeLocal() YAML hint) is enabled.
func (s SpaceState) IsEffectiveRootSafeLocal(rootID string, thinkStateID string, cfg thinkstate.Config) bool {
	root := s.EffectiveRoot(rootID)
	if root.EffectiveRuntime(cfg.EffectiveRuntime()) != thinkstate.RuntimeLocal {
		return false
	}
	safe, _ := s.ThinkStateSafeLocal(thinkStateID, cfg.DefaultSafeLocal())
	return safe
}

// Deprecated: NormalizedRuntime returns the default "main" root's explicit runtime; prefer Root(rootID).NormalizedRuntime().
func (s SpaceState) NormalizedRuntime() thinkstate.Runtime {
	if r, ok := s.Root(DefaultSourceRootID); ok && r.NormalizedRuntime() != thinkstate.RuntimeUnspecified {
		return r.NormalizedRuntime()
	}
	return thinkstate.NormalizeRuntime(s.Runtime)
}

// Deprecated: EffectiveRuntime resolves the default "main" root's runtime; prefer EffectiveRoot(rootID).EffectiveRuntime().
func (s SpaceState) EffectiveRuntime(defaultRuntime thinkstate.Runtime) thinkstate.Runtime {
	return s.EffectiveRoot(DefaultSourceRootID).EffectiveRuntime(defaultRuntime)
}

// Deprecated: IsEffectiveSafeLocal checks the default "main" root and primary ThinkState; prefer IsEffectiveRootSafeLocal.
func (s SpaceState) IsEffectiveSafeLocal(defaultRuntime thinkstate.Runtime) bool {
	if s.EffectiveRuntime(defaultRuntime) != thinkstate.RuntimeLocal {
		return false
	}
	safe, _ := s.ThinkStateSafeLocal(s.ThinkState, false)
	return safe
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
