import { Component, input, output, computed } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FlowState, FlowExecutionChatItem } from '@org/llm-state-chat';
import {
  EpicGraphPlan,
  FileChangeSummary,
  PlanReviewRequest,
  PreviewContext,
} from '@org/llm-core-facade';

export interface DisplayAgent {
  agentId: string;
  passed: boolean;
  status?: string;
  candidateId?: string;
  files?: FileChangeSummary[];
}

@Component({
  selector: 'llm-chat-flow-card',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './chat-flow-card.component.html',
})
export class ChatFlowCardComponent {
  public item = input.required<FlowExecutionChatItem>();
  public liveFlow = input<FlowState | undefined>();
  public pendingPlanReview = input<PlanReviewRequest | null>(null);
  public pendingWorkerReview = input<PreviewContext | null>(null);

  public inspect = output<FlowExecutionChatItem>();
  public viewGraph = output<string>();
  public approvePlan = output<void>();
  public approveWorkerReview = output<void>();

  public isEpic = computed<boolean>(() => {
    const it = this.item();
    return it.flowId.startsWith('epic-') || it.epicPlan !== undefined;
  });

  public isLive = computed<boolean>(() => {
    return this.item().status === 'RUNNING' && this.liveFlow() !== undefined;
  });

  public displayStatus = computed<string>(() => {
    const live = this.liveFlow();
    return this.isLive() && live ? live.status.toUpperCase() : this.item().status;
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
    const rev = this.pendingWorkerReview();
    if (!rev) return 0;
    return (rev.fileContexts ?? [])
      .filter((f) => f.level === 'injected')
      .reduce((sum, f) => sum + (f.tokenCount || 0), 0);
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
    return pkgs.filter((p) => p.status === 'completed').length;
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
        .map((a) => ({
          agentId: a.agentId,
          passed: a.passed,
          status: a.status,
        }));
    }
    return this.item().agents;
  });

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