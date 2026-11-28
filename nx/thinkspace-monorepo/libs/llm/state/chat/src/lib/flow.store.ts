import { Injectable, computed, inject, signal } from '@angular/core';
import {
  ChangeKind,
  FileChangeRecord,
  createFileChangeRecord,
  diffTextToChangeBlocks,
  parseUnifiedDiffFiles,
} from '@org/core-file-utils';
import {
  AgentRecord,
  CandidateResolutionStatus,
  CandidateVerificationStatus,
  FileChangeSummary,
  TelemetryEvent,
  summarizeTraceOrInstruction,
} from '@org/llm-core-facade';
import {
  CandidateResolutionChatItem,
  ChatItem,
  FlowAgentState,
  FlowExecutionChatItem,
  FlowState,
  InspectedFileChange,
  LogItem,
  TimelineEntry,
} from './chat.models';
import { GraphStore } from './graph.store';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { WorkbenchService, normalizeCandidateId } from './workbench.service';

export type CandidateDiffLookup = (
  candidateIdOrRef: string,
  baseBranch?: string
) => FileChangeRecord[] | null;

interface CandidateMetaAggregate {
  candidateId: string;
  agentId?: string;
  passed?: boolean;
  verificationStatus?: CandidateVerificationStatus;
  resolutionStatus?: CandidateResolutionStatus;
  accepted?: boolean;
  baseRef?: string;
  targetRef?: string;
  traceSummary?: string;
  files?: FileChangeSummary[];
}

function buildCandidateMetaMap(items: ChatItem[]): Map<string, CandidateMetaAggregate> {
  const byCandidate = new Map<string, CandidateMetaAggregate>();

  const ensure = (rawId: string): CandidateMetaAggregate => {
    const id = normalizeCandidateId(rawId);
    let existing = byCandidate.get(id);
    if (!existing) {
      existing = { candidateId: id };
      byCandidate.set(id, existing);
    }
    return existing;
  };

  for (const item of items) {
    if (item.type === 'flow_execution') {
      for (const agent of item.agents) {
        if (!agent.candidateId) continue;
        const agg = ensure(agent.candidateId);
        agg.agentId = agg.agentId || agent.agentId;
        agg.passed = agent.passed;
        agg.verificationStatus =
          agg.verificationStatus || (agent.passed ? 'verified' : 'verify_failed');
        agg.baseRef = agent.baseRef || agg.baseRef;
        agg.targetRef = agent.targetRef || agg.targetRef;
        agg.traceSummary =
          summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction) ||
          agg.traceSummary;
        if (agent.files?.length) {
          agg.files = agent.files;
        }
      }
    } else if (item.type === 'candidate_resolution' && item.candidateId) {
      const agg = ensure(item.candidateId);
      const agentFromMeta = item.metadata?.['agent_id'];
      if (agentFromMeta) {
        agg.agentId = agg.agentId || agentFromMeta;
      }
      if (item.verificationStatus) {
        agg.verificationStatus = item.verificationStatus;
      }
      if (item.passed !== undefined && (item.verificationStatus || agg.passed === undefined)) {
        agg.passed = item.passed;
      }
      if (item.resolutionStatus && item.resolutionStatus !== 'pending') {
        agg.resolutionStatus = item.resolutionStatus;
        agg.accepted = item.accepted;
        agg.targetRef = item.targetRef || agg.targetRef;
      } else {
        agg.resolutionStatus = agg.resolutionStatus || item.resolutionStatus || 'pending';
        if (agg.accepted === undefined) {
          agg.accepted = item.accepted;
        }
        agg.targetRef = agg.targetRef || item.targetRef;
      }
      agg.baseRef = item.baseRef || agg.baseRef;
      if (item.files?.length) {
        agg.files = item.files;
      }
      if (item.reason) {
        agg.traceSummary = summarizeTraceOrInstruction(item.reason) || agg.traceSummary;
      }
    }
  }

  return byCandidate;
}

