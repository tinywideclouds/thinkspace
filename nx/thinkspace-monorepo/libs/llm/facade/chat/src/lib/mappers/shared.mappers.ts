import {
  BranchForkKind as ProtoBranchForkKind,
  BranchJoinMode as ProtoBranchJoinMode,
  CandidateResolutionStatus as ProtoCandidateResolutionStatus,
  CandidateVerificationStatus as ProtoCandidateVerificationStatus,
  ConfigScope as ProtoConfigScope,
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  DigestKind as ProtoDigestKind,
  DigestMeta as ProtoDigestMeta,
  EscalationFlow as ProtoEscalationFlow,
  FanInMode as ProtoFanInMode,
  FileContextDeltaStatus as ProtoFileContextDeltaStatus,
  FileContextLevel as ProtoFileContextLevel,
  ModelFallbackAction as ProtoModelFallbackAction,
  ModelFallbackScope as ProtoModelFallbackScope,
  PhaseGateAction as ProtoPhaseGateAction,
  ProjectionCoordinate as ProtoProjectionCoordinate,
  RecipeInspectionMode as ProtoRecipeInspectionMode,
  RecoveryAction as ProtoRecoveryAction,
  RuntimeKind as ProtoRuntimeKind,
  WorkPackageStatus as ProtoWorkPackageStatus,
} from '@org/llm-core-protos';
import {
  BranchForkKind,
  BranchJoinMode,
  CandidateResolutionStatus,
  CandidateVerificationStatus,
  ConfigScope,
  ContextStage,
  DelegationStrategy,
  DigestKind,
  DigestMeta,
  EscalationFlow,
  FanInMode,
  FileContextDeltaStatus,
  FileContextLevel,
  ModelFallbackAction,
  ModelFallbackScope,
  PhaseGateAction,
  ProjectionCoordinate,
  RecipeInspectionMode,
  RecoveryAction,
  RuntimeKind,
  WorkPackageStatus,
} from '@org/llm-domain-chat';

export function mapProjectionCoordinateFromProto(
  proto: ProtoProjectionCoordinate | undefined
): ProjectionCoordinate | undefined {
  if (!proto) {
    return undefined;
  }
  const spaceId = (proto.spaceId || '').trim();
  const chatId = (proto.chatId || '').trim();
  const projectionId = (proto.projectionId || '').trim();
  if (!spaceId && !chatId && !projectionId) {
    return undefined;
  }
  return {
    spaceId,
    chatId,
    projectionId: projectionId || 'main',
  };
}

export function mapDigestKindFromProto(kind: ProtoDigestKind): DigestKind {
  return kind === ProtoDigestKind.ASIDE ? 'aside' : 'main';
}

export function mapBranchForkKindFromProto(
  kind: ProtoBranchForkKind,
  forkedBranch?: string
): BranchForkKind {
  switch (kind) {
    case ProtoBranchForkKind.ASIDE:
      return 'aside';
    case ProtoBranchForkKind.ORIGIN:
      return 'origin';
    case ProtoBranchForkKind.MAIN:
      return 'main';
    case ProtoBranchForkKind.UNSPECIFIED:
    default:
      return (forkedBranch || '').trim().startsWith('aside-') ? 'aside' : 'main';
  }
}

export function mapBranchJoinModeFromProto(
  mode: ProtoBranchJoinMode
): BranchJoinMode {
  switch (mode) {
    case ProtoBranchJoinMode.ASIDE_DIGEST:
      return 'aside_digest';
    case ProtoBranchJoinMode.MAIN_DIGEST:
      return 'main_digest';
    case ProtoBranchJoinMode.SPLICE:
    case ProtoBranchJoinMode.UNSPECIFIED:
    default:
      return 'splice';
  }
}

export function mapBranchJoinModeToProto(
  mode: BranchJoinMode
): ProtoBranchJoinMode {
  switch (mode) {
    case 'aside_digest':
      return ProtoBranchJoinMode.ASIDE_DIGEST;
    case 'main_digest':
      return ProtoBranchJoinMode.MAIN_DIGEST;
    case 'splice':
    default:
      return ProtoBranchJoinMode.SPLICE;
  }
}

export function mapCandidateVerificationStatusFromProto(
  status: ProtoCandidateVerificationStatus
): CandidateVerificationStatus {
  switch (status) {
    case ProtoCandidateVerificationStatus.VERIFIED:
      return 'verified';
    case ProtoCandidateVerificationStatus.VERIFY_FAILED:
      return 'verify_failed';
    case ProtoCandidateVerificationStatus.NO_CHANGES:
      return 'no_changes';
    case ProtoCandidateVerificationStatus.SKIPPED:
      return 'verify_skipped';
    case ProtoCandidateVerificationStatus.UNSPECIFIED:
    default:
      return '';
  }
}

