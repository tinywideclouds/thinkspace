package facade

import (
	"strings"

	pb "github.com/tinywideclouds.com/thinkspace/api/v1"
	"github.com/tinywideclouds.com/thinkspace/internal/config"
	"github.com/tinywideclouds.com/thinkspace/internal/session"
	"github.com/tinywideclouds.com/thinkspace/internal/session/flows"
	"github.com/tinywideclouds.com/thinkspace/internal/session/gate"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkgraph"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkspace"
	"github.com/tinywideclouds.com/thinkspace/internal/thinkstate"
)

func mapDigestKindToProto(kind thinkgraph.DigestKind) pb.DigestKind {
	if kind == thinkgraph.DigestKindAside {
		return pb.DigestKind_DIGEST_KIND_ASIDE
	}
	return pb.DigestKind_DIGEST_KIND_MAIN
}

func mapBranchForkKindToProto(kind thinkgraph.BranchForkKind, forkedBranch string) pb.BranchForkKind {
	switch kind {
	case thinkgraph.BranchForkAside:
		return pb.BranchForkKind_BRANCH_FORK_KIND_ASIDE
	case thinkgraph.BranchForkOrigin:
		return pb.BranchForkKind_BRANCH_FORK_KIND_ORIGIN
	case thinkgraph.BranchForkMain:
		return pb.BranchForkKind_BRANCH_FORK_KIND_MAIN
	default:
		if thinkgraph.IsAsideSubGraph(forkedBranch) {
			return pb.BranchForkKind_BRANCH_FORK_KIND_ASIDE
		}
		return pb.BranchForkKind_BRANCH_FORK_KIND_MAIN
	}
}

func mapBranchJoinModeToProto(mode thinkgraph.BranchJoinMode) pb.BranchJoinMode {
	switch mode {
	case thinkgraph.BranchJoinAsideDigest:
		return pb.BranchJoinMode_BRANCH_JOIN_MODE_ASIDE_DIGEST
	case thinkgraph.BranchJoinMainDigest:
		return pb.BranchJoinMode_BRANCH_JOIN_MODE_MAIN_DIGEST
	case thinkgraph.BranchJoinSplice:
		return pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE
	default:
		return pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE
	}
}

func mapBranchJoinModeFromProto(mode pb.BranchJoinMode) thinkgraph.BranchJoinMode {
	switch mode {
	case pb.BranchJoinMode_BRANCH_JOIN_MODE_ASIDE_DIGEST:
		return thinkgraph.BranchJoinAsideDigest
	case pb.BranchJoinMode_BRANCH_JOIN_MODE_MAIN_DIGEST:
		return thinkgraph.BranchJoinMainDigest
	case pb.BranchJoinMode_BRANCH_JOIN_MODE_SPLICE:
		return thinkgraph.BranchJoinSplice
	default:
		return thinkgraph.BranchJoinSplice
	}
}

func mapFileChangeStatusToProto(raw string) pb.FileChangeStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "added":
		return pb.FileChangeStatus_FILE_CHANGE_STATUS_ADDED
	case "deleted":
		return pb.FileChangeStatus_FILE_CHANGE_STATUS_DELETED
	case "renamed":
		return pb.FileChangeStatus_FILE_CHANGE_STATUS_RENAMED
	case "modified":
		return pb.FileChangeStatus_FILE_CHANGE_STATUS_MODIFIED
	default:
		return pb.FileChangeStatus_FILE_CHANGE_STATUS_MODIFIED
	}
}

func mapFileContextDeltaStatusToProto(raw string) pb.FileContextDeltaStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "added":
		return pb.FileContextDeltaStatus_FILE_CONTEXT_DELTA_STATUS_ADDED
	case "removed":
		return pb.FileContextDeltaStatus_FILE_CONTEXT_DELTA_STATUS_REMOVED
	case "modified":
		return pb.FileContextDeltaStatus_FILE_CONTEXT_DELTA_STATUS_MODIFIED
	default:
		return pb.FileContextDeltaStatus_FILE_CONTEXT_DELTA_STATUS_MODIFIED
	}
}

