import { create } from '@bufbuild/protobuf';
import {
  AsideRejoined as ProtoAsideRejoined,
  AsideStarted as ProtoAsideStarted,
  ChatRuntimeState as ProtoChatRuntimeState,
  DigestsUpserted as ProtoDigestsUpserted,
  EpicGraphPlanSchema,
  PreviewContext as ProtoPreviewContext,
  RequestFlowRecovery,
  RequestModelFallback,
  RequestPhaseGate,
  RequestPlanReview,
  RequestReview,
  TelemetryEvent as ProtoTelemetryEvent,
} from '@org/llm-core-protos';
import {
  BranchJoinMode,
  CandidateReviewOption,
  CandidateReviewRequest,
  DigestMeta,
  FlowRecoveryRequest,
  ModelFallbackRequest,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
  TelemetryEvent,
  TelemetryPayload,
  safeParseInstant,
  safeParseOptionalInstant,
} from '@org/llm-domain-chat';
import { mapLocalVerifyLevelFromProto } from '@org/llm-facade-thinkspace';
import { mapFileChangeSummaries } from '@org/llm-facade-workbench';
import { mapEpicPlanFromProto } from './graph.mappers';
import {
  mapBranchJoinModeFromProto,
  mapContextStageFromProto,
  mapDigestMetaFromProto,
  mapEscalationFlowFromProto,
  mapFileContextLevelFromProto,
  mapRuntimeKindFromProto,
} from './shared.mappers';

export function mapPreviewContext(val: ProtoPreviewContext): PreviewContext {
  return {
    spaceId: val.spaceId || '',
    chatId: val.chatId || '',
    previewId: val.previewId || '',
    stage: mapContextStageFromProto(val.stage),
    managerSystemPrompt: val.managerSystemPrompt || '',
    longTermMemory: val.longTermMemory || [],
    recentHistory: val.recentHistory || [],
    fileContexts: (val.fileContexts || []).map((context) => ({
      path: context.path,
      level: mapFileContextLevelFromProto(context.level),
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
    prompt:
      val.prompt || 'Select a candidate branch to merge into the timeline, or reject all.',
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

export function mapRequestFlowRecovery(val: RequestFlowRecovery): FlowRecoveryRequest {
  const mappedPlan = mapEpicPlanFromProto(
    create(EpicGraphPlanSchema, {
      packages: val.failedPackages ?? [],
    })
  );
  return {
    prompt:
      val.prompt ||
      'Automatic flow retry failed before delivering candidate branches. Retry again or cancel?',
    failedPackages: mappedPlan?.packages ?? [],
  };
}

export function mapTelemetryEvent(telemetry: ProtoTelemetryEvent): TelemetryEvent {
  let domainPayload: TelemetryPayload | undefined = undefined;
  if (telemetry.event?.payload) {
    switch (telemetry.event.payload.case) {
      case 'flowPayload':
        domainPayload = {
          type: 'flow',
          flowId: telemetry.event.payload.value.flowId,
          taskId: telemetry.event.payload.value.taskId,
          agentCount: telemetry.event.payload.value.agentCount,
        };
        break;
      case 'agentPayload':
        domainPayload = {
          type: 'agent',
          flowId: telemetry.event.payload.value.flowId,
          agentId: telemetry.event.payload.value.agentId,
          agentIndex: telemetry.event.payload.value.agentIndex,
          instruction: telemetry.event.payload.value.instruction,
          attempt: telemetry.event.payload.value.attempt,
          trace: telemetry.event.payload.value.trace,
          candidateId: telemetry.event.payload.value.candidateId,
          passed: telemetry.event.payload.value.passed,
        };
        break;
      case 'transitionPayload': {
        const tp = telemetry.event.payload.value;
        const runtime = mapRuntimeKindFromProto(tp.runtime);
        const localVerify = mapLocalVerifyLevelFromProto(tp.localVerify);
        domainPayload = {
          type: 'transition',
          targetThinkState: tp.targetThinkState,
          ...(tp.configPath ? { configPath: tp.configPath } : {}),
          ...(runtime ? { runtime } : {}),
          ...(localVerify ? { localVerify } : {}),
        };
        break;
      }
      case 'escalationPayload':
        domainPayload = {
          type: 'escalation',
          objective: telemetry.event.payload.value.objective,
          contextBrief: telemetry.event.payload.value.contextBrief,
          recommendedFlow: mapEscalationFlowFromProto(
            telemetry.event.payload.value.recommendedFlow
          ),
        };
        break;
    }
  }

  return {
    type: 'telemetry_event',
    channel: telemetry.channel,
    id: telemetry.event?.id || '',
    eventType: telemetry.event?.type || '',
    timestamp: safeParseInstant(telemetry.event?.timestamp),
    message: telemetry.event?.message || '',
    summary: telemetry.event?.summary || '',
    payload: domainPayload,
  };
}

export function mapAsideStarted(proto: ProtoAsideStarted): {
  spaceId: string;
  chatId: string;
  asideBranch: string;
  forkPoint: string;
} {
  return {
    spaceId: proto.spaceId || '',
    chatId: proto.chatId || '',
    asideBranch: proto.asideBranch || '',
    forkPoint: proto.forkPoint || '',
  };
}

export function mapAsideRejoined(proto: ProtoAsideRejoined): {
  spaceId: string;
  chatId: string;
  asideBranch: string;
  parentBranch: string;
  joinNodeId: string;
  mode: BranchJoinMode;
  digests: DigestMeta[];
} {
  return {
    spaceId: proto.spaceId || '',
    chatId: proto.chatId || '',
    asideBranch: proto.asideBranch || '',
    parentBranch: proto.parentBranch || 'main',
    joinNodeId: proto.joinNodeId || '',
    mode: mapBranchJoinModeFromProto(proto.mode),
    digests: (proto.digests || []).map(mapDigestMetaFromProto),
  };
}

export function mapDigestsUpserted(proto: ProtoDigestsUpserted): {
  spaceId: string;
  chatId: string;
  digests: DigestMeta[];
} {
  return {
    spaceId: proto.spaceId || '',
    chatId: proto.chatId || '',
    digests: (proto.digests || []).map(mapDigestMetaFromProto),
  };
}

export function mapChatRuntimeState(proto: ProtoChatRuntimeState): {
  spaceId: string;
  chatId: string;
  mainTurnActive: boolean;
  mainAwaitingHumanGate: boolean;
  activeAsideBranches: string[];
  tagWarmTurns?: number;
} {
  const warmTurns = Math.max(0, proto.tagWarmTurns ?? 0);
  return {
    spaceId: proto.spaceId || '',
    chatId: proto.chatId || '',
    mainTurnActive: Boolean(proto.mainTurnActive),
    mainAwaitingHumanGate: Boolean(proto.mainAwaitingHumanGate),
    activeAsideBranches: (proto.activeAsideBranches || []).filter(Boolean),
    ...(warmTurns > 0 ? { tagWarmTurns: warmTurns } : {}),
  };
}