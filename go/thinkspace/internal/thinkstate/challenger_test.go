package thinkstate_test

import (
	"context"
	"testing"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
	"github.com/tinywideclouds.com/thinkspace/internal/workbench"
)

type stubPlainThinkState struct {
	cfg thinkstate.Config
}

func (s stubPlainThinkState) Config() thinkstate.Config                               { return s.cfg }
func (s stubPlainThinkState) Verifier() thinkstate.Verifier                           { return nil }
func (s stubPlainThinkState) Mapbook() thinkstate.Mapbook                             { return nil }
func (s stubPlainThinkState) Patcher() workbench.Patcher                              { return nil }
func (s stubPlainThinkState) Initialize(context.Context, workbench.WorkspaceFS) error { return nil }
func (s stubPlainThinkState) EnrichBundle(context.Context, *cognition.ThinkBundle, thinkgraph.AttentionFocus, workbench.WorkspaceFS) error {
	return nil
}

type stubChallengerThinkState struct {
	stubPlainThinkState
}

func (s *stubChallengerThinkState) ExtractPublicSurface(context.Context, workbench.FileReader, []string) (string, error) {
	return "package demo", nil
}
func (s *stubChallengerThinkState) ChallengePatcher(string) workbench.Patcher { return nil }
func (s *stubChallengerThinkState) LockedRepairPatcher(string, []string) workbench.Patcher {
	return nil
}
func (s *stubChallengerThinkState) IsChallengeFile(path string) bool {
	return path == "a_adversarial_test.go"
}
func (s *stubChallengerThinkState) ChallengeVerifier() thinkstate.Verifier { return nil }

func TestChallengeNormalizationDefaultsAndTimeout(t *testing.T) {
	if got := thinkstate.NormalizeChallengeTrigger("  AUTO_BEFORE_REVIEW "); got != thinkstate.ChallengeTriggerAutoBeforeReview {
		t.Errorf("expected ChallengeTriggerAutoBeforeReview, got %q", got)
	}
	if got := thinkstate.NormalizeChallengeTrigger("invalid"); got != "" {
		t.Errorf("expected empty ChallengeTrigger for unknown value, got %q", got)
	}

	if got := thinkstate.NormalizeChallengeRetention(" KEEP_ALWAYS "); got != thinkstate.ChallengeRetentionKeepAlways {
		t.Errorf("expected ChallengeRetentionKeepAlways, got %q", got)
	}
	if got := thinkstate.NormalizeChallengeRetention("bogus"); got != "" {
		t.Errorf("expected empty ChallengeRetention for unknown value, got %q", got)
	}

	// Disabled ChallengeConfig does not populate defaults when ApplyDefaults is called.
	disabled := thinkstate.ChallengeConfig{Enabled: false}
	disabled.ApplyDefaults()
	if disabled.DefaultTrigger != "" || disabled.DefaultRetention != "" || disabled.TimeoutSeconds != 0 {
		t.Errorf("expected disabled ChallengeConfig to stay zeroed, got %+v", disabled)
	}
	if disabled.Timeout() != 20*time.Second {
		t.Errorf("expected fallback Timeout() 20s when TimeoutSeconds <= 0, got %v", disabled.Timeout())
	}

	// Enabled ChallengeConfig populates safe defaults and normalizes explicit values.
	enabled := thinkstate.ChallengeConfig{
		Enabled:          true,
		DefaultTrigger:   "bogus",
		DefaultRetention: " EPHEMERAL ",
	}
	enabled.ApplyDefaults()
	if enabled.DefaultTrigger != thinkstate.ChallengeTriggerOnDemand {
		t.Errorf("expected DefaultTrigger fallback 'on_demand', got %q", enabled.DefaultTrigger)
	}
	if enabled.DefaultRetention != thinkstate.ChallengeRetentionEphemeral {
		t.Errorf("expected normalized DefaultRetention 'ephemeral', got %q", enabled.DefaultRetention)
	}
	if enabled.TimeoutSeconds != 20 || enabled.Timeout() != 20*time.Second {
		t.Errorf("expected 20s timeout default, got seconds=%d duration=%v", enabled.TimeoutSeconds, enabled.Timeout())
	}
}

func TestResolveChallenger_NilDisabledNonChallengerAndEnabled(t *testing.T) {
	if got := thinkstate.ResolveChallenger(nil); got != nil {
		t.Errorf("expected nil Challenger for nil ThinkState")
	}

	plainEnabled := stubPlainThinkState{
		cfg: thinkstate.Config{Challenge: thinkstate.ChallengeConfig{Enabled: true}},
	}
	if got := thinkstate.ResolveChallenger(plainEnabled); got != nil {
		t.Errorf("expected nil Challenger when ThinkState does not implement Challenger")
	}

	chalDisabled := &stubChallengerThinkState{
		stubPlainThinkState: stubPlainThinkState{
			cfg: thinkstate.Config{Challenge: thinkstate.ChallengeConfig{Enabled: false}},
		},
	}
	if got := thinkstate.ResolveChallenger(chalDisabled); got != nil {
		t.Errorf("expected nil Challenger when Challenge.Enabled is false")
	}

	chalEnabled := &stubChallengerThinkState{
		stubPlainThinkState: stubPlainThinkState{
			cfg: thinkstate.Config{Challenge: thinkstate.ChallengeConfig{Enabled: true}},
		},
	}
	if got := thinkstate.ResolveChallenger(chalEnabled); got != chalEnabled {
		t.Errorf("expected ResolveChallenger to return *stubChallengerThinkState, got %v", got)
	}
}