func mapFileContextLevelToProto(raw string) pb.FileContextLevel {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "structural":
		return pb.FileContextLevel_FILE_CONTEXT_LEVEL_STRUCTURAL
	case "summary":
		return pb.FileContextLevel_FILE_CONTEXT_LEVEL_SUMMARY
	case "skeleton":
		return pb.FileContextLevel_FILE_CONTEXT_LEVEL_SKELETON
	case "injected":
		return pb.FileContextLevel_FILE_CONTEXT_LEVEL_INJECTED
	default:
		return pb.FileContextLevel_FILE_CONTEXT_LEVEL_INJECTED
	}
}

func mapCandidateVerificationStatusToProto(raw string) pb.CandidateVerificationStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "verified":
		return pb.CandidateVerificationStatus_CANDIDATE_VERIFICATION_STATUS_VERIFIED
	case "verify_failed":
		return pb.CandidateVerificationStatus_CANDIDATE_VERIFICATION_STATUS_VERIFY_FAILED
	case "no_changes":
		return pb.CandidateVerificationStatus_CANDIDATE_VERIFICATION_STATUS_NO_CHANGES
	case "verify_skipped", "skipped":
		return pb.CandidateVerificationStatus_CANDIDATE_VERIFICATION_STATUS_SKIPPED
	default:
		return pb.CandidateVerificationStatus_CANDIDATE_VERIFICATION_STATUS_UNSPECIFIED
	}
}

func mapCandidateResolutionStatusToProto(raw string) pb.CandidateResolutionStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pending":
		return pb.CandidateResolutionStatus_CANDIDATE_RESOLUTION_STATUS_PENDING
	case "accepted":
		return pb.CandidateResolutionStatus_CANDIDATE_RESOLUTION_STATUS_ACCEPTED
	case "rejected":
		return pb.CandidateResolutionStatus_CANDIDATE_RESOLUTION_STATUS_REJECTED
	case "superseded":
		return pb.CandidateResolutionStatus_CANDIDATE_RESOLUTION_STATUS_SUPERSEDED
	default:
		return pb.CandidateResolutionStatus_CANDIDATE_RESOLUTION_STATUS_UNSPECIFIED
	}
}

func mapProposalStatusToProto(raw string) pb.ProposalStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "accepted":
		return pb.ProposalStatus_PROPOSAL_STATUS_ACCEPTED
	case "rejected":
		return pb.ProposalStatus_PROPOSAL_STATUS_REJECTED
	case "in_flight":
		return pb.ProposalStatus_PROPOSAL_STATUS_IN_FLIGHT
	case "archived":
		return pb.ProposalStatus_PROPOSAL_STATUS_ARCHIVED
	default:
		return pb.ProposalStatus_PROPOSAL_STATUS_UNSPECIFIED
	}
}

func mapWorkPackageStatusToProto(status flows.WorkPackageStatus) pb.WorkPackageStatus {
	switch status {
	case flows.WorkPackageRunning:
		return pb.WorkPackageStatus_WORK_PACKAGE_STATUS_RUNNING
	case flows.WorkPackageCompleted:
		return pb.WorkPackageStatus_WORK_PACKAGE_STATUS_COMPLETED
	case flows.WorkPackageFailed:
		return pb.WorkPackageStatus_WORK_PACKAGE_STATUS_FAILED
	case flows.WorkPackageBlocked:
		return pb.WorkPackageStatus_WORK_PACKAGE_STATUS_BLOCKED
	case flows.WorkPackageSkipped:
		return pb.WorkPackageStatus_WORK_PACKAGE_STATUS_SKIPPED
	case flows.WorkPackagePending, "":
		return pb.WorkPackageStatus_WORK_PACKAGE_STATUS_PENDING
	default:
		return pb.WorkPackageStatus_WORK_PACKAGE_STATUS_PENDING
	}
}

