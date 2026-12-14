import {
  CandidateResolutionChatItem,
  ChatItem,
  FlowChallengePreset,
  FlowExecutionChatItem,
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
} from '@org/llm-domain-chat';
import {
  FileChangeSummary,
  normalizeCandidateId,
  parseGateCandidateIds,
} from '@org/llm-domain-workbench';
import { DagEdge, DagNodeInput } from '@org/core-ui-graph';
import {
  CandidateNodeBadgeView,
  FLOW_NODE_HEIGHT,
  FLOW_NODE_WIDTH,
  FlowBranchStatus,
  FlowBranchSummary,
  FlowCanvasPayload,
  FlowGateSystemKind,
  FlowLiveStageSnapshot,
  FlowNodeSemanticKind,
  LayoutNode,
  PlannedBranchSeed,
} from './flow-graph.models';

const ROLE_PREFIX_REGEX = /^\[([^\]]+)\]\s*(.*)$/s;
const CATALYST_PREFIX = '[catalyst] ';

export function isFlowGateSystemItem(item: ChatItem): FlowGateSystemKind | null {
  if (item.type !== 'system') {
    return null;
  }
  const gateKind = item.metadata?.['gate_kind'];
  if (gateKind === 'candidate_review' || item.content.includes('Awaiting manual review')) {
    return 'review';
  }
  if (
    gateKind === 'strategy' ||
    item.content.includes('Awaiting delegation strategy') ||
    item.content.startsWith('Strategy selected:')
  ) {
    return 'strategy';
  }
  if (item.content.includes('Generated ') || item.content.includes('ready')) {
    return 'join';
  }
  return null;
}

export function isTerminalCandidateResolutionItem(item: ChatItem): boolean {
  if (item.type !== 'candidate_resolution') {
    return false;
  }
  const resStatus =
    item.resolutionStatus ||
    (item.verificationStatus ? 'pending' : item.accepted ? 'accepted' : 'rejected');
  return resStatus !== 'pending';
}

export function classifyFlowNodeSemanticKind(
  item: ChatItem,
  allNodes: ReadonlyArray<ChatItem> = []
): FlowNodeSemanticKind {
  if (item.type === 'system') {
    const gk = isFlowGateSystemItem(item);
    if (gk === 'review' || gk === 'strategy') {
      return 'gate';
    }
    return 'fan_in';
  }

  const agentId = (item.metadata?.['agent_id'] || '').trim().toLowerCase();

  if (item.type === 'candidate_resolution') {
    if (isTerminalCandidateResolutionItem(item)) {
      return item.accepted || item.resolutionStatus === 'accepted'
        ? 'resolution'
        : 'outcome_warn';
    }
    const badges = buildCandidateNodeBadges(item, allNodes);
    if (badges?.resolutionLabel === 'MERGED') {
      return 'resolution';
    }
    if (item.verificationStatus === 'verify_failed' || item.passed === false) {
      return 'outcome_warn';
    }
    return 'outcome_ok';
  }

  if (
    agentId === 'challenger' ||
    agentId.includes('adversarial') ||
    agentId.includes('challenge')
  ) {
    return 'audit';
  }
  if (agentId === 'synthesis' || agentId === 'collaborative' || agentId === 'manual_merge') {
    return 'synthesis';
  }
  if (agentId && agentId !== 'manager') {
    return 'worker';
  }
  return 'root';
}

function formatAgentLiveCaption(status: string, attempt: number): string {
  const clean = (status || 'running').split('_').join(' ').trim();
  if (attempt > 1 && !clean.toLowerCase().includes('attempt')) {
    return `Attempt ${attempt} · ${clean}`;
  }
  return clean;
}

function isAgentStatusActive(status: string): boolean {
  const lower = (status || '').trim().toLowerCase();
  return lower !== '' && lower !== 'completed' && lower !== 'failed';
}

/**
 * Identifies which canvas nodes are actively executing right now (the "execution frontier")
 * and attaches concise live status captions without touching any templates.
 */
