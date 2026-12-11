import { WorkbenchProposal, normalizeCandidateId } from '@org/llm-domain-workbench';
import {
  WorkbenchBatchStatus,
  WorkbenchHistoryAlternative,
  WorkbenchHistoryEntry,
  WorkbenchOpenEntry,
  WorkbenchProposalMetadata,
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

function resolveMetadata(
  candidateId: string,
  metadataByKey?: ReadonlyMap<string, WorkbenchProposalMetadata> | null
): WorkbenchProposalMetadata {
  const normId = normalizeCandidateId(candidateId);
  const inferredFlowId = extractFlowIdFromCandidateId(normId);
  if (!metadataByKey || metadataByKey.size === 0) {
    return { flowId: inferredFlowId };
  }

  const byCand = metadataByKey.get(normId);
  const byFlow = inferredFlowId ? metadataByKey.get(inferredFlowId) : undefined;

  return {
    title: byCand?.title || byFlow?.title,
    explanation: byCand?.explanation || byFlow?.explanation,
    flowId: byCand?.flowId || byFlow?.flowId || inferredFlowId,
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
  proposalMetadata?: ReadonlyMap<string, WorkbenchProposalMetadata> | null;
  includeRejected: boolean;
}): WorkbenchHistoryEntry[] {
  const { proposals, proposalMetadata, includeRejected } = params;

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
      const enrichment = resolveMetadata(acceptedItem.candidateId, proposalMetadata);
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
    const enrichment = resolveMetadata(primary.candidateId, proposalMetadata);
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
  proposalMetadata?: ReadonlyMap<string, WorkbenchProposalMetadata> | null;
  reviewableCandidateIds?: ReadonlyArray<string>;
}): WorkbenchOpenEntry[] {
  const { activeCandidates, proposalMetadata, reviewableCandidateIds } = params;
  const reviewCandSet = new Set(
    (reviewableCandidateIds ?? []).map((id) => normalizeCandidateId(id)).filter(Boolean)
  );

  const entries: WorkbenchOpenEntry[] = [];
  const seen = new Set<string>();

  for (const raw of activeCandidates) {
    const candId = normalizeCandidateId(raw);
    if (!candId || seen.has(candId)) {
      continue;
    }
    seen.add(candId);

    const enrichment = resolveMetadata(candId, proposalMetadata);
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