func mapWorkPackageStatusFromProto(status pb.WorkPackageStatus) flows.WorkPackageStatus {
	switch status {
	case pb.WorkPackageStatus_WORK_PACKAGE_STATUS_RUNNING:
		return flows.WorkPackageRunning
	case pb.WorkPackageStatus_WORK_PACKAGE_STATUS_COMPLETED:
		return flows.WorkPackageCompleted
	case pb.WorkPackageStatus_WORK_PACKAGE_STATUS_FAILED:
		return flows.WorkPackageFailed
	case pb.WorkPackageStatus_WORK_PACKAGE_STATUS_BLOCKED:
		return flows.WorkPackageBlocked
	case pb.WorkPackageStatus_WORK_PACKAGE_STATUS_SKIPPED:
		return flows.WorkPackageSkipped
	default:
		return flows.WorkPackagePending
	}
}

func mapFanInModeToProto(mode flows.FanInMode) pb.FanInMode {
	switch flows.NormalizeFanInMode(mode) {
	case flows.FanInTimelineReview:
		return pb.FanInMode_FAN_IN_MODE_TIMELINE_REVIEW
	case flows.FanInBriefReceipt:
		return pb.FanInMode_FAN_IN_MODE_BRIEF_RECEIPT
	case flows.FanInGraphOnly:
		return pb.FanInMode_FAN_IN_MODE_GRAPH_ONLY
	default:
		return pb.FanInMode_FAN_IN_MODE_UNSPECIFIED
	}
}

func mapFanInModeFromProto(mode pb.FanInMode) flows.FanInMode {
	switch mode {
	case pb.FanInMode_FAN_IN_MODE_TIMELINE_REVIEW:
		return flows.FanInTimelineReview
	case pb.FanInMode_FAN_IN_MODE_BRIEF_RECEIPT:
		return flows.FanInBriefReceipt
	case pb.FanInMode_FAN_IN_MODE_GRAPH_ONLY:
		return flows.FanInGraphOnly
	default:
		return flows.FanInUnspecified
	}
}

func mapChallengeTriggerToProto(raw string) pb.ChallengeTrigger {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "off":
		return pb.ChallengeTrigger_CHALLENGE_TRIGGER_OFF
	case "on_demand":
		return pb.ChallengeTrigger_CHALLENGE_TRIGGER_ON_DEMAND
	case "auto_before_review":
		return pb.ChallengeTrigger_CHALLENGE_TRIGGER_AUTO_BEFORE_REVIEW
	default:
		return pb.ChallengeTrigger_CHALLENGE_TRIGGER_UNSPECIFIED
	}
}

func mapChallengeTriggerFromProto(trigger pb.ChallengeTrigger) string {
	switch trigger {
	case pb.ChallengeTrigger_CHALLENGE_TRIGGER_OFF:
		return "off"
	case pb.ChallengeTrigger_CHALLENGE_TRIGGER_ON_DEMAND:
		return "on_demand"
	case pb.ChallengeTrigger_CHALLENGE_TRIGGER_AUTO_BEFORE_REVIEW:
		return "auto_before_review"
	default:
		return ""
	}
}

func mapChallengeRetentionToProto(raw string) pb.ChallengeRetention {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ephemeral":
		return pb.ChallengeRetention_CHALLENGE_RETENTION_EPHEMERAL
	case "keep_on_fix":
		return pb.ChallengeRetention_CHALLENGE_RETENTION_KEEP_ON_FIX
	case "keep_always":
		return pb.ChallengeRetention_CHALLENGE_RETENTION_KEEP_ALWAYS
	default:
		return pb.ChallengeRetention_CHALLENGE_RETENTION_UNSPECIFIED
	}
}

func mapChallengeRetentionFromProto(retention pb.ChallengeRetention) string {
	switch retention {
	case pb.ChallengeRetention_CHALLENGE_RETENTION_EPHEMERAL:
		return "ephemeral"
	case pb.ChallengeRetention_CHALLENGE_RETENTION_KEEP_ON_FIX:
		return "keep_on_fix"
	case pb.ChallengeRetention_CHALLENGE_RETENTION_KEEP_ALWAYS:
		return "keep_always"
	default:
		return ""
	}
}