function summaryToPointerRecord(summary: FileChangeSummary): FileChangeRecord {
  return createFileChangeRecord({
    path: summary.path,
    oldPath: summary.oldPath,
    status: (summary.status as ChangeKind) || 'modified',
    blocks: [],
    additions: summary.additions,
    deletions: summary.deletions,
  });
}

function buildAgentFileChanges(
  agent: AgentRecord,
  metaMap: Map<string, CandidateMetaAggregate>,
  getCachedDiff?: CandidateDiffLookup
): InspectedFileChange[] {
  const normCandId = agent.candidateId ? normalizeCandidateId(agent.candidateId) : undefined;
  const agg = normCandId ? metaMap.get(normCandId) : undefined;
  const baseRef = agent.baseRef || agg?.baseRef;
  const targetRef =
    agg?.targetRef ||
    agent.targetRef ||
    (normCandId
      ? agg?.accepted === false && agg?.resolutionStatus === 'rejected'
        ? `proposal-${normCandId}`
        : `candidate/${normCandId}`
      : undefined);

  const sharedMeta = {
    candidateId: normCandId,
    agentId: agent.agentId,
    passed: agent.passed,
    verificationStatus:
      agg?.verificationStatus || (agent.passed ? 'verified' : 'verify_failed'),
    resolutionStatus: agg?.resolutionStatus || 'pending',
    accepted: agg?.accepted,
    baseRef,
    targetRef,
    traceSummary:
      summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction) ||
      agg?.traceSummary,
  };

  const cached = normCandId && getCachedDiff ? getCachedDiff(normCandId, baseRef) : null;
  if (cached && cached.length > 0) {
    return cached.map((rec) => ({
      ...rec,
      ...sharedMeta,
      hydrated: true,
    }));
  }

  if (agent.stateDelta) {
    const parsed = parseUnifiedDiffFiles(agent.stateDelta);
    if (parsed.length > 0) {
      return parsed.map((rec) => ({
        ...rec,
        ...sharedMeta,
        hydrated: true,
      }));
    }
    const blocks = diffTextToChangeBlocks(agent.stateDelta);
    const fallbackPath = normCandId ? `candidate/${normCandId}` : `${agent.agentId}/delta`;
    return [
      {
        ...createFileChangeRecord({ path: fallbackPath, blocks }),
        ...sharedMeta,
        hydrated: true,
      },
    ];
  }

  const pointerSummaries = agent.files?.length ? agent.files : agg?.files ?? [];
  return pointerSummaries.map((summary) => ({
    ...summaryToPointerRecord(summary),
    ...sharedMeta,
    hydrated: false,
  }));
}

function buildResolutionItemChanges(
  item: CandidateResolutionChatItem,
  metaMap: Map<string, CandidateMetaAggregate>,
  getCachedDiff?: CandidateDiffLookup
): InspectedFileChange[] {
  const normCandId = normalizeCandidateId(item.candidateId || '');
  const agg = normCandId ? metaMap.get(normCandId) : undefined;
  const baseRef = item.baseRef || agg?.baseRef;
  const resolutionStatus =
    agg?.resolutionStatus || item.resolutionStatus || (item.accepted ? 'accepted' : 'pending');
  const accepted = agg?.accepted ?? item.accepted;
  const targetRef =
    agg?.targetRef ||
    item.targetRef ||
    (normCandId
      ? resolutionStatus === 'rejected' || resolutionStatus === 'superseded'
        ? `proposal-${normCandId}`
        : `candidate/${normCandId}`
      : undefined);

  const sharedMeta = {
    candidateId: normCandId || undefined,
    agentId: item.metadata?.['agent_id'] || agg?.agentId,
    passed: item.passed ?? agg?.passed,
    verificationStatus: item.verificationStatus || agg?.verificationStatus,
    resolutionStatus,
    accepted,
    baseRef,
    targetRef,
    traceSummary: summarizeTraceOrInstruction(item.reason) || agg?.traceSummary,
  };

  const cached = normCandId && getCachedDiff ? getCachedDiff(normCandId, baseRef) : null;
  if (cached && cached.length > 0) {
    return cached.map((rec) => ({
      ...rec,
      ...sharedMeta,
      hydrated: true,
    }));
  }

  const pointerSummaries = item.files?.length ? item.files : agg?.files ?? [];
  return pointerSummaries.map((summary) => ({
    ...summaryToPointerRecord(summary),
    ...sharedMeta,
    hydrated: false,
  }));
}

