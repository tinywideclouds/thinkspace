import { create } from '@bufbuild/protobuf';
import {
  DigestMeta as ProtoDigestMeta,
  EpicGraphPlan as ProtoEpicGraphPlan,
  EpicGraphPlanSchema,
  FileChangeSummary as ProtoFileChangeSummary,
  FlowStatus,
  GraphEvent as ProtoGraphEvent,
  MessageType,
  ProjectionCoordinate as ProtoProjectionCoordinate,
  SyncHistory,
  SyncSubGraph,
  WorkPackageSchema,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { safeParseInstant } from '../time';
import { summarizeTraceOrInstruction } from '../trace';
import {
  AttentionFocus,
  BranchJoinMode,
  DigestMeta,
  EpicGraphPlan,
  FanInMode,
  FileChangeSummary,
  GraphEvent,
  ProjectionCoordinate,
  WorkPackage,
} from './graph.models';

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

export function mapFileChangeSummaries(
  files: ProtoFileChangeSummary[] | undefined
): FileChangeSummary[] {
  if (!files || files.length === 0) {
    return [];
  }
  return files.map((f) => ({
    path: f.path,
    oldPath: f.oldPath || undefined,
    status: f.status || 'modified',
    additions: f.additions ?? 0,
    deletions: f.deletions ?? 0,
  }));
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
    console.warn(`[LlmFacade] GraphEvent ${protoEvent.id} has no valid payload.`);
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
      console.warn(`[LlmFacade] Unknown GraphEvent payload: ${protoEvent.payload}`);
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