import { create } from '@bufbuild/protobuf';
import {
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  PhaseGateAction as ProtoPhaseGateAction,
  PreviewContext as ProtoPreviewContext,
  RequestModelFallback,
  RequestPhaseGate,
  RequestPlanReview,
  RequestReview,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { EpicGraphPlan } from '../graph/graph.models';
import {
  mapEpicPlanFromProto,
  mapEpicPlanToProto,
  mapFileChangeSummaries,
} from '../graph/graph.mapper';
import { safeParseOptionalInstant } from '../time';
import {
  CandidateReviewOption,
  CandidateReviewRequest,
  ContextStage,
  DelegationStrategy,
  ModelFallbackAction,
  ModelFallbackRequest,
  ModelFallbackScope,
  PhaseGateAction,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
} from './gates.models';

function mapContextStage(stage: ProtoContextStage): ContextStage {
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

export function mapPreviewContext(val: ProtoPreviewContext): PreviewContext {
  return {
    spaceId: val.spaceId || '',
    chatId: val.chatId || '',
    previewId: val.previewId || '',
    stage: mapContextStage(val.stage),
    managerSystemPrompt: val.managerSystemPrompt || '',
    longTermMemory: val.longTermMemory || [],
    recentHistory: val.recentHistory || [],
    fileContexts: (val.fileContexts || []).map((context) => ({
      path: context.path,
      level: context.level,
      tokenCount: context.tokenCount,
    })),
    focus: {
      primaryFocus: val.focus?.primaryFocus || [],
      relatedContext: val.focus?.relatedContext || [],
      dormantLenses: val.focus?.dormantLenses || [],
    },
  };
}

export function mapRequestReview(val: RequestReview): CandidateReviewRequest {
  const mappedCandidates: CandidateReviewOption[] = (val.candidates || []).map((c) => ({
    candidateId: c.candidateId,
    branchRef: c.branchRef || (c.candidateId ? `candidate/${c.candidateId}` : ''),
    agentId: c.agentId || '',
    passed: Boolean(c.passed),
    isSynthesis: Boolean(c.isSynthesis),
    verificationTrace: c.verificationTrace || '',
    files: mapFileChangeSummaries(c.files),
  }));

  const primaryBranch =
    val.branch || (mappedCandidates.length > 0 ? mappedCandidates[0].branchRef : '');

  const fallbackCandidates: CandidateReviewOption[] =
    mappedCandidates.length > 0
      ? mappedCandidates
      : primaryBranch
        ? [
            {
              candidateId: primaryBranch.replace(/^candidate\//, ''),
              branchRef: primaryBranch,
              agentId: primaryBranch.includes('synthesis') ? 'synthesis' : 'candidate',
              passed: true,
              isSynthesis: primaryBranch.includes('synthesis'),
              verificationTrace: '',
              files: [],
            },
          ]
        : [];

  return {
    branch: primaryBranch,
    prompt: val.prompt || 'Select a candidate branch to merge into the timeline, or reject all.',
    candidates: fallbackCandidates,
  };
}

export function mapRequestPhaseGate(val: RequestPhaseGate): PhaseGateState {
  return {
    phaseIndex: val.phaseIndex ?? 0,
    totalPackages: val.totalPackages ?? 0,
    completedPackages: val.completedPackages ?? 0,
    completedPackageIds: val.completedPackageIds ? [...val.completedPackageIds] : [],
    nextPackageIds: val.nextPackageIds ? [...val.nextPackageIds] : [],
    prompt: val.prompt || '',
    summaryNodeId: val.summaryNodeId || undefined,
    autoContinueAt: safeParseOptionalInstant(val.autoContinueAt),
    remainingSeconds: val.remainingSeconds ?? 0,
    paused: Boolean(val.paused),
  };
}

export function mapRequestPlanReview(val: RequestPlanReview): PlanReviewRequest {
  return {
    plan: mapEpicPlanFromProto(val.plan) ?? { goal: '', invariants: '', packages: [] },
    prompt: val.prompt || '',
  };
}

export function mapRequestModelFallback(val: RequestModelFallback): ModelFallbackRequest {
  return {
    spaceId: val.spaceId || '',
    chatId: val.chatId || '',
    role: val.role || '',
    primaryModel: val.primaryModel || '',
    fallbackModel: val.fallbackModel || '',
    reason: val.reason || '',
  };
}

export function buildApproveContextEvent(
  approved: boolean,
  retainedFilePaths: string[] = [],
  retainedHistoryIndices: number[] = [],
  branchInstructions: Record<string, string> = {}
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'approveContext',
      value: {
        approved,
        retainedFilePaths,
        retainedHistoryIndices,
        branchInstructions,
      },
    },
  });
}

export function buildSelectStrategyEvent(
  strategy: DelegationStrategy,
  autoAccept = false,
  challengeRetention = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'selectStrategy',
      value: {
        strategyId: mapDelegationStrategyToProto(strategy),
        autoAccept,
        challengeRetention,
      },
    },
  });
}

export function buildReviewDecisionEvent(
  branch: string,
  accepted: boolean,
  reason = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'reviewDecision',
      value: { branch, accepted, reason },
    },
  });
}

export function buildScaffoldDecisionEvent(approved: boolean): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'scaffoldDecision', value: { approved } },
  });
}

export function buildPhaseGateDecisionEvent(
  action: PhaseGateAction,
  guidance = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'phaseGateDecision',
      value: {
        action: mapPhaseGateActionToProto(action),
        guidance,
      },
    },
  });
}

export function buildPausePhaseGateEvent(paused: boolean): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'pausePhaseGate',
      value: { paused },
    },
  });
}

export function buildPlanReviewDecisionEvent(
  approved: boolean,
  tunedPlan?: EpicGraphPlan,
  reason = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'planReviewDecision',
      value: {
        approved,
        tunedPlan: mapEpicPlanToProto(tunedPlan),
        reason,
      },
    },
  });
}

export function buildModelFallbackDecisionEvent(
  action: ModelFallbackAction,
  scope: ModelFallbackScope | '' = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'modelFallbackDecision',
      value: {
        action,
        scope,
      },
    },
  });
}