func mapImagePolicyToProto(policy thinkspace.ImagePolicy) pb.ImagePolicy {
	switch strings.ToLower(strings.TrimSpace(string(policy))) {
	case "always":
		return pb.ImagePolicy_IMAGE_POLICY_ALWAYS
	case "on_approve":
		return pb.ImagePolicy_IMAGE_POLICY_ON_APPROVE
	case "never":
		return pb.ImagePolicy_IMAGE_POLICY_NEVER
	default:
		return pb.ImagePolicy_IMAGE_POLICY_UNSPECIFIED
	}
}

func mapImagePolicyFromProto(policy pb.ImagePolicy) thinkspace.ImagePolicy {
	switch policy {
	case pb.ImagePolicy_IMAGE_POLICY_ALWAYS:
		return thinkspace.ImagePolicy("always")
	case pb.ImagePolicy_IMAGE_POLICY_ON_APPROVE:
		return thinkspace.PullOnApprove
	case pb.ImagePolicy_IMAGE_POLICY_NEVER:
		return thinkspace.ImagePolicy("never")
	default:
		return ""
	}
}

func mapLlmFallbackPolicyToProto(raw string) pb.LlmFallbackPolicy {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ask":
		return pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_ASK
	case "always", "auto":
		return pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_ALWAYS
	case "lease":
		return pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_LEASE
	case "disabled", "off", "never":
		return pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_DISABLED
	default:
		return pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_UNSPECIFIED
	}
}

func mapLlmFallbackPolicyFromProto(policy pb.LlmFallbackPolicy) string {
	switch policy {
	case pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_ASK:
		return "ask"
	case pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_ALWAYS:
		return "always"
	case pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_LEASE:
		return "lease"
	case pb.LlmFallbackPolicy_LLM_FALLBACK_POLICY_DISABLED:
		return "disabled"
	default:
		return ""
	}
}

func mapModelFallbackActionFromProto(action pb.ModelFallbackAction) gate.ModelFallbackAction {
	switch action {
	case pb.ModelFallbackAction_MODEL_FALLBACK_ACTION_RETRY_PRIMARY:
		return gate.ModelFallbackRetryPrimary
	case pb.ModelFallbackAction_MODEL_FALLBACK_ACTION_USE_FALLBACK:
		return gate.ModelFallbackUseFallback
	default:
		return gate.ModelFallbackCancel
	}
}

func mapModelFallbackScopeFromProto(scope pb.ModelFallbackScope) gate.ModelFallbackScope {
	switch scope {
	case pb.ModelFallbackScope_MODEL_FALLBACK_SCOPE_ASK:
		return gate.FallbackScopeAsk
	case pb.ModelFallbackScope_MODEL_FALLBACK_SCOPE_NEXT_HOUR:
		return gate.FallbackScopeNextHour
	case pb.ModelFallbackScope_MODEL_FALLBACK_SCOPE_TODAY:
		return gate.FallbackScopeToday
	case pb.ModelFallbackScope_MODEL_FALLBACK_SCOPE_ALWAYS:
		return gate.FallbackScopeAlways
	default:
		return gate.FallbackScopeUnspecified
	}
}

func mapComposerCommandKindToProto(kind flows.SlashCommandKind) pb.ComposerCommandKind {
	if kind == flows.SlashKindTemplate {
		return pb.ComposerCommandKind_COMPOSER_COMMAND_KIND_TEMPLATE
	}
	return pb.ComposerCommandKind_COMPOSER_COMMAND_KIND_MODE
}

func mapComposerCommandKindFromProto(kind pb.ComposerCommandKind) flows.SlashCommandKind {
	if kind == pb.ComposerCommandKind_COMPOSER_COMMAND_KIND_TEMPLATE {
		return flows.SlashKindTemplate
	}
	return flows.SlashKindMode
}

func mapRuntimeKindToProto(raw string) pb.RuntimeKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "local":
		return pb.RuntimeKind_RUNTIME_KIND_LOCAL
	case "container":
		return pb.RuntimeKind_RUNTIME_KIND_CONTAINER
	default:
		return pb.RuntimeKind_RUNTIME_KIND_UNSPECIFIED
	}
}