/**
 * Extracts deduplicated InspectedFileChange records across subgraph items,
 * upgrading lean pointer manifests with cached ChangeBlocks when materialized.
 */
export function extractInspectedFileChanges(
  items: ChatItem[],
  getCachedDiff?: CandidateDiffLookup
): InspectedFileChange[] {
  const metaMap = buildCandidateMetaMap(items);
  const byKey = new Map<string, InspectedFileChange>();

  const upsertChange = (change: InspectedFileChange) => {
    const key = `${change.candidateId ?? change.agentId ?? 'delta'}::${change.path}`;
    const existing = byKey.get(key);
    if (!existing || (!existing.hydrated && change.hydrated)) {
      byKey.set(key, change);
    }
  };

  for (const item of items) {
    if (item.type === 'flow_execution') {
      for (const agent of item.agents) {
        for (const change of buildAgentFileChanges(agent, metaMap, getCachedDiff)) {
          upsertChange(change);
        }
      }
    } else if (item.type === 'candidate_resolution') {
      for (const change of buildResolutionItemChanges(item, metaMap, getCachedDiff)) {
        upsertChange(change);
      }
    } else if (item.type === 'candidate_proposal') {
      const normCandId = normalizeCandidateId(item.candidateId || '');
      const agg = normCandId ? metaMap.get(normCandId) : undefined;
      const cached = normCandId && getCachedDiff ? getCachedDiff(normCandId, agg?.baseRef) : null;
      const traceSummary = summarizeTraceOrInstruction(item.description || item.content);

      if (cached && cached.length > 0) {
        for (const rec of cached) {
          upsertChange({
            ...rec,
            candidateId: normCandId || undefined,
            accepted: agg?.accepted,
            resolutionStatus: agg?.resolutionStatus,
            targetRef: agg?.targetRef || (normCandId ? `candidate/${normCandId}` : undefined),
            traceSummary,
            hydrated: true,
          });
        }
      } else if (item.diffSnippet) {
        const parsed = parseUnifiedDiffFiles(item.diffSnippet);
        if (parsed.length > 0) {
          for (const rec of parsed) {
            upsertChange({
              ...rec,
              candidateId: normCandId || undefined,
              accepted: agg?.accepted,
              traceSummary,
              hydrated: true,
            });
          }
        } else {
          const blocks = diffTextToChangeBlocks(item.diffSnippet);
          for (const filePath of item.files || []) {
            upsertChange({
              ...createFileChangeRecord({ path: filePath, blocks }),
              candidateId: normCandId || undefined,
              accepted: agg?.accepted,
              traceSummary,
              hydrated: true,
            });
          }
        }
      } else {
        for (const filePath of item.files || []) {
          upsertChange({
            ...createFileChangeRecord({ path: filePath, blocks: [] }),
            candidateId: normCandId || undefined,
            accepted: agg?.accepted,
            targetRef: normCandId ? `candidate/${normCandId}` : undefined,
            traceSummary,
            hydrated: false,
          });
        }
      }
    } else if (item.type === 'file_delta' && item.path) {
      const blocks = item.previewSnippet ? diffTextToChangeBlocks(item.previewSnippet) : [];
      upsertChange({
        ...createFileChangeRecord({ path: item.path, blocks }),
        agentId: item.metadata?.['agent_id'] || undefined,
        targetRef: item.fileRef || undefined,
        traceSummary: summarizeTraceOrInstruction(item.content),
        hydrated: blocks.length > 0,
      });
    }
  }

  return Array.from(byKey.values());
}

/**
 * Extracts file changes scoped to a single selected graph node (plus its connected context items).
 */
