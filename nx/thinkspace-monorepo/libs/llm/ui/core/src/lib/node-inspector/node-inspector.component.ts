import { Component, computed, effect, input, output, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ChangeKind } from '@org/core-file-utils';
import {
  AgentRecord,
  TraceStep,
  hasStructuredTrace,
  parseVerificationTrace,
  summarizeTraceOrInstruction,
} from '@org/llm-core-facade';
import {
  CandidateDiffLookup,
  CandidateResolutionChatItem,
  ChatItem,
  InspectedFileChange,
  extractNodeFileChanges,
  normalizeCandidateId,
} from '@org/llm-state-chat';
import { MarkdownComponent } from '../markdown/markdown.component';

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

export interface ParsedWorkerProposal {
  thought: string;
  patches: { file: string; action: string }[];
}

function tryParseWorkerModelJson(raw: string): ParsedWorkerProposal | null {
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

@Component({
  selector: 'llm-node-inspector',
  standalone: true,
  imports: [CommonModule, MarkdownComponent],
  templateUrl: './node-inspector.component.html',
  styleUrl: './node-inspector.component.scss',
  host: { class: 'block' },
})
export class NodeInspectorComponent {
  public node = input<ChatItem | null>(null);
  public contextItems = input<ChatItem[]>([]);
  public diffLookup = input<CandidateDiffLookup | null>(null);
  public activeFilePath = input<string | null>(null);
  public isLoadingFiles = input<boolean>(false);

  public inspectorClosed = output<void>();
  public requestFileInspect = output<NodeInspectorFileRequest>();
  public requestContextInspect = output<string>();

  public selectedAgentId = signal<string | null>(null);

  constructor() {
    effect(() => {
      const current = this.node();
      if (!current || current.type !== 'flow_execution') {
        this.selectedAgentId.set(null);
        return;
      }
      if (
        current.agents.length > 0 &&
        !current.agents.some((a) => a.agentId === this.selectedAgentId())
      ) {
        this.selectedAgentId.set(current.agents[0].agentId);
      }
    });
  }

  public recipeId = computed<string | null>(() => {
    const id = this.node()?.metadata?.['context_recipe_id']?.trim();
    return id ? id : null;
  });

  public nodeTypeLabel = computed<string>(() => {
    const current = this.node();
    if (!current) return '';
    if (current.type === 'candidate_resolution') {
      const isPending =
        current.resolutionStatus === 'pending' ||
        (!current.resolutionStatus && Boolean(current.verificationStatus));
      return isPending ? 'Candidate Outcome' : 'Proposal Resolution';
    }
    if (current.type === 'flow_execution') return 'Flow Execution';
    if (current.type === 'candidate_proposal') return 'Candidate Proposal';
    if (current.type === 'file_delta') return 'File Update';
    if (current.type === 'prompt') return 'Catalyst Prompt';
    if (current.type === 'model') return 'Model Output';
    return current.type;
  });

  public nodeTitle = computed<string>(() => {
    const current = this.node();
    if (!current) return '';
    if (current.type === 'flow_execution') return current.task || current.flowId || 'Flow Execution';
    if (current.type === 'file_delta') return current.path || 'File Update';
    if (current.type === 'candidate_resolution') {
      const agentId = current.metadata?.['agent_id'];
      return agentId ? `Agent ${agentId} Outcome` : current.content || 'Candidate Outcome';
    }
    if (current.type === 'candidate_proposal') return current.description || 'Candidate Proposal';
    if (current.type === 'prompt') {
      const agentId = current.metadata?.['agent_id'];
      return agentId ? `Worker Task (${agentId})` : 'Prompt / Catalyst';
    }
    if (current.type === 'model') {
      const agentId = current.metadata?.['agent_id'];
      return agentId ? `Worker Response (${agentId})` : 'Model Response';
    }
    return 'System Event';
  });

  public flowAgents = computed<AgentRecord[]>(() => {
    const current = this.node();
    return current?.type === 'flow_execution' ? current.agents : [];
  });

  public activeAgent = computed<AgentRecord | null>(() => {
    const agents = this.flowAgents();
    if (agents.length === 0) return null;
    const selectedId = this.selectedAgentId();
    return agents.find((a) => a.agentId === selectedId) ?? agents[0];
  });

  public traceSummary = computed<string | undefined>(() => {
    const agent = this.activeAgent();
    if (!agent) return undefined;
    return summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction);
  });

  public parsedModelProposal = computed<ParsedWorkerProposal | null>(() => {
    const current = this.node();
    if (!current || current.type !== 'model') return null;
    return tryParseWorkerModelJson(current.content);
  });

  /**
   * Resolves diagnostic or failure traces from either the selected node itself OR connected
   * sibling/parent outcome nodes (e.g., when inspecting an accepted Proposal Resolution node
   * whose parent Candidate Outcome failed verification, or a Worker Model node followed by a retry/outcome).
   */
  public linkedFailureTrace = computed<string | null>(() => {
    const current = this.node();
    if (!current) return null;
    const items = this.contextItems();

    if (current.type === 'candidate_resolution') {
      if (current.reason?.trim()) {
        const targetCand = normalizeCandidateId(current.candidateId || '');
        // If this is a final resolution node with only a short user reason ("Accepted by user"),
        // check if an earlier Candidate Outcome for the same candidate had a verification failure trace.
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

      const targetCand = normalizeCandidateId(current.candidateId || '');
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
      // Check direct child Candidate Outcome or Retry Prompt referencing this model node as parent_id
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
  });

  public structuredTraceSteps = computed<TraceStep[]>(() => {
    const agent = this.activeAgent();
    if (agent?.verificationTrace && hasStructuredTrace(agent.verificationTrace)) {
      return parseVerificationTrace(agent.verificationTrace);
    }
    const trace = this.linkedFailureTrace();
    if (trace && hasStructuredTrace(trace)) {
      return parseVerificationTrace(trace);
    }
    return [];
  });

  public metadataEntries = computed<{ key: string; value: string }[]>(() => {
    const meta = this.node()?.metadata;
    if (!meta) return [];
    return Object.entries(meta)
      .filter(([key]) => key !== 'context_recipe_id')
      .map(([key, value]) => ({ key, value }));
  });

  public fileChanges = computed<InspectedFileChange[]>(() => {
    const current = this.node();
    if (!current) return [];
    const lookup = this.diffLookup() ?? undefined;
    const agentFilter = this.activeAgent()?.agentId ?? null;
    return extractNodeFileChanges(current, this.contextItems(), lookup, agentFilter);
  });

  public getCandidateStatusSummary(item: CandidateResolutionChatItem): string {
    const ver =
      item.verificationStatus === 'verified'
        ? 'VERIFIED'
        : item.verificationStatus === 'verify_failed'
          ? 'VERIFY FAILED'
          : item.verificationStatus === 'no_changes'
            ? 'NO CHANGES'
            : '';
    const resStatus =
      item.resolutionStatus ||
      (item.verificationStatus ? 'pending' : item.accepted ? 'accepted' : 'rejected');
    const resLabel =
      resStatus === 'accepted' || item.accepted
        ? 'MERGED'
        : resStatus === 'rejected'
          ? 'REJECTED'
          : resStatus === 'superseded'
            ? 'SUPERSEDED'
            : 'PENDING REVIEW';
    return ver ? `${ver} · ${resLabel}` : resLabel;
  }

  public getFileStatusBadgeClass(status: string): string {
    switch (status) {
      case 'added':
        return 'bg-emerald-50 text-emerald-700 border-emerald-200';
      case 'deleted':
        return 'bg-red-50 text-red-700 border-red-200';
      case 'renamed':
        return 'bg-amber-50 text-amber-700 border-amber-200';
      default:
        return 'bg-blue-50 text-blue-700 border-blue-200';
    }
  }

  public resolveRefForChange(change: InspectedFileChange): string {
    if (change.targetRef) {
      return change.targetRef;
    }
    const current = this.node();
    if (current?.type === 'file_delta' && current.fileRef) {
      return current.fileRef;
    }
    if (change.candidateId) {
      return change.accepted === false && change.resolutionStatus === 'rejected'
        ? `proposal-${change.candidateId}`
        : `candidate/${change.candidateId}`;
    }
    return '';
  }

  public openFile(change: InspectedFileChange): void {
    const ref = this.resolveRefForChange(change);
    if (!change.path || !ref) return;
    this.requestFileInspect.emit({
      path: change.path,
      oldPath: change.oldPath,
      status: change.status,
      additions: change.additions,
      deletions: change.deletions,
      ref,
      baseRef: change.baseRef,
      candidateId: change.candidateId,
    });
  }
}