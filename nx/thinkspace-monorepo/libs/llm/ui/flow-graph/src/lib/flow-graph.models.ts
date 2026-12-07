import {
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
} from '@org/llm-core-facade';
import { ChatItem, FlowExecutionChatItem } from '@org/llm-state-chat';
import { DagEdge, DagNodeInput } from '@org/core-ui-graph';

export const FLOW_NODE_WIDTH = 280;
export const FLOW_NODE_HEIGHT = 116;

export type FlowCanvasPayload =
  | { kind: 'live'; item: ChatItem }
  | { kind: 'planned'; stage: PlannedFlowStageNode };

export interface LayoutNode {
  id: string;
  x: number;
  y: number;
  isPlanned: boolean;
  data?: ChatItem;
  planned?: PlannedFlowStageNode;
}

export type LayoutEdge = DagEdge;

export interface GraphLayoutResult {
  nodes: LayoutNode[];
  edges: LayoutEdge[];
}

export interface CandidateNodeBadgeView {
  verificationLabel: string;
  verificationClass: string;
  resolutionLabel: string;
  resolutionClass: string;
  fileCount: number;
  additions: number;
  deletions: number;
}

export type FlowBranchStatus =
  | 'planned'
  | 'running'
  | 'verified'
  | 'failed'
  | 'merged';

export interface FlowBranchSummary {
  agentId: string;
  instruction: string;
  status: FlowBranchStatus;
  targetNodeId: string | null;
  isPlanned: boolean;
  fileCount: number;
}

export type NodeIdSet = ReadonlySet<string>;

const ROLE_PREFIX_REGEX = /^\[([^\]]+)\]\s*(.*)$/s;
const CATALYST_PREFIX = '[catalyst] ';

export interface PlannedBranchSeed {
  agentId: string;
  instruction: string;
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

export function buildFlowBranchSummaries(params: {
  layoutNodes: LayoutNode[];
  flowItem: FlowExecutionChatItem | null;
  workerPreview: PreviewContext | null;
  config: FlowStagePlanConfig;
}): FlowBranchSummary[] {
  const { layoutNodes, flowItem, workerPreview, config } = params;
  const seeds = extractPlannedBranches(flowItem, workerPreview);
  const byAgent = new Map<string, FlowBranchSummary>();

  const defaultInjectedCount = (workerPreview?.fileContexts ?? []).filter(
    (f) => f.level === 'injected' && config.retainedFilePaths.includes(f.path)
  ).length;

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

    let status: FlowBranchStatus = plannedNode ? 'planned' : 'running';
    let fileCount = defaultInjectedCount;

    const outcomes = liveNodes
      .map((n) => n.data)
      .filter((d): d is Extract<ChatItem, { type: 'candidate_resolution' }> =>
        Boolean(d && d.type === 'candidate_resolution')
      );

    if (outcomes.length > 0) {
      const latest = outcomes[outcomes.length - 1];
      if (latest.accepted || latest.resolutionStatus === 'accepted') {
        status = 'merged';
      } else if (latest.verificationStatus === 'verify_failed' || latest.passed === false) {
        status = 'failed';
      } else if (latest.verificationStatus === 'verified' || latest.passed) {
        status = 'verified';
      }
      if (latest.files?.length) {
        fileCount = latest.files.length;
      }
    } else if (flowItem?.agents) {
      const rec = flowItem.agents.find((a) => a.agentId === seed.agentId);
      if (rec?.candidateId) {
        status = rec.passed ? 'verified' : 'failed';
        fileCount = rec.files?.length ?? fileCount;
      }
    }

    byAgent.set(seed.agentId, {
      agentId: seed.agentId,
      instruction: config.branchInstructions[seed.agentId] ?? seed.instruction,
      status,
      targetNodeId: deepestLive?.id ?? plannedNode?.id ?? null,
      isPlanned: Boolean(plannedNode && !deepestLive),
      fileCount,
    });
  }