export function mapCandidateResolutionStatusFromProto(
  status: ProtoCandidateResolutionStatus
): CandidateResolutionStatus {
  switch (status) {
    case ProtoCandidateResolutionStatus.PENDING:
      return 'pending';
    case ProtoCandidateResolutionStatus.ACCEPTED:
      return 'accepted';
    case ProtoCandidateResolutionStatus.REJECTED:
      return 'rejected';
    case ProtoCandidateResolutionStatus.SUPERSEDED:
      return 'superseded';
    case ProtoCandidateResolutionStatus.UNSPECIFIED:
    default:
      return '';
  }
}

export function mapWorkPackageStatusFromProto(
  status: ProtoWorkPackageStatus
): WorkPackageStatus {
  switch (status) {
    case ProtoWorkPackageStatus.RUNNING:
      return 'running';
    case ProtoWorkPackageStatus.COMPLETED:
      return 'completed';
    case ProtoWorkPackageStatus.FAILED:
      return 'failed';
    case ProtoWorkPackageStatus.BLOCKED:
      return 'blocked';
    case ProtoWorkPackageStatus.SKIPPED:
      return 'skipped';
    case ProtoWorkPackageStatus.PENDING:
    case ProtoWorkPackageStatus.UNSPECIFIED:
    default:
      return 'pending';
  }
}

export function mapWorkPackageStatusToProto(
  status: WorkPackageStatus
): ProtoWorkPackageStatus {
  switch (status) {
    case 'running':
      return ProtoWorkPackageStatus.RUNNING;
    case 'completed':
      return ProtoWorkPackageStatus.COMPLETED;
    case 'failed':
      return ProtoWorkPackageStatus.FAILED;
    case 'blocked':
      return ProtoWorkPackageStatus.BLOCKED;
    case 'skipped':
      return ProtoWorkPackageStatus.SKIPPED;
    case 'pending':
    default:
      return ProtoWorkPackageStatus.PENDING;
  }
}

export function mapFanInModeFromProto(
  mode: ProtoFanInMode
): FanInMode | undefined {
  switch (mode) {
    case ProtoFanInMode.TIMELINE_REVIEW:
      return 'timeline_review';
    case ProtoFanInMode.BRIEF_RECEIPT:
      return 'brief_receipt';
    case ProtoFanInMode.GRAPH_ONLY:
      return 'graph_only';
    case ProtoFanInMode.UNSPECIFIED:
    default:
      return undefined;
  }
}

export function mapFanInModeToProto(
  mode: FanInMode | undefined
): ProtoFanInMode {
  switch (mode) {
    case 'timeline_review':
      return ProtoFanInMode.TIMELINE_REVIEW;
    case 'brief_receipt':
      return ProtoFanInMode.BRIEF_RECEIPT;
    case 'graph_only':
      return ProtoFanInMode.GRAPH_ONLY;
    default:
      return ProtoFanInMode.UNSPECIFIED;
  }
}

export function mapFileContextLevelFromProto(
  level: ProtoFileContextLevel
): FileContextLevel {
  switch (level) {
    case ProtoFileContextLevel.STRUCTURAL:
      return 'structural';
    case ProtoFileContextLevel.SUMMARY:
      return 'summary';
    case ProtoFileContextLevel.SKELETON:
      return 'skeleton';
    case ProtoFileContextLevel.INJECTED:
    case ProtoFileContextLevel.UNSPECIFIED:
    default:
      return 'injected';
  }
}

export function mapRuntimeKindFromProto(
  runtime: ProtoRuntimeKind
): RuntimeKind | undefined {
  switch (runtime) {
    case ProtoRuntimeKind.LOCAL:
      return 'local';
    case ProtoRuntimeKind.CONTAINER:
      return 'container';
    case ProtoRuntimeKind.UNSPECIFIED:
    default:
      return undefined;
  }
}

export function mapRuntimeKindToProto(
  runtime: RuntimeKind | undefined
): ProtoRuntimeKind {
  switch (runtime) {
    case 'local':
      return ProtoRuntimeKind.LOCAL;
    case 'container':
      return ProtoRuntimeKind.CONTAINER;
    default:
      return ProtoRuntimeKind.UNSPECIFIED;
  }
}

export function mapConfigScopeFromProto(
  scope: ProtoConfigScope | undefined
): ConfigScope | undefined {
  switch (scope) {
    case ProtoConfigScope.DEFAULT:
      return 'default';
    case ProtoConfigScope.SPACE:
      return 'space';
    case ProtoConfigScope.CHAT:
      return 'chat';
    case ProtoConfigScope.UNSPECIFIED:
    case undefined:
    default:
      return undefined;
  }
}

export function mapFileContextDeltaStatusFromProto(
  status: ProtoFileContextDeltaStatus
): FileContextDeltaStatus {
  switch (status) {
    case ProtoFileContextDeltaStatus.ADDED:
      return 'added';
    case ProtoFileContextDeltaStatus.REMOVED:
      return 'removed';
    case ProtoFileContextDeltaStatus.MODIFIED:
    case ProtoFileContextDeltaStatus.UNSPECIFIED:
    default:
      return 'modified';
  }
}

