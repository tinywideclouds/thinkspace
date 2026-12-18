import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  linkedSignal,
  output,
} from '@angular/core';
import {
  NodeInspectorShellComponent,
  NodeTopologyCardComponent,
} from '@org/core-ui-graph';
import {
  CandidateProposalChatItem,
  CandidateResolutionChatItem,
  CandidateReviewRequest,
  ChatItem,
  ContextRecipeComparison,
  FlowExecutionChatItem,
  FlowStagePlanConfig,
  InspectedFileChange,
  MessageChatItem,
  PlannedFlowStageNode,
  PreviewContext,
  ScaffoldDecisionPayload,
  extractNodeFileChanges,
} from '@org/llm-domain-chat';
import { CandidateDiffLookup } from '@org/llm-domain-workbench';
import {
  ContextInspectionMode,
  ContextInspectorComponent,
} from '@org/llm-ui-core';
import {
  ReviewDecisionEvent,
  ScaffoldRequestView,
  StrategySelectionEvent,
} from '@org/llm-ui-chat';
import {
  FileInspectablePanel,
  GateCandidateSummary,
  NodeInspectorFileRequest,
} from '../node-inspector.models';
import {
  resolveEffectiveCandidateResolution,
  resolveGateCandidateSummaries,
  resolveLinkedFailureTrace,
} from '../node-inspector.helpers';
import { GateActionPanelComponent } from '../widgets/gate-action/gate-action-panel.component';
import { PromptNodePanelComponent } from '../panels/prompt-node/prompt-node-panel.component';
import { ModelNodePanelComponent } from '../panels/model-node/model-node-panel.component';
import { CandidateNodePanelComponent } from '../panels/candidate-node/candidate-node-panel.component';
import { ProposalNodePanelComponent } from '../panels/proposal-node/proposal-node-panel.component';
import { FlowNodePanelComponent } from '../panels/flow-node/flow-node-panel.component';
import { PlannedNodePanelComponent } from '../panels/planned-node/planned-node-panel.component';

const HIDDEN_METADATA_KEYS = new Set<string>([
  'context_recipe_id',
  'context_sources',
  'url_sources',
  'citations',
]);

@Component({
  selector: 'llm-node-inspector',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    NodeInspectorShellComponent,
    NodeTopologyCardComponent,
    ContextInspectorComponent,
    GateActionPanelComponent,
    PromptNodePanelComponent,
    ModelNodePanelComponent,
    CandidateNodePanelComponent,
    ProposalNodePanelComponent,
    FlowNodePanelComponent,
    PlannedNodePanelComponent,
  ],
  templateUrl: './node-inspector.component.html',
  styleUrl: './node-inspector.component.scss',
  host: { class: 'block' },
})
export class NodeInspectorComponent implements FileInspectablePanel {
  public readonly node = input<ChatItem | null>(null);
  public readonly plannedStage = input<PlannedFlowStageNode | null>(null);
  public readonly stagePlanConfig = input<FlowStagePlanConfig | null>(null);
  public readonly workerPreview = input<PreviewContext | null>(null);
  public readonly editableBlueprint = input<boolean>(false);
  public readonly supportsChallenge = input<boolean>(false);
  public readonly baseRef = input<string>('main');

  public readonly contextItems = input<ChatItem[]>([]);
  public readonly diffLookup = input<CandidateDiffLookup | null>(null);
  public readonly activeFilePath = input<string | null>(null);
  public readonly isLoadingFiles = input<boolean>(false);

  public readonly recipeInspection = input<ContextRecipeComparison | null>(null);
  public readonly isLoadingRecipe = input<boolean>(false);
  public readonly recipeError = input<string | null>(null);

  public readonly pendingStrategy = input<boolean>(false);
  public readonly pendingStrategyCanChallenge = input<boolean>(false);
  public readonly pendingStrategyCanMerge = input<boolean>(false);
  public readonly pendingReview = input<CandidateReviewRequest | null>(null);
  public readonly pendingScaffold = input<ScaffoldRequestView | null>(null);

  public readonly inspectorClosed = output<void>();
  public readonly requestFileInspect = output<NodeInspectorFileRequest>();
  public readonly requestContextInspect = output<string>();
  public readonly expandContextOverlay = output<{
    recipeId: string;
    mode: ContextInspectionMode;
  }>();
  public readonly stagePlanConfigChange = output<FlowStagePlanConfig>();
  public readonly strategySelected = output<StrategySelectionEvent>();
  public readonly reviewDecided = output<ReviewDecisionEvent>();
  public readonly scaffoldDecided = output<ScaffoldDecisionPayload>();
  public readonly scaffoldConfigureRequested = output<ScaffoldRequestView>();

  private readonly selectionKey = computed<string>(() => {
    const n = this.node();
    const p = this.plannedStage();
    return `${n?.id ?? ''}::${p?.id ?? ''}`;
  });

  public isContextAccordionOpen = linkedSignal<string, boolean>({
    source: this.selectionKey,
    computation: () => false,
  });

  public contextAccordionMode = linkedSignal<string, ContextInspectionMode>({
    source: this.selectionKey,
    computation: () => 'compare',
  });

  public selectedAgentId = linkedSignal<ChatItem | null, string | null>({
    source: this.node,
    computation: (current, previous) => {
      if (!current || current.type !== 'flow_execution' || current.agents.length === 0) {
        return null;
      }
      if (previous?.value && current.agents.some((a) => a.agentId === previous.value)) {
        return previous.value;
      }
      return current.agents[0].agentId;
    },
  });

