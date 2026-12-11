import { create } from '@bufbuild/protobuf';
import {
  AsideRejoined as ProtoAsideRejoined,
  AsideStarted as ProtoAsideStarted,
  ContextSource as ProtoContextSource,
  ContextSourceSchema,
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  DigestMeta as ProtoDigestMeta,
  EpicGraphPlan as ProtoEpicGraphPlan,
  EpicGraphPlanSchema,
  EscalationFlow as ProtoEscalationFlow,
  FlowStatus,
  GraphEvent as ProtoGraphEvent,
  MessageType,
  PhaseGateAction as ProtoPhaseGateAction,
  PreviewContext as ProtoPreviewContext,
  ProjectionCoordinate as ProtoProjectionCoordinate,
  RequestModelFallback,
  RequestPhaseGate,
  RequestPlanReview,
  RequestReview,
  SyncHistory,
  SyncSubGraph,
  TelemetryEvent as ProtoTelemetryEvent,
  WSEvent,
  WSEventSchema,
  WorkPackageSchema,
} from '@org/llm-core-protos';
import {
  AttentionFocus,
  BranchJoinMode,
  CandidateReviewOption,
  CandidateReviewRequest,
  ContextSource,
  ContextStage,
  DelegationStrategy,
  DigestMeta,
  EpicGraphPlan,
  EscalationFlow,
  FanInMode,
  GraphEvent,
  ModelFallbackAction,
  ModelFallbackRequest,
  ModelFallbackScope,
  PhaseGateAction,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
  ProjectionCoordinate,
  StartAsideOptions,
  SubmitAsidePromptOptions,
  SubmitPromptOptions,
  TelemetryEvent,
  TelemetryPayload,
  WorkPackage,
  parseShortcutEscalationFlow,
  resolveTargetFlowName,
  safeParseInstant,
  safeParseOptionalInstant,
  summarizeTraceOrInstruction,
} from '@org/llm-domain-chat';
import { mapFileChangeSummaries } from '@org/llm-facade-workbench';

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

function parseFanInMode(raw: string | undefined): FanInMode | undefined {
  switch ((raw || '').trim()) {
    case 'timeline_review':
      return 'timeline_review';
    case 'brief_receipt':
      return 'brief_receipt';
    case 'graph_only':
      return 'graph_only';
    default:
      return undefined;
  }
}

export function mapEpicPlanFromProto(
  proto: ProtoEpicGraphPlan | undefined
): EpicGraphPlan | undefined {
  if (!proto) {
    return undefined;
  }
  const packages: WorkPackage[] = (proto.packages || []).map((wp) => ({
    id: wp.id || '',
    title: wp.title || '',
    instruction: wp.instruction || '',
    dependsOn: wp.dependsOn ? [...wp.dependsOn] : [],
    targetFiles: wp.targetFiles ? [...wp.targetFiles] : [],
    agentCount: wp.agentCount && wp.agentCount > 0 ? wp.agentCount : 1,
    requireGate: Boolean(wp.requireGate),
    riskReason: wp.riskReason || undefined,
    status: wp.status || 'pending',
    candidateId: wp.candidateId || undefined,
    leafNodeId: wp.leafNodeId || undefined,
    failureTrace: wp.failureTrace || undefined,
    recoveryGuidance: wp.recoveryGuidance || undefined,
    attempt: wp.attempt ?? 0,
    subFlowId: wp.subFlowId || undefined,
    fanInMode: parseFanInMode(wp.fanInMode),
  }));

  let phaseFanInModes: Record<number, FanInMode> | undefined;
  if (proto.phaseFanInModes) {
    for (const [rawIdx, rawMode] of Object.entries(proto.phaseFanInModes)) {
      const idx = Number(rawIdx);
      const parsed = parseFanInMode(rawMode);
      if (Number.isInteger(idx) && idx >= 0 && parsed) {
        if (!phaseFanInModes) {
          phaseFanInModes = {};
        }
        phaseFanInModes[idx] = parsed;
      }
    }
  }

  return {
    goal: proto.goal || '',
    invariants: proto.invariants || '',
    packages,
    defaultFanInMode: parseFanInMode(proto.defaultFanInMode),
    phaseFanInModes,
  };
}