export function mapRecipeInspectionModeFromProto(
  mode: ProtoRecipeInspectionMode
): RecipeInspectionMode {
  return mode === ProtoRecipeInspectionMode.SENT ? 'sent' : 'compare';
}

export function mapModelFallbackActionToProto(
  action: ModelFallbackAction
): ProtoModelFallbackAction {
  switch (action) {
    case 'retry_primary':
      return ProtoModelFallbackAction.RETRY_PRIMARY;
    case 'use_fallback':
      return ProtoModelFallbackAction.USE_FALLBACK;
    case 'cancel':
    default:
      return ProtoModelFallbackAction.CANCEL;
  }
}

export function mapModelFallbackScopeToProto(
  scope: ModelFallbackScope | ''
): ProtoModelFallbackScope {
  switch (scope) {
    case 'ask':
      return ProtoModelFallbackScope.ASK;
    case 'next_hour':
      return ProtoModelFallbackScope.NEXT_HOUR;
    case 'today':
      return ProtoModelFallbackScope.TODAY;
    case 'always':
      return ProtoModelFallbackScope.ALWAYS;
    default:
      return ProtoModelFallbackScope.UNSPECIFIED;
  }
}

export function mapRecoveryActionToProto(
  action: RecoveryAction
): ProtoRecoveryAction {
  switch (action) {
    case 'retry':
      return ProtoRecoveryAction.RETRY;
    case 'force_accept':
      return ProtoRecoveryAction.FORCE_ACCEPT;
    case 'replan':
      return ProtoRecoveryAction.REPLAN;
    case 'skip':
    default:
      return ProtoRecoveryAction.SKIP;
  }
}

export function mapDigestMetaFromProto(digest: ProtoDigestMeta): DigestMeta {
  const mapped: DigestMeta = {
    id: digest.id || '',
    kind: mapDigestKindFromProto(digest.kind),
    summary: digest.summary || '',
    isSticky: Boolean(digest.isSticky),
    tags: digest.tags ? [...digest.tags] : [],
    summarizedEvents: digest.summarizedEvents ? [...digest.summarizedEvents] : [],
  };
  if (digest.title) {
    mapped.title = digest.title;
  }
  return mapped;
}

export function mapEscalationFlowFromProto(flow: ProtoEscalationFlow): EscalationFlow {
  switch (flow) {
    case ProtoEscalationFlow.AUTO:
      return EscalationFlow.AUTO;
    case ProtoEscalationFlow.FANOUT:
      return EscalationFlow.FANOUT;
    case ProtoEscalationFlow.GUIDED_EPIC:
      return EscalationFlow.GUIDED_EPIC;
    case ProtoEscalationFlow.EPIC:
      return EscalationFlow.EPIC;
    default:
      return EscalationFlow.UNSPECIFIED;
  }
}

export function mapEscalationFlowToProto(flow: EscalationFlow): ProtoEscalationFlow {
  switch (flow) {
    case EscalationFlow.AUTO:
      return ProtoEscalationFlow.AUTO;
    case EscalationFlow.FANOUT:
      return ProtoEscalationFlow.FANOUT;
    case EscalationFlow.GUIDED_EPIC:
      return ProtoEscalationFlow.GUIDED_EPIC;
    case EscalationFlow.EPIC:
      return ProtoEscalationFlow.EPIC;
    case EscalationFlow.UNSPECIFIED:
      return ProtoEscalationFlow.UNSPECIFIED;
  }
}

export function mapContextStageFromProto(stage: ProtoContextStage): ContextStage {
  switch (stage) {
    case ProtoContextStage.MANAGER:
      return ContextStage.MANAGER;
    case ProtoContextStage.WORKER:
      return ContextStage.WORKER;
    default:
      return ContextStage.UNSPECIFIED;
  }
}

export function mapDelegationStrategyToProto(
  strategy: DelegationStrategy
): ProtoDelegationStrategy {
  switch (strategy) {
    case DelegationStrategy.SKIP:
      return ProtoDelegationStrategy.SKIP;
    case DelegationStrategy.MANUAL:
      return ProtoDelegationStrategy.MANUAL;
    case DelegationStrategy.REVIEW:
      return ProtoDelegationStrategy.REVIEW;
    case DelegationStrategy.REFINE:
      return ProtoDelegationStrategy.REFINE;
    case DelegationStrategy.CHALLENGE:
      return ProtoDelegationStrategy.CHALLENGE;
    case DelegationStrategy.MERGE:
      return ProtoDelegationStrategy.MERGE;
    default:
      return ProtoDelegationStrategy.UNSPECIFIED;
  }
}

export function mapPhaseGateActionToProto(action: PhaseGateAction): ProtoPhaseGateAction {
  switch (action) {
    case PhaseGateAction.CONTINUE:
      return ProtoPhaseGateAction.CONTINUE;
    case PhaseGateAction.STEER:
      return ProtoPhaseGateAction.STEER;
    case PhaseGateAction.STOP:
      return ProtoPhaseGateAction.STOP;
    case PhaseGateAction.UNSPECIFIED:
      return ProtoPhaseGateAction.UNSPECIFIED;
  }
}