import {
  CandidateResolutionStatus,
  CandidateReviewRequest,
  CandidateVerificationStatus,
} from '@org/llm-core-facade';
import {
  CandidateResolutionChatItem,
  ChatItem,
  PendingScaffoldRequest,
  normalizeCandidateId,
  parseGateCandidateIds,
} from '@org/llm-state-chat';
import {
  GateCandidateSummary,
  ParsedWorkerProposal,
} from './node-inspector.models';

export function isGateSystemChatItem(item: ChatItem | null): boolean {
  if (!item || item.type !== 'system') {
    return false;
  }
  const gateKind = item.metadata?.['gate_kind'];
  return (
    gateKind === 'candidate_review' ||
    gateKind === 'strategy' ||
    Boolean(item.metadata?.['candidate_ids']) ||
    item.content.includes('Awaiting manual review') ||
    item.content.includes('Awaiting delegation strategy') ||
    item.content.startsWith('Strategy selected:')
  );
}

export function tryParseWorkerModelJson(raw: string): ParsedWorkerProposal | null {
  const trimmed = raw?.trim();
  if (!trimmed || !trimmed.startsWith('{') || !trimmed.endsWith('}')) {
    return null;
  }
  try {
    const parsed = JSON.parse(trimmed) as Record<string, unknown>;
    const thought = typeof parsed['thought'] === 'string' ? parsed['thought'].trim() : '';
    const rawPatches = Array.isArray(parsed['patches']) ? parsed['patches'] : null;
    if (!thought && !rawPatches) {
      return null;
    }
    const patches = (rawPatches ?? [])
      .filter((p): p is Record<string, unknown> => Boolean(p) && typeof p === 'object')
      .map((p) => ({
        file:
          typeof p['file'] === 'string'
            ? p['file']
            : typeof p['path'] === 'string'
              ? p['path']
              : 'unknown',
        action: typeof p['action'] === 'string' ? p['action'] : 'modify',
      }));
    return { thought, patches };
  } catch {
    return null;
  }
}

/**
 * Upgrades an upstream `pending` CandidateResolutionChatItem with the final resolution status
 * (`accepted` / `rejected` / `superseded`) and `proposal-*` ref when a terminal resolution
 * node for the same candidateId exists in `items`.
 */
export function resolveEffectiveCandidateResolution(
  item: CandidateResolutionChatItem,
  items: ChatItem[]
): CandidateResolutionChatItem {
  const normCand = normalizeCandidateId(item.candidateId || '');
  const curStatus =
    item.resolutionStatus ||
    (item.verificationStatus ? 'pending' : item.accepted ? 'accepted' : 'rejected');

  if (!normCand || curStatus !== 'pending') {
    return item;
  }

  const terminal = items.find(
    (other): other is CandidateResolutionChatItem => {
      if (other.id === item.id || other.type !== 'candidate_resolution') {
        return false;
      }
      if (normalizeCandidateId(other.candidateId || '') !== normCand) {
        return false;
      }
      const st =
        other.resolutionStatus ||
        (other.verificationStatus ? 'pending' : other.accepted ? 'accepted' : 'rejected');
      return st !== 'pending';
    }
  );

  if (!terminal) {
    return item;
  }

  const resolvedStatus =
    terminal.resolutionStatus || (terminal.accepted ? 'accepted' : 'rejected');

  return {
    ...item,
    accepted: terminal.accepted,
    resolutionStatus: resolvedStatus,
    targetRef: terminal.targetRef || item.targetRef,
  };
}

export function resolveLinkedFailureTrace(
  current: ChatItem | null,
  items: ChatItem[]
): string | null {
  if (!current) return null;

  if (current.type === 'candidate_resolution') {
    const targetCand = normalizeCandidateId(current.candidateId || '');
    if (current.reason?.trim()) {
      if (current.resolutionStatus !== 'pending' && targetCand) {
        const failedOutcome = items.find(
          (i): i is CandidateResolutionChatItem =>
            i.id !== current.id &&
            i.type === 'candidate_resolution' &&
            normalizeCandidateId(i.candidateId || '') === targetCand &&
            (i.verificationStatus === 'verify_failed' || i.passed === false) &&
            Boolean(i.reason?.trim())
        );
        if (failedOutcome?.reason && !current.reason.includes(failedOutcome.reason)) {
          return `${current.reason}\n\n${failedOutcome.reason}`;
        }
      }
      return current.reason;
    }

    if (targetCand) {
      const sibling = items.find(
        (i): i is CandidateResolutionChatItem =>
          i.id !== current.id &&
          i.type === 'candidate_resolution' &&
          normalizeCandidateId(i.candidateId || '') === targetCand &&
          Boolean(i.reason?.trim())
      );
      if (sibling?.reason) return sibling.reason;
    }
    return null;
  }

  if (current.type === 'model') {
    const childOutcome = items.find(
      (i): i is CandidateResolutionChatItem =>
        i.type === 'candidate_resolution' &&
        i.edges?.['parent_id'] === current.id &&
        (i.verificationStatus === 'verify_failed' || i.passed === false) &&
        Boolean(i.reason?.trim())
    );
    if (childOutcome?.reason) {
      return childOutcome.reason;
    }

    const agentId = current.metadata?.['agent_id'];
    if (agentId) {
      const flowNode = items.find((i) => i.type === 'flow_execution');
      const agentRec =
        flowNode?.type === 'flow_execution'
          ? flowNode.agents.find((a) => a.agentId === agentId && !a.passed && a.verificationTrace)
          : undefined;
      if (agentRec?.verificationTrace) {
        return agentRec.verificationTrace;
      }
    }
  }

  if (current.type === 'flow_execution' && current.error?.trim()) {
    return current.error;
  }

  return null;
}

