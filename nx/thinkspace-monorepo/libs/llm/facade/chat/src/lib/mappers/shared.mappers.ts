import {
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  DigestMeta as ProtoDigestMeta,
  EscalationFlow as ProtoEscalationFlow,
  PhaseGateAction as ProtoPhaseGateAction,
  ProjectionCoordinate as ProtoProjectionCoordinate,
} from '@org/llm-core-protos';
import {
  BranchForkKind,
  BranchJoinMode,
  ContextStage,
  DelegationStrategy,
  DigestMeta,
  EscalationFlow,
  PhaseGateAction,
  ProjectionCoordinate,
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

export function normalizeBranchForkKind(
  raw: string | undefined,
  forkedBranch?: string
): BranchForkKind {
  switch ((raw || '').trim().toLowerCase()) {
    case 'aside':
      return 'aside';
    case 'origin':
      return 'origin';
    case 'main':
      return 'main';
    default:
      return (forkedBranch || '').trim().startsWith('aside-') ? 'aside' : 'main';
  }
}

export function normalizeBranchJoinMode(raw: string | undefined): BranchJoinMode {
  switch ((raw || '').trim().toLowerCase()) {
    case 'aside_digest':
      return 'aside_digest';
    case 'main_digest':
      return 'main_digest';
    default:
      return 'splice';
  }
}

export function mapDigestMetaFromProto(digest: ProtoDigestMeta): DigestMeta {
  const mapped: DigestMeta = {
    id: digest.id || '',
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