export function resolveFlowExecutionFrontier(params: {
  nodes: ReadonlyArray<LayoutNode>;
  liveStage?: FlowLiveStageSnapshot | null;
  actionRequiredNodeIds?: ReadonlySet<string>;
  isBlueprintReview?: boolean;
}): {
  activeNodeIds: ReadonlySet<string>;
  nodeLiveCaptions: ReadonlyMap<string, string>;
} {
  const activeIds = new Set<string>();
  const captions = new Map<string, string>();
  const { nodes, liveStage, actionRequiredNodeIds, isBlueprintReview } = params;

  if (
    !liveStage ||
    !liveStage.isRunning ||
    isBlueprintReview ||
    (actionRequiredNodeIds && actionRequiredNodeIds.size > 0) ||
    nodes.length === 0
  ) {
    return { activeNodeIds: activeIds, nodeLiveCaptions: captions };
  }

  // 1. Check per-agent live telemetry (worker branches or synthesis worker)
  for (const [agentId, agentSnap] of liveStage.agents.entries()) {
    if (!isAgentStatusActive(agentSnap.status)) {
      continue;
    }

    const liveForAgent = nodes.filter(
      (n) => !n.isPlanned && n.data?.metadata?.['agent_id'] === agentId
    );
    const hasOutcomeAlready = liveForAgent.some(
      (n) => n.data?.type === 'candidate_resolution'
    );
    if (hasOutcomeAlready && agentId !== 'synthesis') {
      continue;
    }

    const caption = formatAgentLiveCaption(agentSnap.status, agentSnap.attempt);
    if (liveForAgent.length > 0) {
      const deepest = liveForAgent.reduce((best, cur) => (cur.y >= best.y ? cur : best));
      activeIds.add(deepest.id);
      captions.set(deepest.id, caption);
      continue;
    }

    if (agentId === 'synthesis') {
      const plannedSynth = nodes.find(
        (n) => n.isPlanned && n.planned?.kind === 'synthesis'
      );
      if (plannedSynth) {
        activeIds.add(plannedSynth.id);
        captions.set(plannedSynth.id, caption);
      }
      continue;
    }

    const plannedBranch = nodes.find(
      (n) => n.isPlanned && n.planned?.kind === 'branch' && n.planned.agentId === agentId
    );
    if (plannedBranch) {
      activeIds.add(plannedBranch.id);
      captions.set(plannedBranch.id, caption);
    }
  }

  if (activeIds.size > 0) {
    return { activeNodeIds: activeIds, nodeLiveCaptions: captions };
  }

  // 2. Post-worker / inter-stage headline routing (Synthesis, Adversarial Audit, Mechanical Merge, Assisted Review)
  const headline = (liveStage.stageHeadline || '').trim();
  const lowerHeadline = headline.toLowerCase();

  if (lowerHeadline.includes('adversarial') || lowerHeadline.includes('challenge')) {
    const plannedAudit = nodes.find(
      (n) => n.isPlanned && n.planned?.kind === 'adversarial_audit'
    );
    if (plannedAudit) {
      activeIds.add(plannedAudit.id);
      captions.set(plannedAudit.id, headline);
      return { activeNodeIds: activeIds, nodeLiveCaptions: captions };
    }
  }

  if (
    lowerHeadline.includes('synthesiz') ||
    lowerHeadline.includes('merg') ||
    lowerHeadline.includes('assembl')
  ) {
    const liveSynth = nodes
      .filter((n) => !n.isPlanned && n.data?.metadata?.['agent_id'] === 'synthesis')
      .reduce<LayoutNode | null>((best, cur) => (!best || cur.y >= best.y ? cur : best), null);
    if (liveSynth) {
      activeIds.add(liveSynth.id);
      captions.set(liveSynth.id, headline);
      return { activeNodeIds: activeIds, nodeLiveCaptions: captions };
    }

    const plannedSynthOrMerge =
      nodes.find((n) => n.isPlanned && n.planned?.kind === 'synthesis') ??
      nodes.find((n) => n.isPlanned && n.planned?.kind === 'merge');
    if (plannedSynthOrMerge) {
      activeIds.add(plannedSynthOrMerge.id);
      captions.set(plannedSynthOrMerge.id, headline);
      return { activeNodeIds: activeIds, nodeLiveCaptions: captions };
    }
  }

  // 3. Fallback: highlight planned branches if flow just launched before first agent telemetry arrives,
  // otherwise highlight the deepest non-terminal live node.
  const plannedBranches = nodes.filter(
    (n) => n.isPlanned && n.planned?.kind === 'branch'
  );
  if (plannedBranches.length > 0) {
    for (const pb of plannedBranches) {
      activeIds.add(pb.id);
      captions.set(pb.id, headline || 'Initializing branch...');
    }
    return { activeNodeIds: activeIds, nodeLiveCaptions: captions };
  }

  const nonTerminalLive = nodes.filter(
    (n) =>
      !n.isPlanned &&
      n.data &&
      !isTerminalCandidateResolutionItem(n.data)
  );
  if (nonTerminalLive.length > 0) {
    const maxY = Math.max(...nonTerminalLive.map((n) => n.y));
    for (const leaf of nonTerminalLive.filter((n) => n.y === maxY)) {
      activeIds.add(leaf.id);
      if (headline) {
        captions.set(leaf.id, headline);
      }
    }
  }

  return { activeNodeIds: activeIds, nodeLiveCaptions: captions };
}

