import { ChangeDetectionStrategy, Component, inject, input } from '@angular/core';
import { ContextStage, PlanReviewRequest, PreviewContext } from '@org/llm-core-facade';
import {
  ChatConnectionService,
  ChatItem,
  FlowExecutionChatItem,
  FileDeltaChatItem,
  MessageChatItem,
  normalizeCandidateId,
} from '@org/llm-state-chat';
import { TimelineFacade, EnrichedChatItem } from '../../timeline.facade';
import { UserMessageBlockComponent } from '../user-message-block.component';
import { ModelMessageBlockComponent } from '../model-message-block/model-message-block.component';
import { SystemWhisperBlockComponent } from '../system-whisper-block.component';
import { FileDeltaBlockComponent } from '../file-delta-block/file-delta-block.component';
import {
  ChatFlowCardComponent,
  FlowExecutionItemView,
  FlowFileInspectEvent,
  FlowMergedFileLink,
  FlowPendingResolutionKind,
} from '@org/llm-ui-chat';

@Component({
  selector: 'llm-block-router',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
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

  private isLatestFlowCard(
    item: FlowExecutionChatItem,
    wantEpic: boolean,
    requireRunning: boolean
  ): boolean {
    if (item.flowId.startsWith('epic-') !== wantEpic) {
      return false;
    }
    if (requireRunning && item.status !== 'RUNNING') {
      return false;
    }
    const feed = this.facade.rawFeed?.() ?? [];
    for (let i = feed.length - 1; i >= 0; i--) {
      const candidate = feed[i];
      if (
        candidate.type === 'flow_execution' &&
        candidate.flowId.startsWith('epic-') === wantEpic &&
        (!requireRunning || candidate.status === 'RUNNING')
      ) {
        return candidate.id === item.id;
      }
    }
    return true;
  }

  public pendingPlanReviewForItem(item: FlowExecutionChatItem): PlanReviewRequest | null {
    const planReview = this.facade.pendingPlanReview?.() ?? null;
    if (!planReview || !this.isLatestFlowCard(item, true, true)) {
      return null;
    }
    return planReview;
  }

  public pendingWorkerReviewForItem(item: FlowExecutionChatItem): PreviewContext | null {
    if (!this.isLatestFlowCard(item, false, true)) {
      return null;
    }
    const review = this.facade.pendingContextReview?.() ?? null;
    return review?.stage === ContextStage.WORKER ? review : null;
  }

  public pendingResolutionForItem(item: FlowExecutionChatItem): FlowPendingResolutionKind {
    if (!this.isLatestFlowCard(item, false, false)) {
      return null;
    }
    const hasReview =
      Boolean(this.facade.pendingReview?.()) ||
      Boolean(this.facade.pendingReviewBranch?.());
    if (hasReview) {
      return 'review';
    }
    if (this.facade.pendingStrategy?.()) {
      return 'strategy';
    }
    return null;
  }

  public mergedFilesForItem(item: FlowExecutionChatItem): FlowMergedFileLink[] {
    if (item.status !== 'COMPLETED') {
      return [];
    }

    const feed = this.facade.rawFeed?.() ?? [];
    const agentCandIds = new Set(
      (item.agents ?? [])
        .map((a) => (a.candidateId ? normalizeCandidateId(a.candidateId) : ''))
        .filter(Boolean)
    );

    const byPath = new Map<string, FlowMergedFileLink>();

    for (const node of feed) {
      if (node.type !== 'candidate_resolution') continue;
      if (!node.accepted && node.resolutionStatus !== 'accepted') continue;
      const normCand = normalizeCandidateId(node.candidateId || '');
      if (!normCand) continue;
      const belongsToFlow =
        agentCandIds.has(normCand) || (Boolean(item.flowId) && normCand.includes(item.flowId));
      if (!belongsToFlow) continue;

      const ref = node.targetRef || `proposal-${normCand}`;
      for (const f of node.files ?? []) {
        if (!f.path || byPath.has(f.path)) continue;
        byPath.set(f.path, {
          path: f.path,
          status: f.status || 'modified',
          additions: f.additions ?? 0,
          deletions: f.deletions ?? 0,
          ref,
        });
      }
    }

    if (byPath.size === 0) {
      for (const ag of item.agents ?? []) {
        if (!ag.passed || !ag.files?.length) continue;
        const normCand = ag.candidateId ? normalizeCandidateId(ag.candidateId) : '';
        const ref = normCand ? `proposal-${normCand}` : ag.targetRef || 'main';
        for (const f of ag.files) {
          if (!f.path || byPath.has(f.path)) continue;
          byPath.set(f.path, {
            path: f.path,
            status: f.status || 'modified',
            additions: f.additions ?? 0,
            deletions: f.deletions ?? 0,
            ref,
          });
        }
      }
    }

    return Array.from(byPath.values());
  }

  public onFlowFileClicked(ev: FlowFileInspectEvent): void {
    this.facade.requestOpenInWorkbench?.(ev.path, ev.ref);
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

  public onCancelFlow(item: FlowExecutionItemView): void {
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