package gate

import (
	"fmt"
	"strings"
	"time"

	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
)

const (
	persistedPolicyAsk      = "ask"
	persistedPolicyAlways   = "always"
	persistedPolicyLease    = "lease"
	persistedPolicyDisabled = "disabled"
)

// EvaluateFallbackSettings inspects LLMFallbackSettings at `now` and returns (decision, true)
// when an active policy or unexpired lease resolves the fallback without prompting the user.
func EvaluateFallbackSettings(cfg thinkspace.LLMFallbackSettings, fallbackModel string, now time.Time) (ModelFallbackDecision, bool) {
	if cfg.Disabled {
		return ModelFallbackDecision{
			Action:       ModelFallbackCancel,
			AutoResolved: true,
		}, true
	}

	policy := strings.ToLower(strings.TrimSpace(cfg.Policy))
	switch policy {
	case persistedPolicyDisabled, "never", "off":
		return ModelFallbackDecision{
			Action:       ModelFallbackCancel,
			AutoResolved: true,
		}, true

	case persistedPolicyAlways, "auto":
		if strings.TrimSpace(fallbackModel) == "" {
			return ModelFallbackDecision{}, false
		}
		return ModelFallbackDecision{
			Action:       ModelFallbackUseFallback,
			AutoResolved: true,
			LeaseSummary: "always",
		}, true

	case persistedPolicyLease:
		if strings.TrimSpace(fallbackModel) == "" {
			return ModelFallbackDecision{}, false
		}
		rawUntil := strings.TrimSpace(cfg.Until)
		if rawUntil != "" {
			if expiry, err := time.Parse(time.RFC3339, rawUntil); err == nil && now.Before(expiry) {
				return ModelFallbackDecision{
					Action:       ModelFallbackUseFallback,
					AutoResolved: true,
					LeaseSummary: fmt.Sprintf("until %s", expiry.Local().Format("15:04")),
				}, true
			}
		}
	}

	return ModelFallbackDecision{}, false
}

// BuildFallbackSettings maps a user's chosen ModelFallbackScope at `now` into an LLMFallbackSettings value.
func BuildFallbackSettings(scope ModelFallbackScope, now time.Time) (thinkspace.LLMFallbackSettings, bool) {
	switch ModelFallbackScope(strings.ToLower(strings.TrimSpace(string(scope)))) {
	case FallbackScopeAlways:
		return thinkspace.LLMFallbackSettings{
			Policy: persistedPolicyAlways,
		}, true

	case FallbackScopeNextHour:
		return thinkspace.LLMFallbackSettings{
			Policy: persistedPolicyLease,
			Until:  now.Add(1 * time.Hour).UTC().Format(time.RFC3339),
		}, true

	case FallbackScopeToday:
		localNow := now.Local()
		endOfDay := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 23, 59, 59, 0, localNow.Location())
		if !endOfDay.After(localNow) {
			endOfDay = localNow.Add(1 * time.Hour)
		}
		return thinkspace.LLMFallbackSettings{
			Policy: persistedPolicyLease,
			Until:  endOfDay.UTC().Format(time.RFC3339),
		}, true

	case FallbackScopeAsk:
		return thinkspace.LLMFallbackSettings{
			Policy: persistedPolicyAsk,
		}, true

	default:
		return thinkspace.LLMFallbackSettings{}, false
	}
}
