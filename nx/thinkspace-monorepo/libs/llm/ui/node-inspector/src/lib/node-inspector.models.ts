import type { InputSignal, OutputEmitterRef } from '@angular/core';
import { ChangeKind } from '@org/core-file-utils';
import { CandidateReviewRequest } from '@org/llm-core-facade';
import { CandidateResolutionChatItem, ChatItem, normalizeCandidateId } from '@org/llm-state-chat';

export interface NodeInspectorFileRequest {
  path: string;
  oldPath?: string;
  status?: ChangeKind | string;
  additions?: number;
  deletions?: number;
  ref: string;
  baseRef?: string;
  candidateId?: string;
}

/**
 * Base Signal contract implemented by every `<kind>-node-panel` inside `panels/`.
 */
export interface InspectorNodePanel<TItem> {
  readonly item: InputSignal<TItem>;
}

/**
 * Extended contract for node panels that surface verification or patch failure diagnostics.
 */
export interface DiagnosticNodePanel<TItem> extends InspectorNodePanel<TItem> {
  readonly failureTrace: InputSignal<string | null>;
}

/**
 * Contract for any inspector panel, scope card, or widget that opens files in `FileViewerComponent`.
 */
export interface FileInspectablePanel {
  readonly requestFileInspect: OutputEmitterRef<NodeInspectorFileRequest>;
}

/**
 * Contract for collapsible graph sidebar scope panels (Overview, Progress Monitor, Package).
 */
export interface CollapsibleScopePanel {
  readonly collapsed: InputSignal<boolean>;
  readonly collapseToggled: OutputEmitterRef<void>;
}

export interface PendingTransitionPrompt {
  targetThinkState: string;
  reasoning: string;
}

export interface ParsedWorkerProposal {
  thought: string;
  patches: { file: string; action: string }[];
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

export function isNodeActionRequired(
  item: ChatItem,
  state: {
    pendingStrategy: boolean;
    pendingReview: CandidateReviewRequest | null;
    pendingTransition: PendingTransitionPrompt | null;
  }
): boolean {
  if (state.pendingStrategy) {
    if (
      item.type === 'system' &&
      (item.content.includes('Awaiting delegation strategy') ||
        item.content.includes('Generated '))
    ) {
      return true;
    }
  }

  if (state.pendingReview) {
    if (item.type === 'system' && item.content.includes('Awaiting manual review')) {
      return true;
    }
    if (item.type === 'candidate_resolution' && item.candidateId) {
      const normItem = normalizeCandidateId(item.candidateId);
      return state.pendingReview.candidates.some(
        (c) => normalizeCandidateId(c.candidateId || c.branchRef) === normItem
      );
    }
    if (
      item.type === 'model' &&
      !item.metadata?.['agent_id'] &&
      state.pendingReview.candidates.some((c) => c.isSynthesis)
    ) {
      return true;
    }
  }

  if (state.pendingTransition && item.type === 'prompt' && !item.metadata?.['agent_id']) {
    return true;
  }

  return false;
}