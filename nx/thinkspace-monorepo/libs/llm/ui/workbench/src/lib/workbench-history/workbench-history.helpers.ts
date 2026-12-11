import { CandidateReviewRequest, WorkbenchProposal } from '@org/llm-core-facade';
import {
  CandidateResolutionChatItem,
  ChatItem,
  FlowExecutionChatItem,
  normalizeCandidateId,
} from '@org/llm-state-chat';
import {
  WorkbenchBatchStatus,
  WorkbenchHistoryAlternative,
  WorkbenchHistoryEntry,
  WorkbenchOpenEntry,
} from './workbench-history.models';

const FLOW_UUID_REGEX = /flow-([0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12})/i;
const ANY_UUIDV7_REGEX = /([0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12})/i;

export function formatCandidateTimestampLabel(candidateId: string, commitSha?: string): string {
  const flowMatch = FLOW_UUID_REGEX.exec(candidateId);
  const uuidStr = flowMatch?.[1] ?? ANY_UUIDV7_REGEX.exec(candidateId)?.[1];
  if (uuidStr) {
    const hex = uuidStr.replace(/-/g, '').slice(0, 12);
    const epochMs = Number.parseInt(hex, 16);
    if (Number.isFinite(epochMs) && epochMs > 0) {
      const date = new Date(epochMs);
      if (!Number.isNaN(date.getTime())) {
        return date.toLocaleString(undefined, {
          month: 'short',
          day: 'numeric',
          hour: '2-digit',
          minute: '2-digit',
        });
      }
    }
  }
  if (commitSha && commitSha.length >= 7) {
    return commitSha.slice(0, 7);
  }
  return 'Recent';
}

export function extractFlowIdFromCandidateId(candidateId: string): string | undefined {
  const match = FLOW_UUID_REGEX.exec(candidateId);
  return match ? `flow-${match[1]}` : undefined;
}

export function extractBranchLabelFromCandidateId(candidateId: string): string {
  const norm = normalizeCandidateId(candidateId);
  const flowMatch = FLOW_UUID_REGEX.exec(norm);
  if (flowMatch) {
    const afterFlow = norm.slice(flowMatch.index + flowMatch[0].length).replace(/^-+/, '');
    if (afterFlow) {
      return afterFlow;
    }
  }
  return norm.length > 24 ? `…${norm.slice(-20)}` : norm;
}

interface GraphEnrichment {
  title?: string;
  explanation?: string;
  flowId?: string;
}

interface IndexedGraphNodes {
  flowByFlowId: Map<string, FlowExecutionChatItem>;
  flowByCandidateId: Map<string, FlowExecutionChatItem>;
  resolutionByCandidateId: Map<string, CandidateResolutionChatItem>;
}

function indexGraphNodesForEnrichment(
  nodes: ReadonlyMap<string, ChatItem> | null
): IndexedGraphNodes | null {
  if (!nodes || nodes.size === 0) {
    return null;
  }

  const flowByFlowId = new Map<string, FlowExecutionChatItem>();
  const flowByCandidateId = new Map<string, FlowExecutionChatItem>();
  const resolutionByCandidateId = new Map<string, CandidateResolutionChatItem>();

  for (const item of nodes.values()) {
    if (item.type === 'flow_execution') {
      if (item.flowId) {
        flowByFlowId.set(item.flowId, item);
      }
      for (const ag of item.agents) {
        if (ag.candidateId) {
          const normCand = normalizeCandidateId(ag.candidateId);
          if (normCand) {
            flowByCandidateId.set(normCand, item);
          }
        }
      }
    } else if (item.type === 'candidate_resolution' && item.candidateId) {
      const normCand = normalizeCandidateId(item.candidateId);
      if (normCand) {
        const existing = resolutionByCandidateId.get(normCand);
        if (!existing || item.resolutionStatus !== 'pending') {
          resolutionByCandidateId.set(normCand, item);
        }
      }
    }
  }

  return { flowByFlowId, flowByCandidateId, resolutionByCandidateId };
}

function resolveGraphEnrichmentFromIndex(
  candidateId: string,
  indexed: IndexedGraphNodes | null
): GraphEnrichment {
  const normId = normalizeCandidateId(candidateId);
  const inferredFlowId = extractFlowIdFromCandidateId(normId);
  if (!indexed) {
    return { flowId: inferredFlowId };
  }

  const matchedFlow =
    indexed.flowByCandidateId.get(normId) ??
    (inferredFlowId ? indexed.flowByFlowId.get(inferredFlowId) : undefined) ??
    null;
  const matchedResolution = indexed.resolutionByCandidateId.get(normId) ?? null;

  const title = matchedFlow?.task?.trim() || undefined;
  const explanation =
    (matchedResolution?.reason?.trim() &&
    matchedResolution.reason.trim() !== 'Accepted via roster review'
      ? matchedResolution.reason.trim()
      : undefined) ||
    (matchedFlow?.content?.trim() && matchedFlow.content.trim() !== 'Flow completed.'
      ? matchedFlow.content.trim()
      : undefined);

  return {
    title,
    explanation,
    flowId: matchedFlow?.flowId || inferredFlowId,
  };
}