  public recipeId = computed<string | null>(() => {
    const id = this.node()?.metadata?.['context_recipe_id']?.trim();
    return id ? id : null;
  });

  public gateCandidateSummaries = computed<GateCandidateSummary[]>(() =>
    resolveGateCandidateSummaries(this.node(), this.contextItems())
  );

  public hasVerificationFailureInContext = computed<boolean>(() => {
    return this.contextItems().some(
      (i) =>
        (i.type === 'candidate_resolution' &&
          (i.verificationStatus === 'verify_failed' || i.passed === false)) ||
        (i.type === 'flow_execution' && i.status === 'FAILED')
    );
  });

  public nodeTypeLabel = computed<string>(() => {
    const planned = this.plannedStage();
    if (planned) {
      switch (planned.kind) {
        case 'branch':
          return 'Planned Branch';
        case 'fan_in':
          return 'Planned Fan-In';
        case 'synthesis':
          return 'Planned Synthesis';
        case 'adversarial_audit':
          return 'Planned Audit';
        case 'merge':
          return 'Planned Merge';
      }
    }

    const current = this.node();
    if (!current) return '';
    if (current.type === 'system') {
      const gateKind = current.metadata?.['gate_kind'];
      if (
        gateKind === 'candidate_review' ||
        current.content.includes('Awaiting manual review')
      ) {
        return 'Review Gate';
      }
      if (
        gateKind === 'strategy' ||
        current.content.includes('Awaiting delegation strategy') ||
        current.content.startsWith('Strategy selected:')
      ) {
        return 'Strategy Gate';
      }
    }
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
    const planned = this.plannedStage();
    if (planned) {
      return planned.title;
    }

    const current = this.node();
    if (!current) return '';
    if (current.type === 'system') {
      const gateKind = current.metadata?.['gate_kind'];
      if (
        gateKind === 'candidate_review' ||
        current.content.includes('Awaiting manual review')
      ) {
        return 'Candidate Branch Review';
      }
      if (
        gateKind === 'strategy' ||
        current.content.includes('Awaiting delegation strategy')
      ) {
        return 'Fan-In Strategy Checkpoint';
      }
    }
    if (current.type === 'flow_execution') {
      return current.task || current.flowId || 'Flow Execution';
    }
    if (current.type === 'file_delta') return current.path || 'File Update';
    if (current.type === 'candidate_resolution') {
      const agentId = current.metadata?.['agent_id'];
      return agentId ? `Agent ${agentId} Outcome` : current.content || 'Candidate Outcome';
    }
    if (current.type === 'candidate_proposal') {
      return current.description || 'Candidate Proposal';
    }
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
      .filter(([key, value]) => !HIDDEN_METADATA_KEYS.has(key) && value !== '')
      .map(([key, value]) => ({ key, value }));
  });

  public edgeEntries = computed<{ key: string; target: string; shortTarget: string }[]>(() => {
    const edges = this.node()?.edges;
    if (!edges) return [];
    return Object.entries(edges)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([key, target]) => ({
        key,
        target,
        shortTarget: target.slice(0, 8),
      }));
  });

  public fileChanges = computed<InspectedFileChange[]>(() => {
    const current = this.node();
    if (!current) return [];
    const lookup = this.diffLookup() ?? undefined;
    const agentFilter = current.type === 'flow_execution' ? this.selectedAgentId() : null;
    return extractNodeFileChanges(current, this.contextItems(), lookup, agentFilter);
  });

  public formatGateResolutionLabel(cand: GateCandidateSummary): string {
    if (cand.resolutionStatus === 'accepted' || cand.accepted) {
      return 'MERGED';
    }
    if (cand.resolutionStatus === 'rejected') {
      return 'REJECTED';
    }
    if (cand.resolutionStatus === 'superseded') {
      return 'SUPERSEDED';
    }
    return 'PENDING REVIEW';
  }

  public getGateResolutionBadgeClass(cand: GateCandidateSummary): string {
    if (cand.resolutionStatus === 'accepted' || cand.accepted) {
      return 'bg-emerald-100 text-emerald-800 border-emerald-200';
    }
    if (cand.resolutionStatus === 'rejected' || cand.resolutionStatus === 'superseded') {
      return 'bg-gray-100 text-gray-700 border-gray-200';
    }
    return 'bg-amber-100 text-amber-900 border-amber-200';
  }

  public toggleInlineContext(): void {
    const recId = this.recipeId();
    if (!recId) return;
    const nextOpen = !this.isContextAccordionOpen();
    this.isContextAccordionOpen.set(nextOpen);
    if (nextOpen) {
      this.requestContextInspect.emit(recId);
    }
  }

  public onContextModeChange(mode: ContextInspectionMode): void {
    this.contextAccordionMode.set(mode);
    const recId = this.recipeId();
    if (recId && !this.recipeInspection()) {
      this.requestContextInspect.emit(recId);
    }
  }

  public onExpandRecipeOverlay(mode: ContextInspectionMode): void {
    const recId = this.recipeId();
    if (!recId) return;
    this.expandContextOverlay.emit({ recipeId: recId, mode });
  }

  public asMessage(item: ChatItem): MessageChatItem {
    return item as MessageChatItem;
  }

  public asCandidateResolution(item: ChatItem): CandidateResolutionChatItem {
    return resolveEffectiveCandidateResolution(
      item as CandidateResolutionChatItem,
      this.contextItems()
    );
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