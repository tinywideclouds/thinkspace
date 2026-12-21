package thinkspace

import "strings"

// ImagePolicy controls how missing Docker images are obtained when a space uses containerized ThinkStates.
// An empty ImagePolicy ("") is omitted from purely local settings.json files and resolves to PullAlways when needed.
type ImagePolicy string

const (
	ImagePolicyUnspecified ImagePolicy = ""
	PullAlways             ImagePolicy = "always"
	PullOnApprove          ImagePolicy = "on_approve"
	PullNever              ImagePolicy = "never"
)

// NormalizeImagePolicy canonicalizes explicit policy values and preserves "" when unset.
func NormalizeImagePolicy(raw ImagePolicy) ImagePolicy {
	switch ImagePolicy(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case PullAlways:
		return PullAlways
	case PullOnApprove:
		return PullOnApprove
	case PullNever:
		return PullNever
	default:
		return ImagePolicyUnspecified
	}
}

// EffectiveImagePolicy returns the configured policy, defaulting to PullAlways when unset.
func (s SpaceSettings) EffectiveImagePolicy() ImagePolicy {
	if norm := NormalizeImagePolicy(s.ImagePolicy); norm != ImagePolicyUnspecified {
		return norm
	}
	return PullAlways
}