export function extractNodeFileChanges(
  node: ChatItem | null,
  contextItems: ChatItem[],
  getCachedDiff?: CandidateDiffLookup,
  selectedAgentId?: string | null
): InspectedFileChange[] {
  if (!node) return [];

  if (node.type === 'file_delta' || node.type === 'candidate_proposal') {
    return extractInspectedFileChanges(
      [node, ...contextItems.filter((i) => i.type === 'candidate_resolution')],
      getCachedDiff
    ).filter((c) =>
      node.type === 'file_delta'
        ? c.path === node.path
        : c.candidateId === normalizeCandidateId(node.candidateId)
    );
  }

  if (node.type === 'candidate_resolution') {
    const targetCand = normalizeCandidateId(node.candidateId || '');
    const matching = contextItems.filter(
      (i) =>
        (i.type === 'candidate_resolution' && normalizeCandidateId(i.candidateId) === targetCand) ||
        (i.type === 'candidate_proposal' && normalizeCandidateId(i.candidateId) === targetCand) ||
        (i.type === 'flow_execution' &&
          i.agents.some((a) => a.candidateId && normalizeCandidateId(a.candidateId) === targetCand))
    );
    const changes = extractInspectedFileChanges([node, ...matching], getCachedDiff);
    return targetCand ? changes.filter((c) => c.candidateId === targetCand) : changes;
  }

  if (node.type === 'flow_execution') {
    const scopedNode: FlowExecutionChatItem =
      selectedAgentId && node.agents.some((a) => a.agentId === selectedAgentId)
        ? { ...node, agents: node.agents.filter((a) => a.agentId === selectedAgentId) }
        : node;

    const agentIds = new Set(scopedNode.agents.map((a) => a.agentId));
    const candIds = new Set(
      scopedNode.agents
        .map((a) => (a.candidateId ? normalizeCandidateId(a.candidateId) : ''))
        .filter(Boolean)
    );

    const related = contextItems.filter((item) => {
      if (item.id === node.id) return false;
      if ('candidateId' in item && item.candidateId) {
        const norm = normalizeCandidateId(item.candidateId);
        if (candIds.size > 0) return candIds.has(norm);
        if (selectedAgentId && item.metadata?.['agent_id']) {
          return item.metadata['agent_id'] === selectedAgentId;
        }
        return true;
      }
      if (item.type === 'file_delta') {
        if (selectedAgentId && item.metadata?.['agent_id']) {
          return agentIds.has(item.metadata['agent_id']);
        }
        return item.parentId === node.id || item.metadata?.['flow_id'] === node.flowId;
      }
      return false;
    });

    return extractInspectedFileChanges([scopedNode, ...related], getCachedDiff);
  }

  return [];
}

