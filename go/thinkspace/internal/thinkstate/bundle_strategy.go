package thinkstate

import "strings"

// DefaultShortStrategyPreamble namespaces token 0 of SystemInstruction on "short" turns so
// low-context detours fork onto a clean branch in the provider's prefix-cache tree without
// colliding with warm "medium"/"long" prefixes, while instructing the model not to assume
// unseen workspace files.
const DefaultShortStrategyPreamble = "[FAST LOW-CONTEXT EXCHANGE]: Workspace Mapbook and extended history are intentionally omitted for this turn. Answer concisely from immediate context without guessing unseen file paths or contents."

// AvailableModel describes a concrete model engine declared once under `available_models` in models.yaml
// and exposed to the UI for direct-turn model overrides.
type AvailableModel struct {
	ID          string `yaml:"id,omitempty" json:"id"`
	Family      string `yaml:"family" json:"family"`
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

// BundleStrategy identifies a named context assembly profile ("auto", "short", "medium", or "long").
type BundleStrategy string

const (
	BundleStrategyUnspecified BundleStrategy = ""
	BundleStrategyAuto        BundleStrategy = "auto"
	BundleStrategyShort       BundleStrategy = "short"
	BundleStrategyMedium      BundleStrategy = "medium"
	BundleStrategyLong        BundleStrategy = "long"
)

// NormalizeBundleStrategy canonicalizes raw into a known BundleStrategy, returning
// BundleStrategyUnspecified when unrecognized or empty.
func NormalizeBundleStrategy(raw BundleStrategy) BundleStrategy {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "auto", "default":
		return BundleStrategyAuto
	case "short", "lean", "minimal":
		return BundleStrategyShort
	case "medium", "med", "balanced":
		return BundleStrategyMedium
	case "long", "deep", "full":
		return BundleStrategyLong
	default:
		return BundleStrategyUnspecified
	}
}

// MapbookTier controls how much workspace structural metadata is injected into SystemInstruction.
type MapbookTier string

const (
	MapbookTierUnspecified MapbookTier = ""
	MapbookTierNone        MapbookTier = "none"
	MapbookTierCompact     MapbookTier = "compact"
	MapbookTierFull        MapbookTier = "full"
)

// NormalizeMapbookTier canonicalizes raw into MapbookTierNone, MapbookTierCompact, or MapbookTierFull.
func NormalizeMapbookTier(raw MapbookTier) MapbookTier {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "none", "off", "omit":
		return MapbookTierNone
	case "compact", "tree", "summary":
		return MapbookTierCompact
	case "full", "contracts", "detailed":
		return MapbookTierFull
	default:
		return MapbookTierUnspecified
	}
}

// LensStability controls how non-sticky tag-matched digests are selected and positioned.
type LensStability string

const (
	LensStabilityUnspecified  LensStability = ""
	LensStabilityStrictTurn   LensStability = "strict_turn"
	LensStabilityTailRecalled LensStability = "tail_recalled"
	LensStabilityEpochLatched LensStability = "epoch_latched"
)

// NormalizeLensStability canonicalizes raw into a known LensStability policy.
func NormalizeLensStability(raw LensStability) LensStability {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "strict_turn", "strict":
		return LensStabilityStrictTurn
	case "tail_recalled", "tail":
		return LensStabilityTailRecalled
	case "epoch_latched", "epoch", "latched":
		return LensStabilityEpochLatched
	default:
		return LensStabilityUnspecified
	}
}

// BundleStrategySpec defines the concrete provider-neutral context assembly parameters
// resolved for a named BundleStrategy ("short", "medium", or "long").
type BundleStrategySpec struct {
	Strategy           BundleStrategy `yaml:"strategy,omitempty" json:"strategy,omitempty"`
	Preamble           string         `yaml:"preamble,omitempty" json:"preamble,omitempty"`
	Mapbook            MapbookTier    `yaml:"mapbook,omitempty" json:"mapbook,omitempty"`
	MaxWorkingTurns    int            `yaml:"max_working_turns,omitempty" json:"max_working_turns,omitempty"`
	MaxVolatileEvents  int            `yaml:"max_volatile_events,omitempty" json:"max_volatile_events,omitempty"`
	MaxRecalledDigests int            `yaml:"max_recalled_digests,omitempty" json:"max_recalled_digests,omitempty"`
	LensStability      LensStability  `yaml:"lens_stability,omitempty" json:"lens_stability,omitempty"`
	EnrichWorkbench    bool           `yaml:"enrich_workbench,omitempty" json:"enrich_workbench,omitempty"`
}