export function mapEpicPlanToProto(
  plan: EpicGraphPlan | undefined
): ProtoEpicGraphPlan | undefined {
  if (!plan) {
    return undefined;
  }

  const protoPhaseModes: { [key: number]: string } = {};
  if (plan.phaseFanInModes) {
    for (const [rawIdx, mode] of Object.entries(plan.phaseFanInModes)) {
      const idx = Number(rawIdx);
      if (Number.isInteger(idx) && idx >= 0 && mode) {
        protoPhaseModes[idx] = mode;
      }
    }
  }

  return create(EpicGraphPlanSchema, {
    goal: plan.goal || '',
    invariants: plan.invariants || '',
    defaultFanInMode: plan.defaultFanInMode || '',
    phaseFanInModes: protoPhaseModes,
    packages: (plan.packages || []).map((wp) =>
      create(WorkPackageSchema, {
        id: wp.id,
        title: wp.title,
        instruction: wp.instruction,
        dependsOn: wp.dependsOn ? [...wp.dependsOn] : [],
        targetFiles: wp.targetFiles ? [...wp.targetFiles] : [],
        agentCount: wp.agentCount > 0 ? wp.agentCount : 1,
        requireGate: Boolean(wp.requireGate),
        riskReason: wp.riskReason || '',
        status: wp.status || 'pending',
        candidateId: wp.candidateId || '',
        leafNodeId: wp.leafNodeId || '',
        failureTrace: wp.failureTrace || '',
        recoveryGuidance: wp.recoveryGuidance || '',
        attempt: wp.attempt ?? 0,
        subFlowId: wp.subFlowId || '',
        fanInMode: wp.fanInMode || '',
      })
    ),
  });
}

function mapFlowStatus(status: FlowStatus): 'UNSPECIFIED' | 'RUNNING' | 'COMPLETED' | 'FAILED' {
  switch (status) {
    case FlowStatus.RUNNING:
      return 'RUNNING';
    case FlowStatus.COMPLETED:
      return 'COMPLETED';
    case FlowStatus.FAILED:
      return 'FAILED';
    default:
      return 'UNSPECIFIED';
  }
}

function formatCandidateResolutionContent(params: {
  accepted: boolean;
  passed: boolean;
  verificationStatus: string;
  resolutionStatus: string;
  filesCount: number;
  reason: string;
}): string {
  const fileLabel = params.filesCount === 1 ? '1 file' : `${params.filesCount} files`;
  const isPendingOutcome =
    params.resolutionStatus === 'pending' ||
    (params.resolutionStatus === '' && params.verificationStatus !== '');

  if (isPendingOutcome) {
    if (params.verificationStatus === 'no_changes') {
      return 'Candidate completed (no file changes)';
    }
    const isVerified = params.verificationStatus === 'verified' || params.passed;
    if (isVerified) {
      return params.filesCount > 0
        ? `Candidate verified (${fileLabel} changed)`
        : 'Candidate verified';
    }
    const headline =
      params.filesCount > 0
        ? `Candidate verification failed (${fileLabel} changed)`
        : 'Candidate verification failed';
    const reasonSummary = summarizeTraceOrInstruction(params.reason);
    return reasonSummary ? `${headline}: ${reasonSummary}` : headline;
  }

  const statusLabel =
    params.resolutionStatus === 'superseded'
      ? 'SUPERSEDED'
      : params.accepted || params.resolutionStatus === 'accepted'
        ? 'ACCEPTED'
        : 'REJECTED';
  return params.reason ? `Proposal ${statusLabel}: ${params.reason}` : `Proposal ${statusLabel}`;
}

