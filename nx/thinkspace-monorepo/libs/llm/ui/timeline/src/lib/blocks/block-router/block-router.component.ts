import { Component, input, inject } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ContextStage, PlanReviewRequest, PreviewContext } from '@org/llm-core-facade';
import {
  ChatConnectionService,
  ChatItem,
  FlowExecutionChatItem,
  FileDeltaChatItem,
  MessageChatItem,
} from '@org/llm-state-chat';
import { TimelineFacade, EnrichedChatItem } from '../../timeline.facade';
import { UserMessageBlockComponent } from '../user-message-block.component';
import { ModelMessageBlockComponent } from '../model-message-block/model-message-block.component';
import { SystemWhisperBlockComponent } from '../system-whisper-block.component';
import { FileDeltaBlockComponent } from '../file-delta-block/file-delta-block.component';
import { ChatFlowCardComponent } from '@org/llm-ui-chat';

@Component({
  selector: 'llm-block-router',
  standalone: true,
  imports: [
    CommonModule,
    UserMessageBlockComponent,
    ModelMessageBlockComponent,
    SystemWhisperBlockComponent,
    FileDeltaBlockComponent,
    ChatFlowCardComponent,
  ],
  host: { class: 'block w-full' },
  templateUrl: './block-router.component.html',
})
export class BlockRouterComponent {
  public chatItem = input.required<ChatItem>();
  public facade = inject(TimelineFacade);
  private connection = inject(ChatConnectionService, { optional: true });

  private isLatestRunningFlowCard(item: FlowExecutionChatItem, wantEpic: boolean): boolean {
    if (item.status !== 'RUNNING' || item.flowId.startsWith('epic-') !== wantEpic) {
      return false;
    }
    const feed = this.facade.rawFeed?.() ?? [];
    for (let i = feed.length - 1; i >= 0; i--) {
      const candidate = feed[i];
      if (
        candidate.type === 'flow_execution' &&
        candidate.status === 'RUNNING' &&
        candidate.flowId.startsWith('epic-') === wantEpic
      ) {
        return candidate.id === item.id;
      }
    }
    return true;
  }

  public pendingPlanReviewForItem(item: FlowExecutionChatItem): PlanReviewRequest | null {
    const planReview = this.facade.pendingPlanReview?.() ?? null;
    if (!planReview || !this.isLatestRunningFlowCard(item, true)) {
      return null;
    }
    return planReview;
  }

  public pendingWorkerReviewForItem(item: FlowExecutionChatItem): PreviewContext | null {
    if (!this.isLatestRunningFlowCard(item, false)) {
      return null;
    }
    const review = this.facade.pendingContextReview?.() ?? null;
    return review?.stage === ContextStage.WORKER ? review : null;
  }

  public onQuickApprovePlan(): void {
    this.connection?.submitPlanReviewDecision({
      approved: true,
      reason: 'Approved from timeline card',
    });
  }

  public onQuickApproveWorkerReview(): void {
    const review = this.facade.pendingContextReview?.() ?? null;
    if (!review) return;
    const activeStagePlan = this.facade.activeFlowStagePlan?.() ?? null;
    const retainedFiles = activeStagePlan
      ? activeStagePlan.retainedFilePaths
      : (review.fileContexts ?? [])
          .filter((fileItem) => fileItem.level === 'injected')
          .map((fileItem) => fileItem.path);
    const retainedHistory = (review.recentHistory ?? []).map((_, idx) => idx);
    this.connection?.submitContextApproval(true, retainedFiles, retainedHistory);
  }

  public onCancelFlow(item: FlowExecutionChatItem): void {
    if (this.pendingPlanReviewForItem(item)) {
      this.connection?.submitPlanReviewDecision({
        approved: false,
        reason: 'Cancelled from timeline card',
      });
      return;
    }
    if (this.pendingWorkerReviewForItem(item)) {
      this.connection?.submitContextApproval(false);
      return;
    }
    this.connection?.cancelTurn?.();
  }

  public asFlowExecution(item: ChatItem): FlowExecutionChatItem {
    return item as FlowExecutionChatItem;
  }

  public asFileDelta(item: ChatItem): FileDeltaChatItem {
    return item as FileDeltaChatItem;
  }

  public asEnrichedModel(item: ChatItem): EnrichedChatItem {
    return item as EnrichedChatItem;
  }

  public asPrompt(item: ChatItem): MessageChatItem {
    return item as MessageChatItem;
  }
}