// DefaultBundleStrategySpec returns the built-in baseline specification for strategy.
// Unspecified or "auto" inputs resolve to the "long" baseline unless a role default was chosen first.
func DefaultBundleStrategySpec(strategy BundleStrategy) BundleStrategySpec {
	switch NormalizeBundleStrategy(strategy) {
	case BundleStrategyShort:
		return BundleStrategySpec{
			Strategy:           BundleStrategyShort,
			Preamble:           DefaultShortStrategyPreamble,
			Mapbook:            MapbookTierNone,
			MaxWorkingTurns:    2,
			MaxVolatileEvents:  6,
			MaxRecalledDigests: 1,
			LensStability:      LensStabilityStrictTurn,
			EnrichWorkbench:    false,
		}
	case BundleStrategyMedium:
		return BundleStrategySpec{
			Strategy:           BundleStrategyMedium,
			Mapbook:            MapbookTierCompact,
			MaxWorkingTurns:    4,
			MaxVolatileEvents:  10,
			MaxRecalledDigests: 3,
			LensStability:      LensStabilityTailRecalled,
			EnrichWorkbench:    false,
		}
	case BundleStrategyLong:
		fallthrough
	default:
		return BundleStrategySpec{
			Strategy:           BundleStrategyLong,
			Mapbook:            MapbookTierFull,
			MaxWorkingTurns:    0, // Full post-horizon epoch window
			MaxVolatileEvents:  50,
			MaxRecalledDigests: 0, // Unlimited active lens recalls
			LensStability:      LensStabilityEpochLatched,
			EnrichWorkbench:    true,
		}
	}
}

// DefaultRoleBundleStrategy returns the natural default BundleStrategy for a cognitive role
// when neither a turn override nor an explicit YAML `bundle_strategy` was configured.
func DefaultRoleBundleStrategy(role string, isAside bool) BundleStrategy {
	if isAside {
		return BundleStrategyShort
	}
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "aside":
		return BundleStrategyShort
	case "chat", "scout":
		return BundleStrategyMedium
	default:
		return BundleStrategyLong
	}
}

// ResolveEffectiveStrategy chooses the concrete BundleStrategy ("short", "medium", or "long")
// by applying turnOverride first (when non-empty and not "auto"), then roleConfigured, and finally
// DefaultRoleBundleStrategy(role, isAside).
func ResolveEffectiveStrategy(
	role string,
	isAside bool,
	roleConfigured BundleStrategy,
	turnOverride BundleStrategy,
) BundleStrategy {
	if ov := NormalizeBundleStrategy(turnOverride); ov != BundleStrategyUnspecified && ov != BundleStrategyAuto {
		return ov
	}
	if rc := NormalizeBundleStrategy(roleConfigured); rc != BundleStrategyUnspecified && rc != BundleStrategyAuto {
		return rc
	}
	return DefaultRoleBundleStrategy(role, isAside)
}

// WithOverrides merges non-zero fields from custom onto base.
func (base BundleStrategySpec) WithOverrides(
	custom BundleStrategySpec,
	explicitEnrich *bool,
) BundleStrategySpec {
	out := base
	if st := NormalizeBundleStrategy(custom.Strategy); st != BundleStrategyUnspecified && st != BundleStrategyAuto {
		out.Strategy = st
	}
	if pr := strings.TrimSpace(custom.Preamble); pr != "" {
		out.Preamble = pr
	}
	if mb := NormalizeMapbookTier(custom.Mapbook); mb != MapbookTierUnspecified {
		out.Mapbook = mb
	}
	if custom.MaxWorkingTurns > 0 || (custom.Strategy == BundleStrategyLong && custom.MaxWorkingTurns == 0) {
		if custom.MaxWorkingTurns > 0 {
			out.MaxWorkingTurns = custom.MaxWorkingTurns
		}
	}
	if custom.MaxVolatileEvents > 0 {
		out.MaxVolatileEvents = custom.MaxVolatileEvents
	}
	if custom.MaxRecalledDigests > 0 {
		out.MaxRecalledDigests = custom.MaxRecalledDigests
	}
	if ls := NormalizeLensStability(custom.LensStability); ls != LensStabilityUnspecified {
		out.LensStability = ls
	}
	if explicitEnrich != nil {
		out.EnrichWorkbench = *explicitEnrich
	}
	return out
}