export function mapGraphEvent(protoEvent: ProtoGraphEvent): GraphEvent | null {
  if (!protoEvent.payload || protoEvent.payload.case === undefined) {
    console.warn(`[ChatWsFacade] GraphEvent ${protoEvent.id} has no valid payload.`);
    return null;
  }

  const base = {
    id: protoEvent.id,
    timestamp: safeParseInstant(protoEvent.timestamp),
    tags: protoEvent.tags ? [...protoEvent.tags] : [],
    tombstoned: Boolean(protoEvent.tombstoned),
    metadata: protoEvent.metadata ? { ...protoEvent.metadata } : {},
    edges: protoEvent.edges ? { ...protoEvent.edges } : {},
  };

  switch (protoEvent.payload.case) {
    case 'message': {
      const msgType = protoEvent.payload.value.type;
      let domainType: 'prompt' | 'model' | 'system' = 'prompt';

      if (msgType === MessageType.MODEL) {
        domainType = 'model';
      } else if (msgType === MessageType.SYSTEM) {
        domainType = 'system';
      }

      return {
        ...base,
        type: domainType,
        content: protoEvent.payload.value.text,
      };
    }

    case 'fileDelta':
      return {
        ...base,
        type: 'file_delta',
        content: protoEvent.payload.value.summary,
        path: protoEvent.payload.value.path,
        previewSnippet: protoEvent.payload.value.previewSnippet,
        fileRef: protoEvent.payload.value.fileRef,
        parentId: protoEvent.payload.value.parentId || undefined,
      };

    case 'candidateProposal':
      return {
        ...base,
        type: 'candidate_proposal',
        content: protoEvent.payload.value.description,
        candidateId: protoEvent.payload.value.candidateId,
        description: protoEvent.payload.value.description,
        files: protoEvent.payload.value.files ? [...protoEvent.payload.value.files] : [],
        diffSnippet: protoEvent.payload.value.diffSnippet || '',
      };

    case 'candidateResolution': {
      const val = protoEvent.payload.value;
      const reason = val.reason || '';
      const verificationStatus = val.verificationStatus || '';
      const resolutionStatus =
        val.resolutionStatus ||
        (verificationStatus ? 'pending' : val.accepted ? 'accepted' : 'rejected');
      const files = mapFileChangeSummaries(val.files);
      const passed = val.passed || verificationStatus === 'verified';

      return {
        ...base,
        type: 'candidate_resolution',
        content: formatCandidateResolutionContent({
          accepted: val.accepted,
          passed,
          verificationStatus,
          resolutionStatus,
          filesCount: files.length,
          reason,
        }),
        candidateId: val.candidateId,
        accepted: val.accepted,
        reason,
        passed,
        verificationStatus,
        resolutionStatus,
        baseRef: val.baseRef || undefined,
        targetRef: val.targetRef || undefined,
        files,
      };
    }

    case 'flowExecution':
      return {
        ...base,
        type: 'flow_execution',
        content: protoEvent.payload.value.summary,
        flowId: protoEvent.payload.value.flowId,
        taskId: protoEvent.payload.value.taskId,
        task: protoEvent.payload.value.task,
        status: mapFlowStatus(protoEvent.payload.value.status),
        error: protoEvent.payload.value.error,
        agents: protoEvent.payload.value.agents.map((a) => ({
          agentId: a.agentId,
          candidateId: a.candidateId || undefined,
          passed: a.passed,
          instruction: a.instruction,
          rawPayload: a.rawPayload,
          verificationTrace: a.verificationTrace,
          stateDelta: a.stateDelta,
          baseRef: a.baseRef || undefined,
          targetRef: a.targetRef || undefined,
          files: mapFileChangeSummaries(a.files),
        })),
        epicPlan: mapEpicPlanFromProto(protoEvent.payload.value.epicPlan),
      };

    case 'branchJoin': {
      const bj = protoEvent.payload.value;
      const mode = normalizeBranchJoinMode(bj.mode);
      return {
        ...base,
        type: 'branch_join',
        content: bj.summary || `Aside rejoined (${mode})`,
        joinedBranch: bj.joinedBranch || '',
        forkPoint: bj.forkPoint || '',
        tipNodeId: bj.tipNodeId || '',
        mode,
        ...(bj.digestId ? { digestId: bj.digestId } : {}),
        compactedNodeIds: bj.compactedNodeIds ? [...bj.compactedNodeIds] : [],
      };
    }

    default:
      console.warn(`[ChatWsFacade] Unknown GraphEvent payload: ${protoEvent.payload}`);
      return null;
  }
}

export function mapSyncHistory(payload: SyncHistory): {
  recentEvents: GraphEvent[];
  digests: Record<string, DigestMeta>;
  focus: AttentionFocus;
  nextCursor: string;
  hasMore: boolean;
  coordinate: ProjectionCoordinate;
} {
  const validEvents = payload.recentEvents
    .map((e) => mapGraphEvent(e))
    .filter((e): e is GraphEvent => e !== null);

  return {
    recentEvents: validEvents,
    digests: Object.entries(payload.digests).reduce(
      (accumulator, [key, digest]) => {
        accumulator[key] = mapDigestMetaFromProto(digest);
        return accumulator;
      },
      {} as Record<string, DigestMeta>
    ),
    focus: {
      primaryFocus: payload.focus?.primaryFocus ? [...payload.focus.primaryFocus] : [],
      relatedContext: payload.focus?.relatedContext ? [...payload.focus.relatedContext] : [],
      dormantLenses: payload.focus?.dormantLenses ? [...payload.focus.dormantLenses] : [],
    },
    nextCursor: payload.nextCursor,
    hasMore: payload.hasMore,
    coordinate: {
      spaceId: payload.spaceId,
      chatId: payload.chatId,
      projectionId: payload.projectionId,
    },
  };
}

export function mapSyncSubGraph(payload: SyncSubGraph): {
  events: GraphEvent[];
  coordinate: ProjectionCoordinate;
} {
  const validEvents = payload.events
    .map((e) => mapGraphEvent(e))
    .filter((e): e is GraphEvent => e !== null);

  return {
    events: validEvents,
    coordinate: {
      spaceId: payload.spaceId,
      chatId: payload.chatId,
      projectionId: payload.projectionId,
    },
  };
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
      case 'transitionPayload':
        domainPayload = {
          type: 'transition',
          targetThinkState: telemetry.event.payload.value.targetThinkState,
        };
        break;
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
    mode: normalizeBranchJoinMode(proto.mode),
    digests: (proto.digests || []).map(mapDigestMetaFromProto),
  };
}

