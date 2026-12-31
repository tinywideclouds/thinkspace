package steps

import (
	"context"

	"uuid"

	"github.com/tinywideclouds.com/thinkspace/internal/cognition"
	"github.com/tinywideclouds.com/thinkspace/internal/session/candidate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/session/tools"
	"github.com/tinywideclouds.com/thinkspace/internal/session/topology"
	"github.com/tinywideclouds.com/thinkspace/internal/telemetry"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

// DigestCommitter persists a manual context digest produced during a CognitionStep.
type DigestCommitter interface {
	CommitDigest(
		ctx context.Context,
		address *thinkgraph.ChatAddress,
		topicName string,
		tags []string,
		isSticky bool,
		instruction string,
		contextData string,
		thinkBundle *cognition.ThinkBundle,
	) error
}

// DigestionTrigger evaluates working memory growth after a manager turn and schedules background digestion.
type DigestionTrigger interface {
	EvaluateAndTrigger(ctx context.Context, address *thinkgraph.ChatAddress, memoryConfig thinkstate.MemoryConfig)
}

// SessionState exposes minimal read/eviction hooks on an active session without coupling steps to ChatSession.
type SessionState interface {
	ActiveThinkState() string
	ActiveBranch() string
	AllowGuidedEpic() bool
	AllowAgenticEpic() bool
	WrapPolicyGatekeeper(gatekeeper gate.Gatekeeper) gate.Gatekeeper
	EvictSubGraph(branch string)
}

// GraphTagCoordinator is optionally implemented by SessionState (such as ChatSession)
// to record live 3-speed graph tag updates when `update_focus_tags` is invoked.
type GraphTagCoordinator interface {
	ApplyWarmFocusUpdate(ctx context.Context, address *thinkgraph.ChatAddress, update tools.FocusTagsUpdate, sink gate.EventSink) error
}

// ToolchainProvisioner is optionally implemented by SessionState (such as ChatSession)
// to deterministically gate and provision uninitialized toolchain ThinkStates before running workers.
type ToolchainProvisioner interface {
	NeedsToolchainScaffold(address *thinkgraph.ChatAddress, targetThinkState string) bool
	EnsureToolchainProvisioned(
		ctx context.Context,
		address *thinkgraph.ChatAddress,
		turnID uuid.UUID,
		catalystID uuid.UUID,
		targetThinkState string,
		reasoning string,
		sink gate.EventSink,
		gatekeeper gate.Gatekeeper,
		emitter telemetry.Emitter,
	) (approved bool, verifyLevel thinkstate.LocalVerifyLevel, err error)
}

// ChallengeRetentionProvider is optionally implemented by SessionState (such as ChatSession)
// to resolve space-level ChallengeRetention settings without constructing throwaway managers.
type ChallengeRetentionProvider interface {
	ChallengeRetention() thinkstate.ChallengeRetention
}

// SystemAddressProvider is optionally implemented by SessionState (such as ChatSession)
// to supply the session's canonical "system" audit subgraph address.
type SystemAddressProvider interface {
	GetSystemAddress() *thinkgraph.ChatAddress
}

// RunnerFactory constructs a FlowRunner scoped to a child flow subgraph.
type RunnerFactory func(
	parentAddress *thinkgraph.ChatAddress,
	flowAddress *thinkgraph.ChatAddress,
	tracker *candidate.CandidateTracker,
	diamond *topology.DiamondObserver,
) *flows.FlowRunner

// TagWarmCoordinator is optionally implemented by SessionState (such as ChatSession)
// to arm non-yielding in-turn focus-tag evaluation while TagWarmTurns() > 0.
type TagWarmCoordinator interface {
	ActiveUmbrellaTags() []string
	TagWarmTurns() int
	ApplyWarmFocusUpdate(ctx context.Context, address *thinkgraph.ChatAddress, update tools.FocusTagsUpdate, sink gate.EventSink) error
}