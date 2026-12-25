package router

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
)

const (
	ModeOff           = "off"
	ModeManual        = "manual"
	ModeDeterministic = "deterministic"

	IntentionQuickExchange = "quick_exchange"
	IntentionSimpleChat    = "simple_chat"
	IntentionArchitect     = "architect"

	// DefaultWarmCacheTTL is the window within which a prior turn's provider prefix cache
	// is treated as warm for hysteresis decisions.
	DefaultWarmCacheTTL = 4 * time.Minute
)

// WarmPrefixHint summarizes the last completed conversational turn on the same branch
// so cache-aware routers can avoid unnecessary prefix switches on brief follow-ups.
type WarmPrefixHint struct {
	Intention       string
	Role            string
	Model           string
	ContextStrategy string
	CompletedAt     time.Time
	CachedTokens    int
}

// IsWarm reports whether the prior turn completed within ttl of now.
func (h *WarmPrefixHint) IsWarm(now time.Time, ttl time.Duration) bool {
	if h == nil || h.CompletedAt.IsZero() {
		return false
	}
	if ttl <= 0 {
		ttl = DefaultWarmCacheTTL
	}
	elapsed := now.Sub(h.CompletedAt)
	return elapsed >= 0 && elapsed <= ttl
}

// RouteRequest provides the prompt, attached bang-sources, ThinkState role availability,
// configured intentions, and warm-cache state to a TurnRouter.
type RouteRequest struct {
	Prompt         string
	ThinkState     string
	HasChatRole    bool
	ContextSources []cognition.ContextSource
	Models         config.ModelsConfig
	LastTurn       *WarmPrefixHint
	Now            time.Time
}

// RouteDecision captures the semantic intention (and optional entry-role promotion)
// chosen by a TurnRouter, along with human-readable audit metadata for ContextRecipe.
type RouteDecision struct {
	Intention        string
	Role             string // Optional entry role ("chat" or "manager"); "" keeps ThinkState default entry
	RouterMode       string
	Reason           string
	CacheAffinityHit bool
}

// TurnRouter classifies an Auto conversational entry turn into a semantic intention.
type TurnRouter interface {
	Mode() string
	Route(ctx context.Context, req RouteRequest) RouteDecision
}

// NoopRouter leaves standard ThinkState role/intention defaults untouched (`default_router: "off"`).
type NoopRouter struct{}

func NewNoopRouter() NoopRouter {
	return NoopRouter{}
}

func (NoopRouter) Mode() string {
	return ModeOff
}

func (NoopRouter) Route(_ context.Context, _ RouteRequest) RouteDecision {
	return RouteDecision{}
}

// DeterministicConfig tunes DeterministicRouter thresholds and experimental capabilities.
type DeterministicConfig struct {
	WarmCacheTTL time.Duration
	// AllowDirectArchitect gates direct heuristic promotion from "chat" straight to "manager" ("architect").
	// Disabled (false) by default because keyword/structural heuristics cannot reliably distinguish
	// architectural questions ("how would we refactor X?") from actual mutation requests.
	AllowDirectArchitect bool
}

// DeterministicRouter is a zero-latency (0ms) experimental intention router combining
// warm-prefix hysteresis with structural prompt signals.
type DeterministicRouter struct {
	cfg DeterministicConfig
}

func NewDeterministicRouter(cfg ...DeterministicConfig) *DeterministicRouter {
	var effective DeterministicConfig
	if len(cfg) > 0 {
		effective = cfg[0]
	}
	if effective.WarmCacheTTL <= 0 {
		effective.WarmCacheTTL = DefaultWarmCacheTTL
	}
	return &DeterministicRouter{cfg: effective}
}

func (r *DeterministicRouter) Mode() string {
	return ModeDeterministic
}

func hasConfiguredIntention(models config.ModelsConfig, intention string) bool {
	if len(models.Intentions) == 0 {
		return true
	}
	_, ok := models.Intentions[intention]
	return ok
}