export function resolveGateCandidateSummaries(
  current: ChatItem | null,
  items: ChatItem[]
): GateCandidateSummary[] {
  if (!current || !isGateSystemChatItem(current)) {
    return [];
  }

  const explicitIds = parseGateCandidateIds(current.metadata);
  const flowId = current.metadata?.['flow_id']?.trim();
  const targetIds: string[] = [...explicitIds];
  const seen = new Set<string>(targetIds);

  const addCand = (raw?: string) => {
    if (!raw) return;
    const norm = normalizeCandidateId(raw);
    if (norm && !seen.has(norm)) {
      seen.add(norm);
      targetIds.push(norm);
    }
  };

  if (targetIds.length === 0) {
    const byId = new Map<string, ChatItem>(items.map((it) => [it.id, it]));
    const parentId = current.edges?.['parent_id'];
    const parentNode = parentId ? byId.get(parentId) : undefined;
    if (parentNode?.edges) {
      for (const [edgeKey, targetNodeId] of Object.entries(parentNode.edges)) {
        if (!edgeKey.startsWith('parent')) continue;
        const leaf = byId.get(targetNodeId);
        if (leaf && 'candidateId' in leaf && leaf.candidateId) {
          addCand(leaf.candidateId);
        }
      }
    }

    if (targetIds.length === 0) {
      for (const item of items) {
        if (item.type === 'flow_execution' && (!flowId || item.flowId === flowId)) {
          for (const ag of item.agents) {
            addCand(ag.candidateId);
          }
        } else if (!flowId && item.type === 'candidate_resolution' && item.candidateId) {
          addCand(item.candidateId);
        }
      }
    }
  }

  if (targetIds.length === 0) {
    return [];
  }

  return targetIds.map((candId) => {
    let agentId: string | undefined;
    let passed: boolean | undefined;
    let verificationStatus: CandidateVerificationStatus | undefined;
    let resolutionStatus: CandidateResolutionStatus = 'pending';
    let accepted: boolean | undefined;
    let baseRef: string | undefined;
    let targetRef = '';
    let fileCount = 0;
    let reason: string | undefined;

    for (const item of items) {
      if (item.type === 'flow_execution') {
        for (const ag of item.agents) {
          if (ag.candidateId && normalizeCandidateId(ag.candidateId) === candId) {
            agentId = agentId || ag.agentId;
            passed = ag.passed;
            verificationStatus =
              verificationStatus || (ag.passed ? 'verified' : 'verify_failed');
            baseRef = ag.baseRef || baseRef;
            targetRef = targetRef || ag.targetRef || '';
            if (ag.files?.length) {
              fileCount = Math.max(fileCount, ag.files.length);
            }
          }
        }
      } else if (
        item.type === 'candidate_resolution' &&
        normalizeCandidateId(item.candidateId || '') === candId
      ) {
        agentId = agentId || item.metadata?.['agent_id'];
        if (item.verificationStatus) {
          verificationStatus = item.verificationStatus;
        }
        if (item.passed !== undefined) {
          passed = item.passed;
        }
        if (item.files?.length) {
          fileCount = Math.max(fileCount, item.files.length);
        }
        baseRef = item.baseRef || baseRef;

        const itemRes =
          item.resolutionStatus ||
          (item.verificationStatus ? 'pending' : item.accepted ? 'accepted' : 'rejected');
        if (itemRes !== 'pending') {
          resolutionStatus = itemRes;
          accepted = item.accepted;
          targetRef = item.targetRef || targetRef;
          if (item.reason?.trim()) {
            reason = item.reason.trim();
          }
        } else {
          targetRef = targetRef || item.targetRef || '';
          if (!reason && item.reason?.trim()) {
            reason = item.reason.trim();
          }
        }
      }
    }

    if (!targetRef) {
      targetRef =
        resolutionStatus === 'rejected' || resolutionStatus === 'superseded'
          ? `proposal-${candId}`
          : `candidate/${candId}`;
    }

    return {
      candidateId: candId,
      agentId,
      targetRef,
      baseRef,
      passed,
      verificationStatus,
      resolutionStatus,
      accepted,
      fileCount,
      reason,
    };
  });
}

export function isNodeActionRequired(
  item: ChatItem,
  state: {
    pendingStrategy: boolean;
    pendingReview: CandidateReviewRequest | null;
    pendingScaffold: PendingScaffoldRequest | null;
  }
): boolean {
  if (state.pendingStrategy && item.type === 'system') {
    if (
      item.metadata?.['gate_kind'] === 'strategy' ||
      item.content.includes('Awaiting delegation strategy') ||
      item.content.includes('Generated ')
    ) {
      return true;
    }
  }

  if (state.pendingReview) {
    const reviewCandSet = new Set(
      state.pendingReview.candidates.map((c) =>
        normalizeCandidateId(c.candidateId || c.branchRef)
      )
    );

    if (item.type === 'system') {
      const gateIds = parseGateCandidateIds(item.metadata);
      const isReviewGate =
        item.metadata?.['gate_kind'] === 'candidate_review' ||
        item.content.includes('Awaiting manual review');

      if (isReviewGate) {
        if (gateIds.length === 0 || reviewCandSet.size === 0) {
          return true;
        }
        return gateIds.some((id) => reviewCandSet.has(id));
      }
    }

    if (item.type === 'candidate_resolution' && item.candidateId) {
      const normItem = normalizeCandidateId(item.candidateId);
      return reviewCandSet.has(normItem);
    }

    if (
      item.type === 'model' &&
      !item.metadata?.['agent_id'] &&
      state.pendingReview.candidates.some((c) => c.isSynthesis)
    ) {
      return true;
    }
  }

  if (state.pendingScaffold && item.type === 'prompt' && !item.metadata?.['agent_id']) {
    return true;
  }

  return false;
}