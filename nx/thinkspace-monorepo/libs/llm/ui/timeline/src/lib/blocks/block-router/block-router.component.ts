import { Component, input, inject } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ContextStage, PreviewContext } from '@org/llm-core-facade';
import {
  ChatConnectionService,
  ChatItem,
  FlowExecutionChatItem,
  FileDeltaChatItem,
  MessageChatItem,
} from '@org/llm-state-chat';
import { TimelineFacade, EnrichedChatItem } from '../../timeline.facade';
import { UserMessageBlockComponent } from '../user-message-block.component';
import { ModelMessageBlockComponent } from '../model-message-block.component';
import { SystemWhisperBlockComponent } from '../system-whisper-block.component';
import { FileDeltaBlockComponent } from '../file-delta-block/file-delta-block.component';
import { ChatFlowCardComponent } from '@org/llm-ui-core';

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

  public pendingWorkerReviewForItem(item: FlowExecutionChatItem): PreviewContext | null {
    if (item.status !== 'RUNNING' || item.flowId.startsWith('epic-')) {
      return null;
    }
    const rev = this.facade.pendingContextReview?.() ?? null;
    return rev?.stage === ContextStage.WORKER ? rev : null;
  }

  public onQuickApprovePlan(): void {
    this.connection?.submitPlanReviewDecision({
      approved: true,
      reason: 'Approved from timeline card',
    });
  }

  public onQuickApproveWorkerReview(): void {
    const rev = this.facade.pendingContextReview?.() ?? null;
    if (!rev) return;
    const retainedFiles = (rev.fileContexts ?? [])
      .filter((f) => f.level === 'injected')
      .map((f) => f.path);
    const retainedHistory = (rev.recentHistory ?? []).map((_, idx) => idx);
    this.connection?.submitContextApproval(true, retainedFiles, retainedHistory);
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