function normalizeBatchStatus(raw: string): WorkbenchBatchStatus {
  switch ((raw || '').trim().toLowerCase()) {
    case 'accepted':
      return 'accepted';
    case 'rejected':
      return 'rejected';
    case 'in_flight':
      return 'in_flight';
    default:
      return 'archived';
  }
}

interface NormalizedProposalItem {
  candidateId: string;
  status: WorkbenchBatchStatus;
  commitSha?: string;
  message: string;
  flowId?: string;
}

function toAlternative(item: NormalizedProposalItem): WorkbenchHistoryAlternative {
  return {
    candidateId: item.candidateId,
    ref: `proposal-${item.candidateId}`,
    label: extractBranchLabelFromCandidateId(item.candidateId),
    explanation: item.message || 'Discarded branch',
    commitSha: item.commitSha,
  };
}

export function buildWorkbenchHistoryEntries(params: {
  proposals: ReadonlyArray<WorkbenchProposal>;
  graphNodes: ReadonlyMap<string, ChatItem> | null;
  includeRejected: boolean;
}): WorkbenchHistoryEntry[] {
  const { proposals, graphNodes, includeRejected } = params;
  const indexed = indexGraphNodesForEnrichment(graphNodes);

  const groupedOrder: string[] = [];
  const groups = new Map<string, NormalizedProposalItem[]>();
  const seenCand = new Set<string>();

  for (const prop of proposals) {
    const candId = normalizeCandidateId(prop.candidateId || '');
    if (!candId || seenCand.has(candId)) {
      continue;
    }

    const status = normalizeBatchStatus(prop.status);
    if (status === 'in_flight') {
      continue;
    }
    seenCand.add(candId);

    const flowId = extractFlowIdFromCandidateId(candId);
    const groupKey = flowId || candId;
    if (!groups.has(groupKey)) {
      groups.set(groupKey, []);
      groupedOrder.push(groupKey);
    }

    groups.get(groupKey)!.push({
      candidateId: candId,
      status,
      commitSha: prop.commitSha || undefined,
      message: (prop.message || '').trim(),
      flowId,
    });
  }

  const entries: WorkbenchHistoryEntry[] = [];

  for (const key of groupedOrder) {
    const items = groups.get(key) ?? [];
    if (items.length === 0) continue;

    const acceptedItem = items.find((i) => i.status === 'accepted');

    if (acceptedItem) {
      const enrichment = resolveGraphEnrichmentFromIndex(acceptedItem.candidateId, indexed);
      const alternatives = includeRejected
        ? items.filter((i) => i.candidateId !== acceptedItem.candidateId).map(toAlternative)
        : [];

      entries.push({
        candidateId: acceptedItem.candidateId,
        ref: `proposal-${acceptedItem.candidateId}`,
        status: 'accepted',
        title: enrichment.title || 'Workspace Update',
        explanation: enrichment.explanation || acceptedItem.message,
        timestampLabel: formatCandidateTimestampLabel(
          acceptedItem.candidateId,
          acceptedItem.commitSha
        ),
        commitSha: acceptedItem.commitSha,
        flowId: enrichment.flowId || acceptedItem.flowId,
        alternatives,
      });
      continue;
    }

    if (!includeRejected) {
      continue;
    }

    const primary = items[0];
    const enrichment = resolveGraphEnrichmentFromIndex(primary.candidateId, indexed);
    const alternatives = items.slice(1).map(toAlternative);

    entries.push({
      candidateId: primary.candidateId,
      ref: `proposal-${primary.candidateId}`,
      status: primary.status,
      title: enrichment.title || 'Discarded Proposal',
      explanation: enrichment.explanation || primary.message,
      timestampLabel: formatCandidateTimestampLabel(primary.candidateId, primary.commitSha),
      commitSha: primary.commitSha,
      flowId: enrichment.flowId || primary.flowId,
      alternatives,
    });
  }

  return entries;
}

export function buildWorkbenchOpenEntries(params: {
  activeCandidates: ReadonlyArray<string>;
  graphNodes: ReadonlyMap<string, ChatItem> | null;
  pendingReview: CandidateReviewRequest | null;
}): WorkbenchOpenEntry[] {
  const { activeCandidates, graphNodes, pendingReview } = params;
  const indexed = indexGraphNodesForEnrichment(graphNodes);
  const reviewCandSet = new Set(
    (pendingReview?.candidates ?? []).map((c) =>
      normalizeCandidateId(c.candidateId || c.branchRef)
    )
  );

  const entries: WorkbenchOpenEntry[] = [];
  const seen = new Set<string>();

  for (const raw of activeCandidates) {
    const candId = normalizeCandidateId(raw);
    if (!candId || seen.has(candId)) {
      continue;
    }
    seen.add(candId);

    const enrichment = resolveGraphEnrichmentFromIndex(candId, indexed);
    const hasActiveReviewGate = reviewCandSet.has(candId);

    entries.push({
      candidateId: candId,
      ref: `candidate/${candId}`,
      title: enrichment.title || 'Unresolved Flow Proposal',
      explanation:
        enrichment.explanation ||
        (hasActiveReviewGate
          ? 'Awaiting merge or reject decision.'
          : 'Orphaned branch — flow did not close cleanly.'),
      timestampLabel: formatCandidateTimestampLabel(candId),
      flowId: enrichment.flowId,
      hasActiveReviewGate,
    });
  }

  return entries;
}