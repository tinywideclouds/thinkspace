package thinkstate

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

// ChallengeTrigger controls when adversarial black-box testing runs for a ThinkState.
type ChallengeTrigger string

const (
	ChallengeTriggerOff              ChallengeTrigger = "off"
	ChallengeTriggerOnDemand         ChallengeTrigger = "on_demand"
	ChallengeTriggerAutoBeforeReview ChallengeTrigger = "auto_before_review"
)

func NormalizeChallengeTrigger(raw ChallengeTrigger) ChallengeTrigger {
	switch ChallengeTrigger(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case ChallengeTriggerOff:
		return ChallengeTriggerOff
	case ChallengeTriggerOnDemand:
		return ChallengeTriggerOnDemand
	case ChallengeTriggerAutoBeforeReview:
		return ChallengeTriggerAutoBeforeReview
	default:
		return ""
	}
}

// ChallengeRetention controls whether generated adversarial test files are kept on the candidate branch.
type ChallengeRetention string

const (
	ChallengeRetentionEphemeral  ChallengeRetention = "ephemeral"
	ChallengeRetentionKeepOnFix  ChallengeRetention = "keep_on_fix"
	ChallengeRetentionKeepAlways ChallengeRetention = "keep_always"
)

func NormalizeChallengeRetention(raw ChallengeRetention) ChallengeRetention {
	switch ChallengeRetention(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case ChallengeRetentionEphemeral:
		return ChallengeRetentionEphemeral
	case ChallengeRetentionKeepOnFix:
		return ChallengeRetentionKeepOnFix
	case ChallengeRetentionKeepAlways:
		return ChallengeRetentionKeepAlways
	default:
		return ""
	}
}

// ChallengeConfig configures domain-specific adversarial black-box testing in a ThinkState YAML.
type ChallengeConfig struct {
	Enabled          bool               `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	DefaultTrigger   ChallengeTrigger   `yaml:"default_trigger,omitempty" json:"default_trigger,omitempty"`
	DefaultRetention ChallengeRetention `yaml:"default_retention,omitempty" json:"default_retention,omitempty"`
	Verify           []VerifyCommand    `yaml:"verify,omitempty" json:"verify,omitempty"`
	TimeoutSeconds   int                `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
}

func (c ChallengeConfig) Clone() ChallengeConfig {
	out := c
	out.Verify = slices.Clone(c.Verify)
	return out
}

// CanRunAtLevel reports whether the full adversarial challenge verification suite is permitted
// to execute at level. Unspecified level defaults strictly to VerifyLevelSafe.
// In VerifyLevelSafe, every configured challenge.verify command must carry SafeLocal: true;
// if any command is untrusted (or none are configured), CanRunAtLevel returns false.
func (c ChallengeConfig) CanRunAtLevel(level LocalVerifyLevel) bool {
	if !c.Enabled {
		return false
	}
	norm := NormalizeVerifyLevel(level)
	if norm == VerifyLevelUnspecified {
		norm = VerifyLevelSafe
	}
	switch norm {
	case VerifyLevelNone:
		return false
	case VerifyLevelFull:
		return true
	case VerifyLevelSafe:
		if len(c.Verify) == 0 {
			return false
		}
		runnable, skipped := FilterVerifyCommands(c.Verify, VerifyLevelSafe)
		return len(runnable) > 0 && len(skipped) == 0
	default:
		return false
	}
}

func (c *ChallengeConfig) ApplyDefaults() {
	if !c.Enabled {
		return
	}
	if norm := NormalizeChallengeTrigger(c.DefaultTrigger); norm != "" {
		c.DefaultTrigger = norm
	} else {
		c.DefaultTrigger = ChallengeTriggerOnDemand
	}
	if norm := NormalizeChallengeRetention(c.DefaultRetention); norm != "" {
		c.DefaultRetention = norm
	} else {
		c.DefaultRetention = ChallengeRetentionKeepOnFix
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = 20
	}
}

func (c ChallengeConfig) Timeout() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return 20 * time.Second
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// Challenger is optionally implemented by coding ThinkStates (such as golang or plugins) that support
// blindfolded black-box adversarial testing against a staged candidate workspace.
type Challenger interface {
	ExtractPublicSurface(ctx context.Context, reader workbench.FileReader, targetPaths []string) (string, error)
	ChallengePatcher(challengerModel string) workbench.Patcher
	LockedRepairPatcher(workerModel string, lockedChallengePaths []string) workbench.Patcher
	IsChallengeFile(slashPath string) bool
	ChallengeVerifier() Verifier
}

// ResolveChallenger returns the Challenger capability if ts supports adversarial testing and
// has Challenge.Enabled set in its configuration; otherwise returns nil (e.g. in concept or intake).
func ResolveChallenger(ts ThinkState) Challenger {
	if ts == nil || !ts.Config().Challenge.Enabled {
		return nil
	}
	if ch, ok := ts.(Challenger); ok {
		return ch
	}
	return nil
}