func (r *DeterministicRouter) Route(_ context.Context, req RouteRequest) RouteDecision {
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	// ThinkStates without a conversational chat split always enter through manager/architect.
	if !req.HasChatRole {
		return RouteDecision{
			Intention:  IntentionArchitect,
			Role:       "manager",
			RouterMode: ModeDeterministic,
			Reason:     "active ThinkState has no chat role; entering directly via architect",
		}
	}

	prompt := strings.TrimSpace(req.Prompt)
	fileSourceCount := countWorkbenchFileSources(req.ContextSources)
	hasPathRef := containsWorkspacePathOrFileRef(prompt)
	hasCodeFence := strings.Contains(prompt, "```")

	// 1. Optional direct-to-architect escalation (OFF by default).
	if r.cfg.AllowDirectArchitect && hasConfiguredIntention(req.Models, IntentionArchitect) {
		if reason, ok := classifyDirectArchitectSignal(prompt, fileSourceCount, hasPathRef); ok {
			return RouteDecision{
				Intention:  IntentionArchitect,
				Role:       "manager",
				RouterMode: ModeDeterministic,
				Reason:     reason,
			}
		}
	}

	// 2. Explicit workspace grounding signals -> simple_chat (medium Mapbook + active digests).
	if fileSourceCount > 0 && hasConfiguredIntention(req.Models, IntentionSimpleChat) {
		return RouteDecision{
			Intention:  IntentionSimpleChat,
			Role:       "chat",
			RouterMode: ModeDeterministic,
			Reason:     "workbench file source (!f) attached; grounding turn with compact Mapbook",
		}
	}
	if hasPathRef && hasConfiguredIntention(req.Models, IntentionSimpleChat) {
		return RouteDecision{
			Intention:  IntentionSimpleChat,
			Role:       "chat",
			RouterMode: ModeDeterministic,
			Reason:     "prompt references workspace file or path; including compact Mapbook",
		}
	}

	// 3. Warm-prefix hysteresis guard: if a medium or long prefix is currently warm on this branch,
	// keep conversational follow-ups on simple_chat rather than dropping down to quick_exchange.
	if req.LastTurn.IsWarm(now, r.cfg.WarmCacheTTL) {
		lastStrat := strings.ToLower(strings.TrimSpace(req.LastTurn.ContextStrategy))
		if (lastStrat == "medium" || lastStrat == "long") && hasConfiguredIntention(req.Models, IntentionSimpleChat) {
			return RouteDecision{
				Intention:        IntentionSimpleChat,
				Role:             "chat",
				RouterMode:       ModeDeterministic,
				Reason:           "warm workspace prefix active; keeping simple_chat to preserve conversational continuity and cache affinity",
				CacheAffinityHit: true,
			}
		}
	}

	// 4. Cold-cache (or already-short) concise, self-contained query -> quick_exchange (short + prefix-safe preamble).
	wordCount := len(strings.Fields(prompt))
	if !hasCodeFence && wordCount > 0 && wordCount <= 36 && !mentionsWorkspaceStructure(prompt) && hasConfiguredIntention(req.Models, IntentionQuickExchange) {
		cacheHit := req.LastTurn.IsWarm(now, r.cfg.WarmCacheTTL) &&
			strings.EqualFold(strings.TrimSpace(req.LastTurn.ContextStrategy), "short")
		return RouteDecision{
			Intention:        IntentionQuickExchange,
			Role:             "chat",
			RouterMode:       ModeDeterministic,
			Reason:           "standalone concise prompt with no workspace file references; using low-context quick_exchange",
			CacheAffinityHit: cacheHit,
		}
	}

	return RouteDecision{
		Intention:  IntentionSimpleChat,
		Role:       "chat",
		RouterMode: ModeDeterministic,
		Reason:     "substantive or workspace-scoped prompt; routing to grounded simple_chat",
	}
}

// Resolve returns the TurnRouter implementation matching mode ("off" or "deterministic").
func Resolve(mode string, cfg ...DeterministicConfig) TurnRouter {
	switch config.NormalizeRouterMode(mode) {
	case ModeDeterministic:
		return NewDeterministicRouter(cfg...)
	default:
		return NewNoopRouter()
	}
}

func countWorkbenchFileSources(sources []cognition.ContextSource) int {
	n := 0
	for _, src := range sources {
		if strings.EqualFold(strings.TrimSpace(src.Kind), "file") || strings.HasPrefix(strings.TrimSpace(src.URL), "fs://") {
			n++
		}
	}
	return n
}

var knownWorkspaceExtensions = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".mjs": true,
	".html": true, ".scss": true, ".css": true, ".json": true,
	".yaml": true, ".yml": true, ".md": true, ".proto": true, ".py": true, ".sql": true,
}

func containsWorkspacePathOrFileRef(prompt string) bool {
	for _, rawTok := range strings.Fields(prompt) {
		tok := strings.Trim(rawTok, "`\"'(),;:!?[]{}<>")
		if tok == "" || strings.Contains(tok, "://") {
			continue
		}
		if strings.Contains(tok, "/") {
			parts := strings.Split(tok, "/")
			if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
				// Ignore common prose slashes like "and/or" or "read/write" unless path-like
				if len(parts) >= 3 || knownWorkspaceExtensions[strings.ToLower(path.Ext(tok))] ||
					parts[0] == "src" || parts[0] == "internal" || parts[0] == "cmd" || parts[0] == "libs" || parts[0] == "apps" || parts[0] == "docs" {
					return true
				}
			}
		}
		if ext := strings.ToLower(path.Ext(tok)); knownWorkspaceExtensions[ext] && len(tok) > len(ext) {
			return true
		}
	}
	return false
}

func mentionsWorkspaceStructure(prompt string) bool {
	lower := strings.ToLower(prompt)
	for _, kw := range []string{
		"codebase", "repository", "repo", "workspace", "workbench",
		"package", "module", "architecture", "our code", "this project",
		"across files", "existing tests", "unit tests",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// classifyDirectArchitectSignal demonstrates the conservative structural gate required before
// promoting directly to "architect" without a conversational triage pass. Kept opt-in via
// DeterministicConfig.AllowDirectArchitect (false by default).
func classifyDirectArchitectSignal(prompt string, fileSourceCount int, hasPathRef bool) (string, bool) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" || strings.HasSuffix(trimmed, "?") {
		return "", false
	}
	lower := strings.ToLower(trimmed)
	for _, questionPrefix := range []string{
		"what ", "why ", "how ", "when ", "where ", "who ", "which ",
		"can you explain", "could you explain", "is there ", "are there ", "does ", "do we ",
	} {
		if strings.HasPrefix(lower, questionPrefix) {
			return "", false
		}
	}

	hasImperativeMutation := false
	for _, verb := range []string{
		"implement ", "refactor ", "rewrite ", "create ", "update ", "modify ",
		"extract ", "migrate ", "draft a phased plan", "create a guided epic", "audit the codebase",
	} {
		if strings.HasPrefix(lower, verb) || strings.Contains(lower, "please "+verb) {
			hasImperativeMutation = true
			break
		}
	}
	if !hasImperativeMutation {
		return "", false
	}

	if fileSourceCount >= 2 {
		return "imperative multi-file request with 2+ attached workbench files; promoting directly to architect", true
	}
	if hasPathRef && (fileSourceCount >= 1 || len(strings.Fields(trimmed)) >= 12) {
		return "imperative mutation request targeting explicit workspace file paths; promoting directly to architect", true
	}
	return "", false
}