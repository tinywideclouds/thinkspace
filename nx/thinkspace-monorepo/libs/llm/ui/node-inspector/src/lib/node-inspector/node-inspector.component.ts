import { Component, computed, effect, input, output, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { CandidateReviewRequest } from '@org/llm-core-facade';
import {
  CandidateDiffLookup,
  CandidateProposalChatItem,
  CandidateResolutionChatItem,
  ChatItem,
  FlowExecutionChatItem,
  InspectedFileChange,
  MessageChatItem,
  extractNodeFileChanges,
} from '@org/llm-state-chat';
import { ReviewDecisionEvent, StrategySelectionEvent } from '@org/llm-ui-core';
import {
  NodeInspectorFileRequest,
  PendingTransitionPrompt,
  resolveLinkedFailureTrace,
} from '../node-inspector.models';
import { GateActionPanelComponent } from '../panels/gate-action/gate-action-panel.component';
import { PromptNodePanelComponent } from '../panels/prompt-node/prompt-node-panel.component';
import { ModelNodePanelComponent } from '../panels/model-node/model-node-panel.component';
import { CandidateNodePanelComponent } from '../panels/candidate-node/candidate-node-panel.component';
import { FlowNodePanelComponent } from '../panels/flow-node/flow-node-panel.component';

@Component({
  selector: 'llm-node-inspector',
  standalone: true,
  imports: [
    CommonModule,
    GateActionPanelComponent,
    PromptNodePanelComponent,
    ModelNodePanelComponent,
    CandidateNodePanelComponent,
    FlowNodePanelComponent,
  ],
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

  public pendingStrategy = input<boolean>(false);
  public pendingReview = input<CandidateReviewRequest | null>(null);
  public pendingTransition = input<PendingTransitionPrompt | null>(null);

  public inspectorClosed = output<void>();
  public requestFileInspect = output<NodeInspectorFileRequest>();
  public requestContextInspect = output<string>();
  public strategySelected = output<StrategySelectionEvent>();
  public reviewDecided = output<ReviewDecisionEvent>();
  public transitionDecided = output<boolean>();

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

  public hasVerificationFailureInContext = computed<boolean>(() => {
    return this.contextItems().some(
      (i) =>
        (i.type === 'candidate_resolution' &&
          (i.verificationStatus === 'verify_failed' || i.passed === false)) ||
        (i.type === 'flow_execution' && i.status === 'FAILED')
    );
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

  public linkedFailureTrace = computed<string | null>(() =>
    resolveLinkedFailureTrace(this.node(), this.contextItems())
  );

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
    const agentFilter = current.type === 'flow_execution' ? this.selectedAgentId() : null;
    return extractNodeFileChanges(current, this.contextItems(), lookup, agentFilter);
  });

  public asMessage(item: ChatItem): MessageChatItem {
    return item as MessageChatItem;
  }

  public asCandidateResolution(item: ChatItem): CandidateResolutionChatItem {
    return item as CandidateResolutionChatItem;
  }

  public asCandidateProposal(item: ChatItem): CandidateProposalChatItem {
    return item as CandidateProposalChatItem;
  }

  public asFlowExecution(item: ChatItem): FlowExecutionChatItem {
    return item as FlowExecutionChatItem;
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