export function styleFlowDagEdges(
  edges: ReadonlyArray<DagEdge>,
  nodes: ReadonlyArray<LayoutNode>,
  activeNodeIds: ReadonlySet<string>
): DagEdge[] {
  if (edges.length === 0) {
    return [];
  }
  const allLiveItems = nodes
    .map((n) => n.data)
    .filter((d): d is ChatItem => Boolean(d));
  const mergedNodeIds = new Set<string>();
  for (const n of nodes) {
    if (n.data && classifyFlowNodeSemanticKind(n.data, allLiveItems) === 'resolution') {
      mergedNodeIds.add(n.id);
    }
  }

  return edges.map((edge) => {
    if (activeNodeIds.has(edge.targetId)) {
      return {
        ...edge,
        stroke: '#38bdf8',
        strokeWidth: 2.5,
      };
    }
    if (mergedNodeIds.has(edge.targetId) && !edge.dashed) {
      return {
        ...edge,
        stroke: '#34d399',
        strokeWidth: 2.25,
      };
    }
    return edge;
  });
}

export function resolveFlowNodesWithMainResolutions(params: {
  targetFlowId: string;
  localNodes: ChatItem[];
  cache: ReadonlyMap<string, ChatItem>;
  flowItem: FlowExecutionChatItem | null;
}): ChatItem[] {
  const { targetFlowId, localNodes, cache, flowItem } = params;
  const localIdSet = new Set<string>(localNodes.map((n) => n.id));
  const flowNodesMap = new Map<string, ChatItem>(localNodes.map((n) => [n.id, n]));

  for (const node of cache.values()) {
    if (node.tombstoned || node.type === 'flow_execution') continue;
    if (node.type === 'system' && node.metadata?.['flow_id'] === targetFlowId) {
      flowNodesMap.set(node.id, node);
    }
  }

  let added = true;
  while (added) {
    added = false;

    for (const node of Array.from(flowNodesMap.values())) {
      const edges = node.edges || {};
      for (const k of Object.keys(edges)) {
        if (k.startsWith('parent')) {
          const parentId = edges[k];
          if (!flowNodesMap.has(parentId)) {
            const parentNode = cache.get(parentId);
            if (parentNode && !parentNode.tombstoned && parentNode.type !== 'flow_execution') {
              flowNodesMap.set(parentId, parentNode);
              added = true;
            }
          }
        }
      }
    }

    for (const node of cache.values()) {
      if (node.tombstoned || node.type === 'flow_execution' || flowNodesMap.has(node.id)) {
        continue;
      }
      const edges = node.edges || {};
      const pointsToFlowSubgraphOrGate = Object.keys(edges).some((k) => {
        if (!k.startsWith('parent')) return false;
        const pid = edges[k];
        if (localIdSet.has(pid)) return true;
        const parentInGraph = flowNodesMap.get(pid);
        return Boolean(
          parentInGraph &&
            parentInGraph.type === 'system' &&
            (parentInGraph.metadata?.['flow_id'] === targetFlowId ||
              isFlowGateSystemItem(parentInGraph) !== null)
        );
      });
      if (pointsToFlowSubgraphOrGate) {
        flowNodesMap.set(node.id, node);
        added = true;
      }
    }
  }

  const flowCandidateIds = new Set<string>();
  const registerCand = (raw?: string) => {
    if (!raw) return;
    const norm = normalizeCandidateId(raw);
    if (norm) {
      flowCandidateIds.add(norm);
    }
  };

  for (const ag of flowItem?.agents ?? []) {
    registerCand(ag.candidateId);
  }
  for (const node of flowNodesMap.values()) {
    if (node.type === 'candidate_resolution') {
      registerCand(node.candidateId);
    } else if (node.type === 'system') {
      for (const id of parseGateCandidateIds(node.metadata)) {
        registerCand(id);
      }
    }
  }

  for (const node of cache.values()) {
    if (
      node.tombstoned ||
      flowNodesMap.has(node.id) ||
      node.type !== 'candidate_resolution' ||
      !isTerminalCandidateResolutionItem(node)
    ) {
      continue;
    }
    const normCand = normalizeCandidateId(node.candidateId || '');
    if (!normCand) {
      continue;
    }
    if (
      flowCandidateIds.has(normCand) ||
      (targetFlowId && normCand.includes(targetFlowId))
    ) {
      flowNodesMap.set(node.id, node);
    }
  }

  return Array.from(flowNodesMap.values());
}

