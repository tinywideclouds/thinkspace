import { create } from '@bufbuild/protobuf';
import {
  EpicGraphPlan as ProtoEpicGraphPlan,
  EpicGraphPlanSchema,
  FanInMode as ProtoFanInMode,
  FlowStatus,
  GraphEvent as ProtoGraphEvent,
  MessageType,
  SyncHistory,
  SyncSubGraph,
  WorkPackageSchema,
} from '@org/llm-core-protos';
import {
  AttentionFocus,
  BranchTagState,
  CandidateResolutionStatus,
  CandidateVerificationStatus,
  DigestMeta,
  EpicGraphPlan,
  FanInMode,
  GraphEvent,
  ProjectionCoordinate,
  WorkPackage,
  safeParseInstant,
  summarizeTraceOrInstruction,
} from '@org/llm-domain-chat';
import { mapFileChangeSummaries } from '@org/llm-facade-workbench';
import {
  mapBranchForkKindFromProto,
  mapBranchJoinModeFromProto,
  mapCandidateResolutionStatusFromProto,
  mapCandidateVerificationStatusFromProto,
  mapDigestMetaFromProto,
  mapFanInModeFromProto,
  mapFanInModeToProto,
  mapWorkPackageStatusFromProto,
  mapWorkPackageStatusToProto,
} from './shared.mappers';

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
    status: mapWorkPackageStatusFromProto(wp.status),
    candidateId: wp.candidateId || undefined,
    leafNodeId: wp.leafNodeId || undefined,
    failureTrace: wp.failureTrace || undefined,
    recoveryGuidance: wp.recoveryGuidance || undefined,
    attempt: wp.attempt ?? 0,
    subFlowId: wp.subFlowId || undefined,
    fanInMode: mapFanInModeFromProto(wp.fanInMode),
  }));

  let phaseFanInModes: Record<number, FanInMode> | undefined;
  if (proto.phaseFanInModes) {
    for (const [rawIdx, rawMode] of Object.entries(proto.phaseFanInModes)) {
      const idx = Number(rawIdx);
      const parsed = mapFanInModeFromProto(rawMode);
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
    defaultFanInMode: mapFanInModeFromProto(proto.defaultFanInMode),
    phaseFanInModes,
  };
}

export function mapEpicPlanToProto(
  plan: EpicGraphPlan | undefined
): ProtoEpicGraphPlan | undefined {
  if (!plan) {
    return undefined;
  }

  const protoPhaseModes: { [key: number]: ProtoFanInMode } = {};
  if (plan.phaseFanInModes) {
    for (const [rawIdx, mode] of Object.entries(plan.phaseFanInModes)) {
      const idx = Number(rawIdx);
      const protoMode = mapFanInModeToProto(mode);
      if (Number.isInteger(idx) && idx >= 0 && protoMode !== ProtoFanInMode.UNSPECIFIED) {
        protoPhaseModes[idx] = protoMode;
      }
    }
  }

  return create(EpicGraphPlanSchema, {
    goal: plan.goal || '',
    invariants: plan.invariants || '',
    defaultFanInMode: mapFanInModeToProto(plan.defaultFanInMode),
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
        status: mapWorkPackageStatusToProto(wp.status),
        candidateId: wp.candidateId || '',
        leafNodeId: wp.leafNodeId || '',
        failureTrace: wp.failureTrace || '',
        recoveryGuidance: wp.recoveryGuidance || '',
        attempt: wp.attempt ?? 0,
        subFlowId: wp.subFlowId || '',
        fanInMode: mapFanInModeToProto(wp.fanInMode),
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
  verificationStatus: CandidateVerificationStatus;
  resolutionStatus: CandidateResolutionStatus;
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
    if (params.verificationStatus === 'verify_skipped') {
      return params.filesCount > 0
        ? `Candidate draft (${fileLabel} changed · verification skipped)`
        : 'Candidate draft (verification skipped)';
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
      const verificationStatus = mapCandidateVerificationStatusFromProto(val.verificationStatus);
      const mappedRes = mapCandidateResolutionStatusFromProto(val.resolutionStatus);
      const resolutionStatus: CandidateResolutionStatus =
        mappedRes || (verificationStatus ? 'pending' : val.accepted ? 'accepted' : 'rejected');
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

    case 'branchFork': {
      const bf = protoEvent.payload.value;
      const forkedBranch = (bf.forkedBranch || '').trim();
      const parentBranch = (bf.parentBranch || '').trim() || 'main';
      const kind = mapBranchForkKindFromProto(bf.kind, forkedBranch);
      const label =
        (bf.label || '').trim() ||
        (kind === 'origin'
          ? `Branched from ${parentBranch}`
          : `Forked ${forkedBranch}`);
      return {
        ...base,
        type: 'branch_fork',
        content: label,
        forkedBranch,
        parentBranch,
        forkPoint: (bf.forkPoint || '').trim(),
        kind,
        label,
      };
    }

    case 'branchJoin': {
      const bj = protoEvent.payload.value;
      const mode = mapBranchJoinModeFromProto(bj.mode);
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
  tagState?: BranchTagState;
  nextCursor: string;
  hasMore: boolean;
  coordinate: ProjectionCoordinate;
} {
  const validEvents = payload.recentEvents
    .map((e) => mapGraphEvent(e))
    .filter((e): e is GraphEvent => e !== null);

  const tagState: BranchTagState | undefined = payload.tagState
    ? {
        pinnedTags: payload.tagState.pinnedTags ? [...payload.tagState.pinnedTags] : [],
        epochTags: payload.tagState.epochTags ? [...payload.tagState.epochTags] : [],
        fastTags: payload.tagState.fastTags ? [...payload.tagState.fastTags] : [],
        warmTurnsRemaining: Math.max(0, payload.tagState.warmTurnsRemaining ?? 0),
        ...(payload.tagState.digestionHorizonEvent
          ? { digestionHorizonEvent: payload.tagState.digestionHorizonEvent }
          : {}),
      }
    : undefined;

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
    ...(tagState ? { tagState } : {}),
    nextCursor: payload.nextCursor,
    hasMore: payload.hasMore,
    coordinate: {
      spaceId: payload.spaceId,
      chatId: payload.chatId,
      projectionId: payload.projectionId || 'main',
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