func mapRuntimeKindFromProto(rt pb.RuntimeKind) thinkstate.Runtime {
	switch rt {
	case pb.RuntimeKind_RUNTIME_KIND_LOCAL:
		return thinkstate.RuntimeLocal
	case pb.RuntimeKind_RUNTIME_KIND_CONTAINER:
		return thinkstate.RuntimeContainer
	default:
		return thinkstate.RuntimeUnspecified
	}
}

func mapLocalVerifyLevelToProto(level thinkstate.LocalVerifyLevel) pb.LocalVerifyLevel {
	switch thinkstate.NormalizeVerifyLevel(level) {
	case thinkstate.VerifyLevelNone:
		return pb.LocalVerifyLevel_LOCAL_VERIFY_LEVEL_NONE
	case thinkstate.VerifyLevelSafe:
		return pb.LocalVerifyLevel_LOCAL_VERIFY_LEVEL_SAFE
	case thinkstate.VerifyLevelFull:
		return pb.LocalVerifyLevel_LOCAL_VERIFY_LEVEL_FULL
	default:
		return pb.LocalVerifyLevel_LOCAL_VERIFY_LEVEL_UNSPECIFIED
	}
}

func mapLocalVerifyLevelFromProto(level pb.LocalVerifyLevel) thinkstate.LocalVerifyLevel {
	switch level {
	case pb.LocalVerifyLevel_LOCAL_VERIFY_LEVEL_NONE:
		return thinkstate.VerifyLevelNone
	case pb.LocalVerifyLevel_LOCAL_VERIFY_LEVEL_SAFE:
		return thinkstate.VerifyLevelSafe
	case pb.LocalVerifyLevel_LOCAL_VERIFY_LEVEL_FULL:
		return thinkstate.VerifyLevelFull
	default:
		return thinkstate.VerifyLevelUnspecified
	}
}

func mapContainerProfileStateToProto(st thinkspace.ContainerProfileState) pb.ContainerProfileState {
	switch st {
	case thinkspace.ContainerStateUnsupported:
		return pb.ContainerProfileState_CONTAINER_PROFILE_STATE_UNSUPPORTED
	case thinkspace.ContainerStateUnavailable:
		return pb.ContainerProfileState_CONTAINER_PROFILE_STATE_UNAVAILABLE
	case thinkspace.ContainerStateNeedsProvision:
		return pb.ContainerProfileState_CONTAINER_PROFILE_STATE_NEEDS_PROVISION
	case thinkspace.ContainerStateReady:
		return pb.ContainerProfileState_CONTAINER_PROFILE_STATE_READY
	case thinkspace.ContainerStateMisaligned:
		return pb.ContainerProfileState_CONTAINER_PROFILE_STATE_MISALIGNED
	default:
		return pb.ContainerProfileState_CONTAINER_PROFILE_STATE_UNSPECIFIED
	}
}

func mapContainerProfileStateFromProto(st pb.ContainerProfileState) thinkspace.ContainerProfileState {
	switch st {
	case pb.ContainerProfileState_CONTAINER_PROFILE_STATE_UNSUPPORTED:
		return thinkspace.ContainerStateUnsupported
	case pb.ContainerProfileState_CONTAINER_PROFILE_STATE_UNAVAILABLE:
		return thinkspace.ContainerStateUnavailable
	case pb.ContainerProfileState_CONTAINER_PROFILE_STATE_NEEDS_PROVISION:
		return thinkspace.ContainerStateNeedsProvision
	case pb.ContainerProfileState_CONTAINER_PROFILE_STATE_READY:
		return thinkspace.ContainerStateReady
	case pb.ContainerProfileState_CONTAINER_PROFILE_STATE_MISALIGNED:
		return thinkspace.ContainerStateMisaligned
	default:
		return thinkspace.ContainerStateUnspecified
	}
}

func mapConfigScopeToProto(raw string) pb.ConfigScope {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "default":
		return pb.ConfigScope_CONFIG_SCOPE_DEFAULT
	case "space":
		return pb.ConfigScope_CONFIG_SCOPE_SPACE
	case "chat":
		return pb.ConfigScope_CONFIG_SCOPE_CHAT
	default:
		return pb.ConfigScope_CONFIG_SCOPE_UNSPECIFIED
	}
}