export function resolveNodeParentIdsInFlow(
  node: ChatItem,
  liveMap: ReadonlyMap<string, ChatItem>
): string[] {
  const edges = node.edges || {};
  const explicit = Object.keys(edges)
    .filter((k) => k.startsWith('parent'))
    .map((k) => edges[k])
    .filter((pid) => liveMap.has(pid));

  if (
    explicit.length > 0 ||
    node.type !== 'candidate_resolution' ||
    !isTerminalCandidateResolutionItem(node)
  ) {
    return explicit;
  }

  const allLive = Array.from(liveMap.values());
  const reviewGates = allLive.filter((n) => n.id !== node.id && isFlowGateSystemItem(n) === 'review');
  if (reviewGates.length > 0) {
    return [reviewGates[reviewGates.length - 1].id];
  }

  const normCand = normalizeCandidateId(node.candidateId || '');
  if (normCand) {
    const matchingOutcomes = allLive.filter(
      (n): n is CandidateResolutionChatItem =>
        n.id !== node.id &&
        n.type === 'candidate_resolution' &&
        !isTerminalCandidateResolutionItem(n) &&
        normalizeCandidateId(n.candidateId || '') === normCand
    );
    if (matchingOutcomes.length > 0) {
      return [matchingOutcomes[matchingOutcomes.length - 1].id];
    }
  }

  const strategyOrJoin = allLive.filter((n) => n.id !== node.id && isFlowGateSystemItem(n) !== null);
  if (strategyOrJoin.length > 0) {
    return [strategyOrJoin[strategyOrJoin.length - 1].id];
  }

  return [];
}

export function buildCandidateNodeBadges(
  item: ChatItem,
  allNodes: ReadonlyArray<ChatItem>
): CandidateNodeBadgeView | null {
  if (item.type !== 'candidate_resolution') {
    return null;
  }
  const res = item as CandidateResolutionChatItem;
  const normCand = normalizeCandidateId(res.candidateId || '');

  const siblings = normCand
    ? allNodes.filter(
        (other): other is CandidateResolutionChatItem =>
          other.id !== res.id &&
          other.type === 'candidate_resolution' &&
          normalizeCandidateId(other.candidateId || '') === normCand
      )
    : [];

  const terminalSibling = siblings.find((s) => isTerminalCandidateResolutionItem(s));

  let files: FileChangeSummary[] = res.files ?? [];
  if (files.length === 0) {
    const withFiles = siblings.find((s) => (s.files?.length ?? 0) > 0);
    if (withFiles?.files) {
      files = withFiles.files;
    }
  }

  const additions = files.reduce((sum, f) => sum + (f.additions || 0), 0);
  const deletions = files.reduce((sum, f) => sum + (f.deletions || 0), 0);

  const effectiveVerStatus =
    res.verificationStatus ||
    siblings.find((s) => Boolean(s.verificationStatus))?.verificationStatus ||
    '';
  const effectivePassed =
    res.verificationStatus || res.passed !== undefined
      ? res.passed
      : siblings.find((s) => s.passed !== undefined)?.passed;

  let verificationLabel = '';
  let verificationClass = '';
  if (effectiveVerStatus === 'no_changes') {
    verificationLabel = 'NO CHANGES';
    verificationClass = 'bg-gray-100 text-gray-700 border-gray-200';
  } else if (
    effectiveVerStatus === 'verified' ||
    (effectiveVerStatus !== 'verify_failed' && effectivePassed)
  ) {
    verificationLabel = 'VERIFIED';
    verificationClass = 'bg-emerald-50 text-emerald-800 border-emerald-200';
  } else if (effectiveVerStatus === 'verify_failed' || effectivePassed === false) {
    verificationLabel = 'VERIFY FAILED';
    verificationClass = 'bg-amber-50 text-amber-800 border-amber-200';
  }

  let resStatus =
    res.resolutionStatus ||
    (res.verificationStatus ? 'pending' : res.accepted ? 'accepted' : 'rejected');
  let accepted = res.accepted;

  if (resStatus === 'pending' && terminalSibling) {
    resStatus =
      terminalSibling.resolutionStatus ||
      (terminalSibling.accepted ? 'accepted' : 'rejected');
    accepted = terminalSibling.accepted;
  }

  let resolutionLabel = 'PENDING REVIEW';
  let resolutionClass = 'bg-slate-100 text-slate-700 border-slate-200';
  if (resStatus === 'accepted' || accepted) {
    resolutionLabel = 'MERGED';
    resolutionClass = 'bg-emerald-100 text-emerald-900 border-emerald-300';
  } else if (resStatus === 'rejected') {
    resolutionLabel = 'REJECTED';
    resolutionClass = 'bg-red-50 text-red-700 border-red-200';
  } else if (resStatus === 'superseded') {
    resolutionLabel = 'SUPERSEDED';
    resolutionClass = 'bg-gray-100 text-gray-600 border-gray-200';
  }

  return {
    verificationLabel,
    verificationClass,
    resolutionLabel,
    resolutionClass,
    fileCount: files.length,
    additions,
    deletions,
  };
}

