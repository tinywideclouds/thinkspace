import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
  signal,
} from '@angular/core';
import {
  AgentRecord,
  EpicGraphPlan,
  FlowExecutionGraphEvent,
  PlanReviewRequest,
  PreviewContext,
} from '@org/llm-domain-chat';
import { FileChangeSummary } from '@org/llm-domain-workbench';

export type FlowPendingResolutionKind = 'strategy' | 'review' | null;

export interface FlowExecutionItemView {
  id: string;
  type: 'flow_execution';
  timestamp: Temporal.Instant;
  tombstoned: boolean;
  tags?: string[];
  metadata?: Record<string, string>;
  edges?: Record<string, string>;
  content: string;
  flowId: string;
  taskId: string;
  task: string;
  status: FlowExecutionGraphEvent['status'];
  error: string;
  agents: AgentRecord[];
  epicPlan?: EpicGraphPlan;
}

export interface LiveFlowAgentView {
  agentId: string;
  agentIndex: number;
  status: string;
  passed: boolean;
}

export interface LiveFlowView {
  flowId: string;
  status: 'running' | 'completed' | string;
  agents: ReadonlyMap<string, LiveFlowAgentView>;
}

export type FlowLiveProgressView = LiveFlowView;

export interface DisplayAgent {
  agentId: string;
  passed: boolean;
  status?: string;
  candidateId?: string;
  files?: FileChangeSummary[];
}

export interface FlowMergedFileLink {
  path: string;
  status: string;
  additions: number;
  deletions: number;
  ref: string;
}

export interface FlowFileInspectEvent {
  path: string;
  ref: string;
}

@Component({
  selector: 'llm-chat-flow-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-flow-card.component.html',
})
export class ChatFlowCardComponent {
  public item = input.required<FlowExecutionItemView>();
  public liveFlow = input<LiveFlowView | undefined>();
  public pendingPlanReview = input<PlanReviewRequest | null>(null);
  public pendingWorkerReview = input<PreviewContext | null>(null);
  public pendingResolution = input<FlowPendingResolutionKind>(null);
  public mergedFiles = input<FlowMergedFileLink[]>([]);

  public inspect = output<FlowExecutionItemView>();
  public viewGraph = output<string>();
  public approvePlan = output<void>();
  public approveWorkerReview = output<void>();
  public cancelFlow = output<FlowExecutionItemView>();
  public fileClicked = output<FlowFileInspectEvent>();

  public isFilesDrawerOpen = signal<boolean>(false);

  public isEpic = computed<boolean>(() => {
    const currentItem = this.item();
    return currentItem.flowId.startsWith('epic-') || currentItem.epicPlan !== undefined;
  });

  public isLive = computed<boolean>(() => {
    return this.item().status === 'RUNNING' && this.liveFlow() !== undefined;
  });

  public displayStatus = computed<string>(() => {
    const live = this.liveFlow();
    return this.isLive() && live ? live.status.toUpperCase() : this.item().status;
  });

  public isAwaitingHumanResolution = computed<boolean>(
    () => !this.isEpic() && this.pendingResolution() !== null
  );

  public displayContent = computed<string>(() => {
    const raw = (this.item().content || '').trim();
    if (this.isAwaitingHumanResolution() && (!raw || raw === 'Flow completed.')) {
      return this.pendingResolution() === 'review'
        ? 'Candidate branch ready — awaiting merge or reject decision.'
        : 'Sub-agent branches finished — select a Fan-In strategy below.';
    }
    return this.item().content;
  });

  public isEpicAwaitingApproval = computed<boolean>(() => {
    if (!this.isEpic() || this.displayStatus() !== 'RUNNING') return false;
    if (this.pendingPlanReview() !== null) return true;
    const text = (this.item().content || '').toLowerCase();
    return text.includes('ready for approval') || text.includes('awaiting blueprint');
  });

  public isFlowAwaitingBlueprintReview = computed<boolean>(() => {
    if (this.isEpic() || this.displayStatus() !== 'RUNNING') return false;
    if (this.pendingWorkerReview() !== null) return true;
    const text = (this.item().content || '').toLowerCase();
    return text.includes('awaiting blueprint') || text.includes('context review');
  });

  public isAwaitingAnyBlueprintApproval = computed<boolean>(() => {
    return this.isEpicAwaitingApproval() || this.isFlowAwaitingBlueprintReview();
  });

  public workerContextTokens = computed<number>(() => {
    const workerReview = this.pendingWorkerReview();
    if (!workerReview) return 0;
    return (workerReview.fileContexts ?? [])
      .filter((fileItem) => fileItem.level === 'injected')
      .reduce((sum, fileItem) => sum + (fileItem.tokenCount || 0), 0);
  });

  public effectivePlan = computed<EpicGraphPlan | undefined>(() => {
    const review = this.pendingPlanReview();
    if (this.isEpicAwaitingApproval() && review?.plan) {
      return review.plan;
    }
    return this.item().epicPlan;
  });

  public totalPackages = computed<number>(() => {
    return this.effectivePlan()?.packages.length ?? 0;
  });

  public completedPackages = computed<number>(() => {
    const pkgs = this.effectivePlan()?.packages ?? [];
    return pkgs.filter((pkg) => pkg.status === 'completed').length;
  });

  public isEpicAwaitingFinalReview = computed<boolean>(() => {
    if (!this.isEpic() || this.displayStatus() !== 'RUNNING' || this.isEpicAwaitingApproval()) {
      return false;
    }
    const total = this.totalPackages();
    if (total > 0 && this.completedPackages() === total) {
      return true;
    }
    const text = (this.item().content || '').toLowerCase();
    return text.includes('all waves verified') || text.includes('awaiting final resolution');
  });

  public isPreparingEpic = computed<boolean>(() => {
    return (
      this.isEpic() &&
      this.displayStatus() === 'RUNNING' &&
      !this.isEpicAwaitingApproval() &&
      this.totalPackages() === 0
    );
  });

  public displayAgents = computed<DisplayAgent[]>(() => {
    const live = this.liveFlow();
    if (this.isLive() && live) {
      return Array.from(live.agents.values())
        .sort((a, b) => a.agentIndex - b.agentIndex)
        .map((agent) => ({
          agentId: agent.agentId,
          passed: agent.passed,
          status: agent.status,
        }));
    }
    return this.item().agents;
  });

  public plannedBranchCount = computed<number>(() => {
    const agentCount = this.displayAgents().length;
    if (agentCount > 0) {
      return agentCount;
    }
    const previewCount = this.pendingWorkerReview()?.recentHistory?.length ?? 0;
    return previewCount > 0 ? previewCount : 1;
  });

  public toggleFilesDrawer(): void {
    this.isFilesDrawerOpen.update((open) => !open);
  }

  public onQuickLaunch(): void {
    if (this.isEpicAwaitingApproval()) {
      this.approvePlan.emit();
      return;
    }
    if (this.isFlowAwaitingBlueprintReview()) {
      this.approveWorkerReview.emit();
    }
  }
}