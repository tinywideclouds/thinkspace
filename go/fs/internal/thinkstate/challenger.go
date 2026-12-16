package thinkstate

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
	"gopkg.in/yaml.v3"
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
	Enabled           bool               `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	DefaultTrigger    ChallengeTrigger   `yaml:"default_trigger,omitempty" json:"default_trigger,omitempty"`
	DefaultRetention  ChallengeRetention `yaml:"default_retention,omitempty" json:"default_retention,omitempty"`
	Verify            []string           `yaml:"verify,omitempty" json:"verify,omitempty"`
	UnsafeLocalVerify map[string]bool    `yaml:"-" json:"-"`
	TimeoutSeconds    int                `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
}

func (c *ChallengeConfig) UnmarshalYAML(value *yaml.Node) error {
	var raw struct {
		Enabled          bool               `yaml:"enabled"`
		DefaultTrigger   ChallengeTrigger   `yaml:"default_trigger"`
		DefaultRetention ChallengeRetention `yaml:"default_retention"`
		Verify           yaml.Node          `yaml:"verify"`
		TimeoutSeconds   int                `yaml:"timeout_seconds"`
	}
	if err := value.Decode(&raw); err != nil {
		return err
	}
	cmds, unsafeSet, err := decodeVerifyCommandListNode(&raw.Verify)
	if err != nil {
		return err
	}
	c.Enabled = raw.Enabled
	c.DefaultTrigger = raw.DefaultTrigger
	c.DefaultRetention = raw.DefaultRetention
	c.Verify = cmds
	c.UnsafeLocalVerify = unsafeSet
	c.TimeoutSeconds = raw.TimeoutSeconds
	return nil
}

func (c ChallengeConfig) MarshalYAML() (any, error) {
	return struct {
		Enabled          bool               `yaml:"enabled,omitempty"`
		DefaultTrigger   ChallengeTrigger   `yaml:"default_trigger,omitempty"`
		DefaultRetention ChallengeRetention `yaml:"default_retention,omitempty"`
		Verify           []any              `yaml:"verify,omitempty"`
		TimeoutSeconds   int                `yaml:"timeout_seconds,omitempty"`
	}{
		Enabled:          c.Enabled,
		DefaultTrigger:   c.DefaultTrigger,
		DefaultRetention: c.DefaultRetention,
		Verify:           encodeVerifyCommandList(c.Verify, c.UnsafeLocalVerify),
		TimeoutSeconds:   c.TimeoutSeconds,
	}, nil
}

func (c ChallengeConfig) Clone() ChallengeConfig {
	out := c
	if c.Verify != nil {
		out.Verify = append([]string(nil), c.Verify...)
	}
	if c.UnsafeLocalVerify != nil {
		out.UnsafeLocalVerify = maps.Clone(c.UnsafeLocalVerify)
	}
	return out
}

// CanRunInSafeLocal peeks at ChallengeConfig to determine whether the full adversarial
// challenge verification suite is permitted to execute under the current safeLocal posture.
// If any configured challenge.verify command is marked unsafe_local: true while safeLocal is active,
// CanRunInSafeLocal returns false so ThinkSpace disables/skips challenge rather than burning tokens
// or claiming an unexecuted adversarial suite "passed".
func (c ChallengeConfig) CanRunInSafeLocal(safeLocal bool) bool {
	if !c.Enabled {
		return false
	}
	if !safeLocal {
		return true
	}
	if len(c.Verify) == 0 {
		// Built-in Go challenger synthesizes `go test -race` when Verify is omitted, which runs code;
		// only allow when commands are explicitly declared without unsafe_local.
		return len(c.UnsafeLocalVerify) == 0
	}
	for _, cmd := range c.Verify {
		if c.UnsafeLocalVerify[cmd] {
			return false
		}
	}
	return true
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