export function extractPlannedBranches(
  flowItem: FlowExecutionChatItem | null,
  workerPreview: PreviewContext | null
): PlannedBranchSeed[] {
  if (flowItem?.agents && flowItem.agents.length > 0) {
    return flowItem.agents.map((a, idx) => ({
      agentId: a.agentId || `agent-${idx + 1}`,
      instruction: a.instruction || '',
    }));
  }

  const history = workerPreview?.recentHistory ?? [];
  if (history.length > 0) {
    return history.map((entry, idx) => {
      if (entry.startsWith(CATALYST_PREFIX)) {
        return {
          agentId: `agent-${idx + 1}`,
          instruction: entry.slice(CATALYST_PREFIX.length),
        };
      }
      const match = entry.match(ROLE_PREFIX_REGEX);
      if (match) {
        return { agentId: match[1], instruction: match[2] };
      }
      return { agentId: `agent-${idx + 1}`, instruction: entry };
    });
  }

  if (flowItem) {
    return [{ agentId: 'agent-1', instruction: flowItem.task || flowItem.content || '' }];
  }

  return [];
}

export function createDefaultStagePlanConfig(params: {
  flowItem: FlowExecutionChatItem | null;
  workerPreview: PreviewContext | null;
  supportsChallenge: boolean;
  challengeTrigger?: string;
  challengeRetention?: string;
}): FlowStagePlanConfig {
  const injectedPaths = (params.workerPreview?.fileContexts ?? [])
    .filter((fileItem) => fileItem.level === 'injected')
    .map((fileItem) => fileItem.path);

  const branchInstructions: Record<string, string> = {};
  for (const seed of extractPlannedBranches(params.flowItem, params.workerPreview)) {
    if (seed.agentId && seed.instruction) {
      branchInstructions[seed.agentId] = seed.instruction;
    }
  }

  let challengePreset: FlowChallengePreset = params.supportsChallenge ? 'on_demand' : 'off';
  if (!params.supportsChallenge || params.challengeTrigger === 'off') {
    challengePreset = 'off';
  } else if (params.challengeTrigger === 'auto_before_review') {
    challengePreset = 'auto';
  }

  return {
    fanInPreset: 'ask_at_gate',
    autoAccept: false,
    challengePreset,
    challengeRetention:
      (params.challengeRetention as FlowStagePlanConfig['challengeRetention']) || '',
    retainedFilePaths: injectedPaths,
    branchInstructions,
  };
}