func mapRecoveryActionFromProto(action pb.RecoveryAction) flows.RecoveryAction {
	switch action {
	case pb.RecoveryAction_RECOVERY_ACTION_RETRY:
		return flows.RecoveryRetry
	case pb.RecoveryAction_RECOVERY_ACTION_FORCE_ACCEPT:
		return flows.RecoveryForceAccept
	case pb.RecoveryAction_RECOVERY_ACTION_REPLAN:
		return flows.RecoveryReplan
	case pb.RecoveryAction_RECOVERY_ACTION_SKIP:
		return flows.RecoverySkip
	default:
		return flows.RecoverySkip
	}
}

func mapContextStrategyToProto(raw string) pb.ContextStrategy {
	switch thinkstate.NormalizeBundleStrategy(thinkstate.BundleStrategy(raw)) {
	case thinkstate.BundleStrategyAuto:
		return pb.ContextStrategy_CONTEXT_STRATEGY_AUTO
	case thinkstate.BundleStrategyShort:
		return pb.ContextStrategy_CONTEXT_STRATEGY_SHORT
	case thinkstate.BundleStrategyMedium:
		return pb.ContextStrategy_CONTEXT_STRATEGY_MEDIUM
	case thinkstate.BundleStrategyLong:
		return pb.ContextStrategy_CONTEXT_STRATEGY_LONG
	default:
		return pb.ContextStrategy_CONTEXT_STRATEGY_UNSPECIFIED
	}
}

func mapContextStrategyFromProto(strategy pb.ContextStrategy) string {
	switch strategy {
	case pb.ContextStrategy_CONTEXT_STRATEGY_AUTO:
		return string(thinkstate.BundleStrategyAuto)
	case pb.ContextStrategy_CONTEXT_STRATEGY_SHORT:
		return string(thinkstate.BundleStrategyShort)
	case pb.ContextStrategy_CONTEXT_STRATEGY_MEDIUM:
		return string(thinkstate.BundleStrategyMedium)
	case pb.ContextStrategy_CONTEXT_STRATEGY_LONG:
		return string(thinkstate.BundleStrategyLong)
	default:
		return ""
	}
}

func mapStrategyScopeToProto(scope session.StrategyScope) pb.StrategyScope {
	switch scope {
	case session.StrategyScopeSpace:
		return pb.StrategyScope_STRATEGY_SCOPE_SPACE
	case session.StrategyScopeChat:
		return pb.StrategyScope_STRATEGY_SCOPE_CHAT
	default:
		return pb.StrategyScope_STRATEGY_SCOPE_UNSPECIFIED
	}
}

func mapStrategyScopeFromProto(scope pb.StrategyScope) session.StrategyScope {
	switch scope {
	case pb.StrategyScope_STRATEGY_SCOPE_SPACE:
		return session.StrategyScopeSpace
	case pb.StrategyScope_STRATEGY_SCOPE_CHAT:
		return session.StrategyScopeChat
	default:
		return ""
	}
}

func mapTagCadenceToProto(cadence config.TagCadence) pb.TagCadence {
	switch config.NormalizeTagCadence(cadence) {
	case config.TagCadenceOnTurn:
		return pb.TagCadence_TAG_CADENCE_ON_TURN
	case config.TagCadenceOnAction:
		return pb.TagCadence_TAG_CADENCE_ON_ACTION
	case config.TagCadenceManual:
		return pb.TagCadence_TAG_CADENCE_MANUAL
	default:
		return pb.TagCadence_TAG_CADENCE_UNSPECIFIED
	}
}

func mapTagCadenceFromProto(cadence pb.TagCadence) config.TagCadence {
	switch cadence {
	case pb.TagCadence_TAG_CADENCE_ON_TURN:
		return config.TagCadenceOnTurn
	case pb.TagCadence_TAG_CADENCE_ON_ACTION:
		return config.TagCadenceOnAction
	case pb.TagCadence_TAG_CADENCE_MANUAL:
		return config.TagCadenceManual
	default:
		return config.TagCadenceUnspecified
	}
}