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
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
  TelemetryEvent,
  WorkPackage,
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

export type FlowExecutionMode = 'direct' | 'collaborative' | 'competitive';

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

export function parseGateCandidateIds(metadata?: Record<string, string> | null): string[] {
  const raw = metadata?.['candidate_ids']?.trim();
  if (!raw) {
    return [];
  }
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(',')) {
    const norm = normalizeCandidateId(part);
    if (norm && !seen.has(norm)) {
      seen.add(norm);
      out.push(norm);
    }
  }
  return out;
}

function isGateSystemNode(node: ChatItem): boolean {
  if (node.type !== 'system') {
    return false;
  }
  const gateKind = node.metadata?.['gate_kind'];
  if (gateKind === 'candidate_review' || gateKind === 'strategy') {
    return true;
  }
  if (parseGateCandidateIds(node.metadata).length > 0) {
    return true;
  }
  return (
    node.content.includes('Awaiting manual review') ||
    node.content.includes('Awaiting delegation strategy') ||
    node.content.startsWith('Strategy selected:')
  );
}

function resolveSystemGateCandidateIds(node: ChatItem, contextItems: ChatItem[]): string[] {
  const explicit = parseGateCandidateIds(node.metadata);
  if (explicit.length > 0) {
    return explicit;
  }

  const flowId = node.metadata?.['flow_id']?.trim();
  const seen = new Set<string>();
  const add = (raw?: string) => {
    if (!raw) return;
    const norm = normalizeCandidateId(raw);
    if (norm && !seen.has(norm)) {
      seen.add(norm);
    }
  };

  // Walk parent_id -> join node (parent_0..N) -> candidate_resolution leaves when present in contextItems
  const byId = new Map<string, ChatItem>(contextItems.map((it) => [it.id, it]));
  const parentId = node.edges?.['parent_id'];
  const parentNode = parentId ? byId.get(parentId) : undefined;
  if (parentNode) {
    const parentExplicit = parseGateCandidateIds(parentNode.metadata);
    for (const id of parentExplicit) {
      add(id);
    }
    if (parentNode.edges) {
      for (const [edgeKey, targetId] of Object.entries(parentNode.edges)) {
        if (!edgeKey.startsWith('parent')) continue;
        const leaf = byId.get(targetId);
        if (leaf && 'candidateId' in leaf && leaf.candidateId) {
          add(leaf.candidateId);
        }
      }
    }
    if (seen.size > 0) {
      return Array.from(seen);
    }
  }

  for (const item of contextItems) {
    if (item.type === 'flow_execution' && (!flowId || item.flowId === flowId)) {
      for (const agent of item.agents) {
        add(agent.candidateId);
      }
    } else if (!flowId && item.type === 'candidate_resolution' && item.candidateId) {
      add(item.candidateId);
    }
  }

  return Array.from(seen);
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
      [node, ...contextItems.filter((item) => item.type === 'candidate_resolution')],
      getCachedDiff
    ).filter((change) =>
      node.type === 'file_delta'
        ? change.path === node.path
        : change.candidateId === normalizeCandidateId(node.candidateId)
    );
  }

  if (node.type === 'candidate_resolution') {
    const targetCand = normalizeCandidateId(node.candidateId || '');
    const matching = contextItems.filter(
      (item) =>
        (item.type === 'candidate_resolution' &&
          normalizeCandidateId(item.candidateId) === targetCand) ||
        (item.type === 'candidate_proposal' &&
          normalizeCandidateId(item.candidateId) === targetCand) ||
        (item.type === 'flow_execution' &&
          item.agents.some(
            (agent) => agent.candidateId && normalizeCandidateId(agent.candidateId) === targetCand
          ))
    );
    const changes = extractInspectedFileChanges([node, ...matching], getCachedDiff);
    return targetCand ? changes.filter((change) => change.candidateId === targetCand) : changes;
  }

  if (node.type === 'system' && isGateSystemNode(node)) {
    const gateCandidateIds = resolveSystemGateCandidateIds(node, contextItems);
    if (gateCandidateIds.length === 0) {
      return [];
    }
    const targetSet = new Set(gateCandidateIds);
    const allChanges = extractInspectedFileChanges(contextItems, getCachedDiff);
    const matched = allChanges.filter(
      (change) => Boolean(change.candidateId && targetSet.has(change.candidateId))
    );
    if (matched.length > 0 || !getCachedDiff) {
      return matched;
    }

    const metaMap = buildCandidateMetaMap(contextItems);
    const fallbackOut: InspectedFileChange[] = [];
    for (const candId of gateCandidateIds) {
      const agg = metaMap.get(candId);
      const cached = getCachedDiff(candId, agg?.baseRef);
      if (cached && cached.length > 0) {
        const resStatus = agg?.resolutionStatus || 'pending';
        const targetRef =
          agg?.targetRef ||
          (resStatus === 'rejected' || resStatus === 'superseded'
            ? `proposal-${candId}`
            : `candidate/${candId}`);
        for (const rec of cached) {
          fallbackOut.push({
            ...rec,
            candidateId: candId,
            agentId: agg?.agentId,
            passed: agg?.passed,
            verificationStatus: agg?.verificationStatus,
            resolutionStatus: resStatus,
            accepted: agg?.accepted,
            baseRef: agg?.baseRef,
            targetRef,
            traceSummary: agg?.traceSummary,
            hydrated: true,
          });
        }
      }
    }
    return fallbackOut;
  }

  if (node.type === 'flow_execution') {
    const scopedNode: FlowExecutionChatItem =
      selectedAgentId && node.agents.some((agent) => agent.agentId === selectedAgentId)
        ? { ...node, agents: node.agents.filter((agent) => agent.agentId === selectedAgentId) }
        : node;

    const agentIds = new Set(scopedNode.agents.map((agent) => agent.agentId));
    const candIds = new Set(
      scopedNode.agents
        .map((agent) => (agent.candidateId ? normalizeCandidateId(agent.candidateId) : ''))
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

/**
 * Extracts file changes scoped to a specific Epic WorkPackage inside an Epic subgraph.
 */
export function extractWorkPackageFileChanges(
  pkg: WorkPackage | null,
  contextItems: ChatItem[],
  getCachedDiff?: CandidateDiffLookup
): InspectedFileChange[] {
  if (!pkg) {
    return [];
  }
  const targetCand = pkg.candidateId ? normalizeCandidateId(pkg.candidateId) : '';
  const allChanges = extractInspectedFileChanges(contextItems, getCachedDiff);
  return allChanges.filter((change) => {
    if (targetCand && change.candidateId === targetCand) {
      return true;
    }
    if (change.agentId === pkg.id) {
      return true;
    }
    return false;
  });
}

export function buildPlannedFlowStageNodes(
  previewContext: PreviewContext | null,
  stagePlan: FlowStagePlanConfig | null,
  runningFlow?: FlowExecutionChatItem | null,
  executionMode?: FlowExecutionMode
): PlannedFlowStageNode[] {
  if (!previewContext) {
    return [];
  }

  const retainedPaths = stagePlan
    ? stagePlan.retainedFilePaths
    : previewContext.fileContexts
        .filter((fileItem) => fileItem.level === 'injected')
        .map((fileItem) => fileItem.path);
  const retainedSet = new Set(retainedPaths);
  const retainedTokenCount = previewContext.fileContexts
    .filter((fileItem) => retainedSet.has(fileItem.path))
    .reduce((sum, fileItem) => sum + (fileItem.tokenCount || 0), 0);

  const branchEntries: Array<{ agentId: string; instruction: string }> = [];
  if (stagePlan && Object.keys(stagePlan.branchInstructions).length > 0) {
    for (const [agentId, instruction] of Object.entries(stagePlan.branchInstructions)) {
      branchEntries.push({ agentId, instruction });
    }
  } else if (runningFlow && runningFlow.agents.length > 0) {
    for (const agent of runningFlow.agents) {
      branchEntries.push({ agentId: agent.agentId, instruction: agent.instruction });
    }
  } else {
    branchEntries.push({
      agentId: 'agent-1',
      instruction: previewContext.recentHistory[0] || '',
    });
  }

  const effectiveMode: FlowExecutionMode =
    branchEntries.length <= 1
      ? 'direct'
      : executionMode === 'collaborative'
        ? 'collaborative'
        : 'competitive';

  const nodes: PlannedFlowStageNode[] = branchEntries.map((entry, idx) => ({
    id: `branch-${entry.agentId}`,
    kind: 'branch',
    title:
      effectiveMode === 'direct'
        ? `Worker Draft (${entry.agentId})`
        : `Worker Branch ${idx + 1} (${entry.agentId})`,
    subtitle: summarizeTraceOrInstruction(undefined, entry.instruction) || 'Isolated sandbox branch',
    badge: `${retainedPaths.length} file(s)`,
    agentId: entry.agentId,
    instruction: entry.instruction,
    fileCount: retainedPaths.length,
    tokenCount: retainedTokenCount,
  }));

  const fanInPreset = stagePlan?.fanInPreset ?? 'ask_at_gate';

  if (effectiveMode === 'collaborative') {
    nodes.push({
      id: 'stage-fan-in',
      kind: 'fan_in',
      title: 'Mechanical Branch Assembly',
      subtitle: 'Combine disjoint worker files onto one candidate branch (0 synthesis tokens)',
      badge: 'collaborative',
    });
  } else if (effectiveMode === 'competitive') {
    const fanInLabel =
      fanInPreset === 'refine'
        ? 'Auto-Synthesize (Refine)'
        : fanInPreset === 'review'
          ? 'Assisted Review'
          : fanInPreset === 'manual'
            ? 'Manual Roster Review'
            : 'Pause at Strategy Gate';

    nodes.push({
      id: 'stage-fan-in',
      kind: 'fan_in',
      title: 'Diamond Fan-In & Verification',
      subtitle: fanInLabel,
      badge: fanInPreset,
    });

    if (fanInPreset === 'refine') {
      nodes.push({
        id: 'stage-synthesis',
        kind: 'synthesis',
        title: 'Synthesis Merge Worker',
        subtitle: stagePlan?.autoAccept
          ? 'Combine strongest patterns & auto-merge if verified'
          : 'Combine strongest patterns & pause for review',
        badge: stagePlan?.autoAccept ? 'auto-accept' : 'review',
      });
    }
  }

  const challengePreset = stagePlan?.challengePreset ?? 'off';
  if (challengePreset !== 'off') {
    nodes.push({
      id: 'stage-adversarial',
      kind: 'adversarial_audit',
      title: 'Blindfolded Adversarial Audit',
      subtitle:
        challengePreset === 'auto'
          ? 'Runs automatically against public API surface before sign-off'
          : effectiveMode === 'competitive'
            ? 'Available on-demand at strategy gate'
            : 'Available on-demand before sign-off',
      badge: stagePlan?.challengeRetention || challengePreset,
    });
  }

  nodes.push({
    id: 'stage-merge',
    kind: 'merge',
    title: 'Base Branch Resolution',
    subtitle:
      effectiveMode === 'competitive' && fanInPreset === 'refine' && stagePlan?.autoAccept
        ? 'Auto-merge verified synthesis onto active branch'
        : 'Review diff & approve before updating active branch',
  });

  return nodes;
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
  public inspectedParentGraphId = signal<string | null>(null);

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
        ? flow && !subItems.some((item) => item.id === flow.id)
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
        const existingFlow = newMap.get(payload.flowId) ?? {
          flowId: payload.flowId,
          taskId: this.workspace.activeChatId() || '',
          agentCount: Math.max(1, payload.agentIndex || 1),
          completedCount: 0,
          status: 'running' as const,
          agents: new Map<string, FlowAgentState>(),
        };

        const agents = new Map(existingFlow.agents);
        const previousAgent = agents.get(payload.agentId);

        let nextStatus = previousAgent?.status ?? 'running';
        let nextPassed = previousAgent?.passed ?? false;
        let nextTrace = previousAgent?.trace ?? '';

        if (event.eventType === 'agent_status' || event.eventType === 'flow_status') {
          nextStatus = event.message || 'running';
        } else if (event.eventType === 'agent_complete' || event.eventType === 'flow_complete') {
          nextStatus = payload.passed ? 'completed' : 'failed';
          nextPassed = payload.passed;
          nextTrace = payload.trace;
        } else if (event.eventType === 'agent_error' || event.eventType === 'flow_error') {
          nextStatus = event.message || 'verification failed';
          nextPassed = false;
          nextTrace = payload.trace;
        }

        const timelineEntry: TimelineEntry = {
          id: event.id || crypto.randomUUID(),
          timestamp: Date.now(),
          message: event.message || event.eventType,
          isError: event.eventType.includes('error') || event.eventType.includes('failed'),
        };

        const updatedAgent: FlowAgentState = {
          agentId: payload.agentId,
          agentIndex: payload.agentIndex || previousAgent?.agentIndex || agents.size + 1,
          instruction: payload.instruction || previousAgent?.instruction || '',
          status: nextStatus,
          attempt: payload.attempt > 0 ? payload.attempt : (previousAgent?.attempt ?? 1),
          trace: nextTrace,
          passed: nextPassed,
          timeline: [...(previousAgent?.timeline ?? []), timelineEntry],
        };

        agents.set(payload.agentId, updatedAgent);

        let completedCount = 0;
        for (const candidateAgent of agents.values()) {
          if (candidateAgent.status === 'completed' || candidateAgent.status === 'failed') {
            completedCount++;
          }
        }

        newMap.set(payload.flowId, {
          ...existingFlow,
          agentCount: Math.max(existingFlow.agentCount, agents.size),
          completedCount,
          agents,
        });

        return newMap;
      });
    }
  }

  public inspectFlow(item: FlowExecutionChatItem): void {
    this.inspectedParentGraphId.set(null);
    this.inspectedFlow.set(item);
    this.inspectedGraphId.set(item.flowId);
  }

  public drillIntoSubGraph(subFlowId: string): void {
    const trimmed = subFlowId.trim();
    if (!trimmed) {
      return;
    }
    const currentGraphId = this.inspectedGraphId();
    if (currentGraphId && currentGraphId !== trimmed && !this.inspectedParentGraphId()) {
      this.inspectedParentGraphId.set(currentGraphId);
    }
    this.inspectedGraphId.set(trimmed);
  }

  public returnToParentGraph(): void {
    const parentGraphId = this.inspectedParentGraphId();
    if (!parentGraphId) {
      return;
    }
    this.inspectedGraphId.set(parentGraphId);
    this.inspectedParentGraphId.set(null);
  }

  public closeInspection(): void {
    this.inspectedFlow.set(null);
    this.inspectedGraphId.set(null);
    this.inspectedParentGraphId.set(null);
  }

  public resetTurn(): void {
    if (!this.retainLogs()) {
      this.systemLogs.set([]);
    }
  }

  public clearSession(): void {
    this.flowStates.set(new Map<string, FlowState>());
    this.systemLogs.set([]);
    this.closeInspection();
  }
}