export function buildFlowBranchSummaries(params: {
  layoutNodes: LayoutNode[];
  flowItem: FlowExecutionChatItem | null;
  workerPreview: PreviewContext | null;
  config: FlowStagePlanConfig;
  liveStage?: FlowLiveStageSnapshot | null;
}): FlowBranchSummary[] {
  const { layoutNodes, flowItem, workerPreview, config, liveStage } = params;
  const seeds = extractPlannedBranches(flowItem, workerPreview);
  const byAgent = new Map<string, FlowBranchSummary>();

  const defaultInjectedCount = (workerPreview?.fileContexts ?? []).filter(
    (f) => f.level === 'injected' && config.retainedFilePaths.includes(f.path)
  ).length;

  const acceptedCandIds = new Set<string>();
  for (const ln of layoutNodes) {
    if (
      ln.data?.type === 'candidate_resolution' &&
      (ln.data.accepted || ln.data.resolutionStatus === 'accepted') &&
      ln.data.candidateId
    ) {
      acceptedCandIds.add(normalizeCandidateId(ln.data.candidateId));
    }
  }

  for (const seed of seeds) {
    const plannedNode = layoutNodes.find(
      (n) => n.isPlanned && n.planned?.kind === 'branch' && n.planned.agentId === seed.agentId
    );
    const liveNodes = layoutNodes.filter(
      (n) => !n.isPlanned && n.data?.metadata?.['agent_id'] === seed.agentId
    );

    const deepestLive =
      liveNodes.length > 0
        ? liveNodes.reduce((best, cur) => (cur.y >= best.y ? cur : best))
        : null;

    const liveAgent = liveStage?.agents.get(seed.agentId);
    const agentActivelyRunning =
      Boolean(liveStage?.isRunning && liveAgent && isAgentStatusActive(liveAgent.status));

    let status: FlowBranchStatus =
      agentActivelyRunning ? 'running' : plannedNode ? 'planned' : 'running';
    let fileCount = defaultInjectedCount;
    let liveDetail: string | undefined;
    let attempt: number | undefined;

    if (liveAgent && liveAgent.attempt > 1) {
      attempt = liveAgent.attempt;
    }
    if (agentActivelyRunning && liveAgent) {
      liveDetail = formatAgentLiveCaption(liveAgent.status, liveAgent.attempt);
    }

    const outcomes = liveNodes
      .map((n) => n.data)
      .filter((d): d is Extract<ChatItem, { type: 'candidate_resolution' }> =>
        Boolean(d && d.type === 'candidate_resolution')
      );

    if (outcomes.length > 0) {
      const latest = outcomes[outcomes.length - 1];
      const normLatest = normalizeCandidateId(latest.candidateId || '');
      if (
        latest.accepted ||
        latest.resolutionStatus === 'accepted' ||
        (normLatest && acceptedCandIds.has(normLatest))
      ) {
        status = 'merged';
      } else if (latest.verificationStatus === 'verify_failed' || latest.passed === false) {
        status = 'failed';
      } else if (latest.verificationStatus === 'verified' || latest.passed) {
        status = 'verified';
      }
      if (latest.files?.length) {
        fileCount = latest.files.length;
      }
      liveDetail = undefined;
    } else if (flowItem?.agents) {
      const rec = flowItem.agents.find((a) => a.agentId === seed.agentId);
      if (rec?.candidateId) {
        const normRec = normalizeCandidateId(rec.candidateId);
        status = acceptedCandIds.has(normRec) ? 'merged' : rec.passed ? 'verified' : 'failed';
        fileCount = rec.files?.length ?? fileCount;
        liveDetail = undefined;
      }
    }

    const summary: FlowBranchSummary = {
      agentId: seed.agentId,
      instruction: config.branchInstructions[seed.agentId] ?? seed.instruction,
      status,
      targetNodeId: deepestLive?.id ?? plannedNode?.id ?? null,
      isPlanned: Boolean(plannedNode && !deepestLive),
      fileCount,
    };
    if (liveDetail) summary.liveDetail = liveDetail;
    if (attempt !== undefined) summary.attempt = attempt;
    byAgent.set(seed.agentId, summary);
  }

  for (const ln of layoutNodes) {
    const agentId = ln.data?.metadata?.['agent_id'];
    if (!agentId || byAgent.has(agentId) || agentId === 'manager') continue;

    let status: FlowBranchStatus = 'running';
    let fileCount = 0;
    if (ln.data?.type === 'candidate_resolution') {
      const normCand = normalizeCandidateId(ln.data.candidateId || '');
      if (
        ln.data.accepted ||
        ln.data.resolutionStatus === 'accepted' ||
        (normCand && acceptedCandIds.has(normCand))
      ) {
        status = 'merged';
      } else if (ln.data.verificationStatus === 'verify_failed' || ln.data.passed === false) {
        status = 'failed';
      } else {
        status = 'verified';
      }
      fileCount = ln.data.files?.length ?? 0;
    }

    byAgent.set(agentId, {
      agentId,
      instruction: ln.data?.content || agentId,
      status,
      targetNodeId: ln.id,
      isPlanned: false,
      fileCount,
    });
  }

  return Array.from(byAgent.values());
}

function fanInPresetLabel(
  preset: FlowStagePlanConfig['fanInPreset'],
  isSingleBranch = false
): string {
  switch (preset) {
    case 'merge':
      return 'Mechanical Merge';
    case 'refine':
      return isSingleBranch ? 'Auto-Polish' : 'Auto-Refine';
    case 'review':
      return 'Assisted Review';
    case 'manual':
      return isSingleBranch ? 'Direct Review' : 'Manual Roster';
    default:
      return 'Pause & Ask';
  }
}