  // Also include any dynamically spawned branch agents present in live nodes (e.g. challenger / synthesis)
  for (const ln of layoutNodes) {
    const agentId = ln.data?.metadata?.['agent_id'];
    if (!agentId || byAgent.has(agentId) || agentId === 'manager') continue;

    let status: FlowBranchStatus = 'running';
    let fileCount = 0;
    if (ln.data?.type === 'candidate_resolution') {
      if (ln.data.accepted || ln.data.resolutionStatus === 'accepted') {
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

function fanInPresetLabel(preset: FlowStagePlanConfig['fanInPreset']): string {
  switch (preset) {
    case 'refine':
      return 'Auto-Refine';
    case 'review':
      return 'Assisted Review';
    case 'manual':
      return 'Manual Roster';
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
}): DagNodeInput<FlowCanvasPayload>[] {
  const { liveNodes, rootAnchorNode, flowItem, workerPreview, config, supportsChallenge } =
    params;

  const liveMap = new Map<string, ChatItem>(liveNodes.map((n) => [n.id, n]));
  if (rootAnchorNode && !liveMap.has(rootAnchorNode.id)) {
    liveMap.set(rootAnchorNode.id, rootAnchorNode);
  }

  const allLive = Array.from(liveMap.values());
  const inputs: DagNodeInput<FlowCanvasPayload>[] = allLive.map((node) => {
    const edges = node.edges || {};
    const parentIds = Object.keys(edges)
      .filter((k) => k.startsWith('parent'))
      .map((k) => edges[k])
      .filter((pid) => liveMap.has(pid));

    return {
      id: node.id,
      parentIds,
      laneKey: node.metadata?.['agent_id'] || '',
      width: FLOW_NODE_WIDTH,
      height: FLOW_NODE_HEIGHT,
      dashedEdge: false,
      data: { kind: 'live', item: node },
    };
  });

  const isFlowTerminal =
    flowItem?.status === 'COMPLETED' ||
    flowItem?.status === 'FAILED' ||
    allLive.some(
      (n) =>
        n.type === 'candidate_resolution' &&
        (n.accepted || n.resolutionStatus === 'accepted')
    );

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
        title: `Branch: ${seed.agentId}`,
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

  const liveJoinOrStrategy = allLive.filter(
    (n) =>
      n.type === 'system' &&
      (n.content.includes('Generated ') ||
        n.content.includes('Awaiting delegation strategy') ||
        n.content.includes('Strategy selected:') ||
        n.content.includes('Awaiting manual review'))
  );

  let currentTailIds: string[] = [];
  if (liveJoinOrStrategy.length > 0) {
    const lastGate = liveJoinOrStrategy[liveJoinOrStrategy.length - 1];
    currentTailIds = [lastGate.id];
  } else if (branchTailIds.length > 0) {
    const fanInId = 'planned-fan-in';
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
          subtitle: `Preset: ${fanInPresetLabel(config.fanInPreset)}`,
          badge: fanInPresetLabel(config.fanInPreset).toUpperCase(),
        },
      },
    });
    currentTailIds = [fanInId];
  }

  const liveSynthNodes = allLive.filter(
    (n) => n.metadata?.['agent_id'] === 'synthesis'
  );
  if (liveSynthNodes.length > 0) {
    currentTailIds = [liveSynthNodes[liveSynthNodes.length - 1].id];
  } else if (
    currentTailIds.length > 0 &&
    config.fanInPreset !== 'manual' &&
    (seeds.length > 1 || config.fanInPreset === 'refine')
  ) {
    const synthId = 'planned-synthesis';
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
          title: 'Candidate Synthesis',
          subtitle: 'Zero-token file adopt + surgical patch merge',
          badge: config.fanInPreset === 'refine' ? 'QUEUED' : 'OPTIONAL',
        },
      },
    });
    currentTailIds = [synthId];
  }

  if (supportsChallenge && config.challengePreset !== 'off' && currentTailIds.length > 0) {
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

  if (currentTailIds.length > 0) {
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
          title: 'Final Branch Resolution',
          subtitle: config.autoAccept
            ? 'Auto-accept verified candidate onto base branch'
            : 'Pause at candidate roster before merging',
          badge: config.autoAccept ? 'AUTO-MERGE' : 'ROSTER GATE',
        },
      },
    });
  }

  return inputs;
}