function mapContextSourcesToProto(sources?: ContextSource[]): ProtoContextSource[] {
  return (sources || [])
    .filter((s) => Boolean(s && s.url?.trim()))
    .map((s) => {
      const url = s.url.trim();
      const retrievalUrl = s.retrievalUrl?.trim() || url;
      return create(ContextSourceSchema, {
        kind: (s.kind || 'web').trim(),
        title: (s.title || '').trim(),
        url,
        retrievalUrl,
        description: (s.description || '').trim(),
      });
    });
}

export function buildSubmitPromptEvent(
  text: string,
  spaceId: string,
  chatId: string,
  options?: SubmitPromptOptions
): WSEvent {
  const resolvedEnum =
    options?.flowOverride ?? parseShortcutEscalationFlow(options?.targetFlow);
  const resolvedTargetFlow = resolveTargetFlowName(
    options?.targetFlow,
    options?.flowOverride
  );

  return create(WSEventSchema, {
    payload: {
      case: 'submitPrompt',
      value: {
        text,
        spaceId,
        chatId,
        flowOverride: mapEscalationFlowToProto(resolvedEnum),
        roleOverride: options?.roleOverride || '',
        additionalContext: options?.additionalContext || '',
        targetFlow: resolvedTargetFlow,
        contextSources: mapContextSourcesToProto(options?.contextSources),
      },
    },
  });
}

export function buildRetryTurnEvent(
  spaceId: string,
  chatId: string,
  targetEventId: string,
  options?: Pick<SubmitPromptOptions, 'roleOverride' | 'targetFlow' | 'flowOverride'>
): WSEvent {
  const resolvedTargetFlow = resolveTargetFlowName(
    options?.targetFlow,
    options?.flowOverride
  );

  return create(WSEventSchema, {
    payload: {
      case: 'retryTurn',
      value: {
        spaceId,
        chatId,
        targetEventId,
        roleOverride: options?.roleOverride || '',
        targetFlow: resolvedTargetFlow,
      },
    },
  });
}

export function buildCancelTurnEvent(spaceId: string, chatId: string): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'cancelTurn',
      value: {
        spaceId,
        chatId,
      },
    },
  });
}

export function buildStartAsideEvent(
  spaceId: string,
  chatId: string,
  options?: StartAsideOptions
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'startAside',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        forkPoint: (options?.forkPoint || '').trim(),
        initialPrompt: options?.initialPrompt || '',
        contextSources: mapContextSourcesToProto(options?.contextSources),
      },
    },
  });
}

export function buildSubmitAsidePromptEvent(
  spaceId: string,
  chatId: string,
  asideBranch: string,
  text: string,
  options?: SubmitAsidePromptOptions
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'submitAsidePrompt',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        asideBranch: asideBranch.trim(),
        text,
        additionalContext: options?.additionalContext || '',
        contextSources: mapContextSourcesToProto(options?.contextSources),
      },
    },
  });
}

export function buildRejoinAsideEvent(
  spaceId: string,
  chatId: string,
  asideBranch: string,
  mode: BranchJoinMode = 'splice'
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'rejoinAside',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        asideBranch: asideBranch.trim(),
        mode: normalizeBranchJoinMode(mode),
      },
    },
  });
}

export function buildCancelAsideTurnEvent(
  spaceId: string,
  chatId: string,
  asideBranch = ''
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'cancelAsideTurn',
      value: {
        spaceId: spaceId.trim(),
        chatId: chatId.trim(),
        asideBranch: asideBranch.trim(),
      },
    },
  });
}

export function buildLoadHistoryEvent(
  spaceId: string,
  chatId: string,
  cursor: string,
  limit: number,
  digestLimit = 0
): WSEvent {
  return create(WSEventSchema, {
    payload: {
      case: 'loadHistory',
      value: { spaceId, chatId, cursor, limit, digestLimit },
    },
  });
}

export function buildLoadSubGraphEvent(
  spaceId: string,
  chatId: string,
  graphId: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'loadSubGraph', value: { spaceId, chatId, graphId } },
  });
}

export function buildForkChatEvent(
  spaceId: string,
  chatId: string,
  targetEventId: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'forkChat', value: { spaceId, chatId, targetEventId } },
  });
}

export function buildInlineEditEvent(
  spaceId: string,
  chatId: string,
  targetEventId: string,
  newText: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'inlineEdit', value: { spaceId, chatId, targetEventId, newText } },
  });
}

export function buildSwitchBranchEvent(
  spaceId: string,
  chatId: string,
  targetBranch: string
): WSEvent {
  return create(WSEventSchema, {
    payload: { case: 'switchBranch', value: { spaceId, chatId, targetBranch } },
  });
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