export function buildPlannedDagInputs(params: {
  liveNodes: ChatItem[];
  rootAnchorNode: ChatItem | null;
  flowItem: FlowExecutionChatItem | null;
  workerPreview: PreviewContext | null;
  config: FlowStagePlanConfig;
  supportsChallenge: boolean;
  awaitingHumanResolution?: boolean;
}): DagNodeInput<FlowCanvasPayload>[] {
  const {
    liveNodes,
    rootAnchorNode,
    flowItem,
    workerPreview,
    config,
    supportsChallenge,
    awaitingHumanResolution = false,
  } = params;

  const liveMap = new Map<string, ChatItem>(liveNodes.map((n) => [n.id, n]));
  if (rootAnchorNode && !liveMap.has(rootAnchorNode.id)) {
    liveMap.set(rootAnchorNode.id, rootAnchorNode);
  }

  const allLive = Array.from(liveMap.values());
  const inputs: DagNodeInput<FlowCanvasPayload>[] = allLive.map((node) => ({
    id: node.id,
    parentIds: resolveNodeParentIdsInFlow(node, liveMap),
    laneKey: node.metadata?.['agent_id'] || '',
    width: FLOW_NODE_WIDTH,
    height: FLOW_NODE_HEIGHT,
    dashedEdge: false,
    data: { kind: 'live', item: node },
  }));

  const hasFinalBranchResolutionNode = allLive.some((n) =>
    isTerminalCandidateResolutionItem(n)
  );

  const isFlowTerminal =
    hasFinalBranchResolutionNode ||
    flowItem?.status === 'FAILED' ||
    (flowItem?.status === 'COMPLETED' && !awaitingHumanResolution);

  if (isFlowTerminal) {
    return inputs;
  }

  const rootId =
    rootAnchorNode?.id ??
    allLive.find((n) => {
      const edges = n.edges || {};
      return !Object.keys(edges).some((k) => k.startsWith('parent') && liveMap.has(edges[k]));
    })?.id;

  const seeds = extractPlannedBranches(flowItem, workerPreview);
  const isSingleBranch = seeds.length <= 1;
  const injectedFiles = (workerPreview?.fileContexts ?? []).filter(
    (f) => f.level === 'injected'
  );
  const retainedSet = new Set(config.retainedFilePaths);
  const activeFileCount = injectedFiles.filter((f) => retainedSet.has(f.path)).length;
  const activeTokens = injectedFiles.reduce(
    (sum, f) => (retainedSet.has(f.path) ? sum + (f.tokenCount || 0) : sum),
    0
  );

  const childrenByLiveId = new Map<string, string[]>();
  for (const inp of inputs) {
    for (const pid of inp.parentIds ?? []) {
      const list = childrenByLiveId.get(pid) ?? [];
      list.push(inp.id);
      childrenByLiveId.set(pid, list);
    }
  }

  const branchTailIds: string[] = [];
  for (const seed of seeds) {
    const agentLiveNodes = allLive.filter(
      (n) => n.metadata?.['agent_id'] === seed.agentId
    );
    if (agentLiveNodes.length > 0) {
      const leaves = agentLiveNodes.filter(
        (n) =>
          !(childrenByLiveId.get(n.id) ?? []).some((cid) => {
            const child = liveMap.get(cid);
            return child?.metadata?.['agent_id'] === seed.agentId;
          })
      );
      for (const leaf of leaves) {
        branchTailIds.push(leaf.id);
      }
    } else {
      const plannedId = `planned-branch-${seed.agentId}`;
      const effectiveInst =
        config.branchInstructions[seed.agentId] ?? seed.instruction;
      const stage: PlannedFlowStageNode = {
        id: plannedId,
        kind: 'branch',
        title: isSingleBranch ? `Worker: ${seed.agentId}` : `Branch: ${seed.agentId}`,
        subtitle: effectiveInst || 'Planned worker execution',
        badge: 'PLANNED',
        agentId: seed.agentId,
        instruction: effectiveInst,
        fileCount: activeFileCount,
        tokenCount: activeTokens,
      };
      inputs.push({
        id: plannedId,
        parentIds: rootId ? [rootId] : [],
        laneKey: seed.agentId,
        width: FLOW_NODE_WIDTH,
        height: FLOW_NODE_HEIGHT,
        dashedEdge: true,
        data: { kind: 'planned', stage },
      });
      branchTailIds.push(plannedId);
    }
  }

  const liveJoinOrStrategy = allLive.filter((n) => isFlowGateSystemItem(n) !== null);

  let currentTailIds: string[] = [];
  if (liveJoinOrStrategy.length > 0) {
    const lastGate = liveJoinOrStrategy[liveJoinOrStrategy.length - 1];
    currentTailIds = [lastGate.id];
  } else if (branchTailIds.length > 0 && !isSingleBranch) {
    // Single-agent runs go straight to review/resolution (no multi-branch "Fan-In" gate!)
    const fanInId = 'planned-fan-in';
    const presetLbl = fanInPresetLabel(config.fanInPreset, isSingleBranch);
    inputs.push({
      id: fanInId,
      parentIds: branchTailIds,
      width: FLOW_NODE_WIDTH,
      height: FLOW_NODE_HEIGHT,
      dashedEdge: true,
      data: {
        kind: 'planned',
        stage: {
          id: fanInId,
          kind: 'fan_in',
          title: 'Fan-In Strategy Gate',
          subtitle: `Preset: ${presetLbl}`,
          badge: presetLbl.toUpperCase(),
        },
      },
    });
    currentTailIds = [fanInId];
  } else if (branchTailIds.length > 0) {
    currentTailIds = [...branchTailIds];
  }

  const liveSynthNodes = allLive.filter(
    (n) =>
      n.metadata?.['agent_id'] === 'synthesis' ||
      n.metadata?.['agent_id'] === 'collaborative'
  );
  const hasReviewGateAlready = liveJoinOrStrategy.some(
    (n) => isFlowGateSystemItem(n) === 'review'
  );

  if (liveSynthNodes.length > 0) {
    if (!hasReviewGateAlready) {
      currentTailIds = [liveSynthNodes[liveSynthNodes.length - 1].id];
    }
  } else if (
    !hasReviewGateAlready &&
    currentTailIds.length > 0 &&
    config.fanInPreset !== 'manual' &&
    (!isSingleBranch || config.fanInPreset === 'refine')
  ) {
    const synthId = 'planned-synthesis';
    const isMechanicalMerge = config.fanInPreset === 'merge';
    inputs.push({
      id: synthId,
      parentIds: currentTailIds,
      width: FLOW_NODE_WIDTH,
      height: FLOW_NODE_HEIGHT,
      dashedEdge: true,
      data: {
        kind: 'planned',
        stage: {
          id: synthId,
          kind: 'synthesis',
          title: isMechanicalMerge
            ? 'Combine Disjoint Branches'
            : isSingleBranch
              ? 'Refinement Pass'
              : 'Candidate Synthesis',
          subtitle: isMechanicalMerge
            ? 'Zero-token mechanical file assembly across branches'
            : 'Zero-token file adopt + surgical patch merge',
          badge:
            config.fanInPreset === 'refine' || isMechanicalMerge ? 'QUEUED' : 'OPTIONAL',
        },
      },
    });
    currentTailIds = [synthId];
  }

  if (
    !hasReviewGateAlready &&
    supportsChallenge &&
    config.challengePreset !== 'off' &&
    currentTailIds.length > 0
  ) {
    const chalId = 'planned-adversarial-audit';
    const modeBadge = config.challengePreset === 'auto' ? 'AUTO' : 'ON-DEMAND';
    const retNote = config.challengeRetention
      ? ` · ${config.challengeRetention.replace(/_/g, ' ')}`
      : '';
    inputs.push({
      id: chalId,
      parentIds: currentTailIds,
      width: FLOW_NODE_WIDTH,
      height: FLOW_NODE_HEIGHT,
      dashedEdge: true,
      data: {
        kind: 'planned',
        stage: {
          id: chalId,
          kind: 'adversarial_audit',
          title: 'Adversarial Black-Box Audit',
          subtitle: `Blindfolded public surface race/boundary probe${retNote}`,
          badge: modeBadge,
        },
      },
    });
    currentTailIds = [chalId];
  }

  if (currentTailIds.length > 0 && !hasReviewGateAlready) {
    const mergeId = 'planned-merge';
    inputs.push({
      id: mergeId,
      parentIds: currentTailIds,
      width: FLOW_NODE_WIDTH,
      height: FLOW_NODE_HEIGHT,
      dashedEdge: true,
      data: {
        kind: 'planned',
        stage: {
          id: mergeId,
          kind: 'merge',
          title: isSingleBranch ? 'Final Review & Apply' : 'Final Branch Resolution',
          subtitle: config.autoAccept
            ? 'Auto-accept verified result onto base branch'
            : isSingleBranch
              ? 'Review draft before applying to workspace'
              : 'Pause at candidate roster before merging',
          badge: config.autoAccept ? 'AUTO-APPLY' : 'REVIEW GATE',
        },
      },
    });
  }

  return inputs;
}