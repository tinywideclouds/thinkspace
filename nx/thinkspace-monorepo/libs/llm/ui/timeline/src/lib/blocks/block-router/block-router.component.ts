import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import {
  CandidateReviewRequest,
  ChatItem,
  ContextStage,
  EnrichedChatItem,
  FileDeltaChatItem,
  FlowExecutionChatItem,
  MessageChatItem,
  PlanReviewRequest,
  PreviewContext,
} from '@org/llm-domain-chat';
import { normalizeCandidateId } from '@org/llm-domain-workbench';
import {
  ChatFlowCardComponent,
  FlowExecutionItemView,
  FlowFileInspectEvent,
  FlowLiveProgressView,
  FlowMergedFileLink,
  FlowPendingResolutionKind,
} from '@org/llm-ui-chat';
import {
  FileDeltaBlockComponent,
  FileDeltaOpenWorkbenchEvent,
  TimelineFileContentLoader,
} from '../file-delta-block/file-delta-block.component';
import {
  ModelMessageBlockComponent,
  OpenRecipeModalEvent,
  TimelineCachedRecipeLookup,
  TimelineRecipeLoader,
} from '../model-message-block/model-message-block.component';
import { SystemWhisperBlockComponent } from '../system-whisper-block.component';
import {
  ThinkStateTransitionBlockComponent,
  ThinkStateTransitionInspectEvent,
} from '../thinkstate-transition-block.component';
import {
  PromptInlineEditEvent,
  UserMessageBlockComponent,
} from '../user-message-block.component';

export interface TimelineBlockRenderContext {
  rawFeed?: ReadonlyArray<ChatItem>;
  flowStates?: ReadonlyMap<string, FlowLiveProgressView>;
  pendingPlanReview?: PlanReviewRequest | null;
  pendingContextReview?: PreviewContext | null;
  pendingReview?: CandidateReviewRequest | null;
  pendingReviewBranch?: string | null;
  pendingStrategy?: boolean;
  hoveredTag?: string | null;
  selectedTag?: string | null;
  isEditMode?: boolean;
  isFocusMode?: boolean;
  isDebugMode?: boolean;
  unansweredTailPromptId?: string | null;
  isItemDimmed?: (item: ChatItem) => boolean;
  isItemCollapsed?: (item: ChatItem) => boolean;
  loadFileContent?: TimelineFileContentLoader | null;
  getCachedRecipe?: TimelineCachedRecipeLookup | null;
  loadRecipe?: TimelineRecipeLoader | null;
}

const EMPTY_RENDER_CONTEXT: TimelineBlockRenderContext = {};

@Component({
  selector: 'llm-block-router',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    UserMessageBlockComponent,
    ModelMessageBlockComponent,
    SystemWhisperBlockComponent,
    ThinkStateTransitionBlockComponent,
    FileDeltaBlockComponent,
    ChatFlowCardComponent,
  ],
  host: { class: 'block w-full' },
  templateUrl: './block-router.component.html',
})
export class BlockRouterComponent {
  public chatItem = input.required<ChatItem>();
  public renderContext = input<TimelineBlockRenderContext>(EMPTY_RENDER_CONTEXT);

  public tagHover = output<string | null>();
  public tagClick = output<string>();
  public retryRequested = output<string>();
  public inlineEditSaved = output<PromptInlineEditEvent>();
  public forkRequested = output<string>();
  public openRecipeModalRequested = output<OpenRecipeModalEvent>();
  public inspectFlowRequested = output<FlowExecutionItemView>();
  public viewGraphRequested = output<string>();
  public flowFileClicked = output<FlowFileInspectEvent & { sourceRoot?: string }>();
  public approvePlanRequested = output<void>();
  public approveWorkerReviewRequested = output<void>();
  public cancelFlowRequested = output<FlowExecutionItemView>();
  public transitionInspectRequested = output<ThinkStateTransitionInspectEvent>();

  public ctx = computed<TimelineBlockRenderContext>(
    () => this.renderContext() ?? EMPTY_RENDER_CONTEXT
  );

  public isDimmed = computed<boolean>(() =>
    Boolean(this.ctx().isItemDimmed?.(this.chatItem()))
  );

  public isCollapsed = computed<boolean>(() =>
    Boolean(this.ctx().isItemCollapsed?.(this.chatItem()))
  );

  public activeTag = computed<string | null>(
    () => this.ctx().hoveredTag || this.ctx().selectedTag || null
  );

  public isEditMode = computed<boolean>(() => Boolean(this.ctx().isEditMode));
  public isFocusMode = computed<boolean>(() => Boolean(this.ctx().isFocusMode));
  public isDebugMode = computed<boolean>(() => Boolean(this.ctx().isDebugMode));

  public onFileDeltaOpenInWorkbench(ev: FileDeltaOpenWorkbenchEvent): void {
    this.flowFileClicked.emit({
      path: ev.path,
      ref: ev.ref || '',
      ...(ev.sourceRoot ? { sourceRoot: ev.sourceRoot } : {}),
    });
  }

  public isThinkStateTransition(item: ChatItem): boolean {
    return item.metadata?.['event_kind'] === 'thinkstate_transition';
  }

  public hasTransitionPillForPrompt(promptId: string): boolean {
    const feed = this.ctx().rawFeed ?? [];
    if (feed.length === 0 || !promptId) {
      return false;
    }
    return feed.some(
      (n) =>
        n.type === 'system' &&
        n.metadata?.['event_kind'] === 'thinkstate_transition' &&
        n.edges?.['parent_id'] === promptId
    );
  }

  public isPromptUnanswered(promptId: string): boolean {
    const unansweredId = this.ctx().unansweredTailPromptId ?? null;
    return unansweredId !== null && unansweredId === promptId;
  }

  public liveFlowForItem(item: FlowExecutionChatItem): FlowLiveProgressView | undefined {
    return this.ctx().flowStates?.get(item.flowId);
  }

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
    const feed = this.ctx().rawFeed ?? [];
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
    const planReview = this.ctx().pendingPlanReview ?? null;
    if (!planReview || !this.isLatestFlowCard(item, true, true)) {
      return null;
    }
    return planReview;
  }

  public pendingWorkerReviewForItem(item: FlowExecutionChatItem): PreviewContext | null {
    if (!this.isLatestFlowCard(item, false, true)) {
      return null;
    }
    const review = this.ctx().pendingContextReview ?? null;
    return review?.stage === ContextStage.WORKER ? review : null;
  }

  public pendingResolutionForItem(item: FlowExecutionChatItem): FlowPendingResolutionKind {
    if (!this.isLatestFlowCard(item, false, false)) {
      return null;
    }
    const hasReview =
      Boolean(this.ctx().pendingReview) || Boolean(this.ctx().pendingReviewBranch);
    if (hasReview) {
      return 'review';
    }
    if (this.ctx().pendingStrategy) {
      return 'strategy';
    }
    return null;
  }

  public mergedFilesForItem(item: FlowExecutionChatItem): FlowMergedFileLink[] {
    if (item.status !== 'COMPLETED') {
      return [];
    }

    const feed = this.ctx().rawFeed ?? [];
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