@Injectable({ providedIn: 'root' })
export class FlowStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);

  public flowStates = signal(new Map<string, FlowState>());
  public systemLogs = signal<LogItem[]>([]);
  public retainLogs = signal(false);

  public inspectedFlow = signal<FlowExecutionChatItem | null>(null);
  public inspectedGraphId = signal<string | null>(null);

  /**
   * Resolves the live FlowExecutionChatItem from GraphStore matching inspectedGraphId,
   * so in-flight EpicPlan wave status updates stream reactively into the Epic Graph Viewer.
   */
  public inspectedLiveFlowItem = computed<FlowExecutionChatItem | null>(() => {
    const graphId = this.inspectedGraphId();
    if (!graphId) {
      return null;
    }
    for (const node of this.graph.nodes().values()) {
      if (node.type === 'flow_execution' && node.flowId === graphId) {
        return node;
      }
    }
    const snapshot = this.inspectedFlow();
    return snapshot?.flowId === graphId ? snapshot : null;
  });

  public inspectedSubGraphItems = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const graphId = this.inspectedGraphId() || this.inspectedFlow()?.flowId;
    if (!spaceId || !chatId || !graphId) {
      return [];
    }
    return this.graph.getProjectionItems({ spaceId, chatId, projectionId: graphId });
  });

  public inspectedFileChanges = computed<InspectedFileChange[]>(() => {
    const lookup: CandidateDiffLookup = (candId, baseBranch) =>
      this.workbench.getCachedCandidateDiff(candId, baseBranch);
    const subItems = this.inspectedSubGraphItems();
    const flow = this.inspectedLiveFlowItem() || this.inspectedFlow();
    const combined =
      subItems.length > 0
        ? flow && !subItems.some((i) => i.id === flow.id)
          ? [flow, ...subItems]
          : subItems
        : flow
          ? [flow]
          : [];
    return combined.length > 0 ? extractInspectedFileChanges(combined, lookup) : [];
  });

  public appendSystemLog(level: string, message: string): void {
    this.systemLogs.update((logs) => [
      ...logs,
      {
        id: crypto.randomUUID(),
        timestamp: Date.now(),
        level,
        message,
      },
    ]);
  }

  public manualClearLogs(): void {
    this.systemLogs.set([]);
  }

  public processTelemetry(event: TelemetryEvent): void {
    if (event.channel === 'manager') {
      this.appendSystemLog('INFO', event.message || event.summary || event.eventType);

      if (event.payload?.type === 'flow') {
        const payload = event.payload;
        if (event.eventType === 'flow_start') {
          this.flowStates.update((map) => {
            const newMap = new Map(map);
            newMap.set(payload.flowId, {
              flowId: payload.flowId,
              taskId: payload.taskId,
              agentCount: payload.agentCount,
              completedCount: 0,
              status: 'running',
              agents: new Map<string, FlowAgentState>(),
            });
            return newMap;
          });
        } else if (event.eventType === 'flow_complete') {
          this.flowStates.update((map) => {
            const newMap = new Map(map);
            const flow = newMap.get(payload.flowId);
            if (flow) {
              newMap.set(payload.flowId, { ...flow, status: 'completed' });
            }
            return newMap;
          });
        }
        return;
      }
    }

    if (event.payload?.type === 'agent') {
      const payload = event.payload;

      this.flowStates.update((map) => {
        const newMap = new Map(map);
        const flow = newMap.get(payload.flowId);
        if (!flow) return newMap;

        const agents = new Map(flow.agents);
        const existingAgent = agents.get(payload.agentId);

        const agent: FlowAgentState = existingAgent || {
          agentId: payload.agentId,
          agentIndex: payload.agentIndex,
          instruction: payload.instruction,
          status: 'running',
          attempt: 1,
          trace: '',
          passed: false,
          timeline: [],
        };

        const timelineEntry: TimelineEntry = {
          id: event.id || crypto.randomUUID(),
          timestamp: Date.now(),
          message: event.message || event.eventType,
          isError: event.eventType.includes('error') || event.eventType.includes('failed'),
        };

        if (event.eventType === 'agent_status' || event.eventType === 'flow_status') {
          agent.status = event.message || 'running';
        } else if (event.eventType === 'agent_complete' || event.eventType === 'flow_complete') {
          agent.status = payload.passed ? 'completed' : 'failed';
          agent.passed = payload.passed;
          agent.trace = payload.trace;
        } else if (event.eventType === 'agent_error' || event.eventType === 'flow_error') {
          agent.status = event.message || 'verification failed';
          agent.passed = false;
          agent.trace = payload.trace;
        }

        agent.timeline = [...agent.timeline, timelineEntry];
        agents.set(payload.agentId, agent);
        newMap.set(payload.flowId, { ...flow, agents });

        return newMap;
      });
    }
  }

  public inspectFlow(item: FlowExecutionChatItem): void {
    this.inspectedFlow.set(item);
    this.inspectedGraphId.set(item.flowId);
  }

  public resetTurn(): void {
    if (!this.retainLogs()) {
      this.systemLogs.set([]);
    }
  }

  public clearSession(): void {
    this.flowStates.set(new Map<string, FlowState>());
    this.systemLogs.set([]);
    this.inspectedFlow.set(null);
    this.inspectedGraphId.set(null);
  }
}