import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  afterNextRender,
  computed,
  effect,
  inject,
  input,
  signal,
  viewChild,
  viewChildren,
} from '@angular/core';
import { ContainerReadinessStatus } from '@org/llm-domain-thinkspace';
import {
  ChatItem,
  ContextStage,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  FlowRecoveryRequest,
  ModelFallbackRequest,
  TimelineGapItem,
  Turn,
  VisibleTimelineBlock,
} from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import {
  ChatConnectionService,
  ChatSessionCoordinator,
  TimelineFacade,
  TimelineRecipeInspectionMode,
} from '@org/llm-state-chat';
import {
  ChatFallbackPromptComponent,
  ChatFlowRecoveryPromptComponent,
  ChatPhaseGatePromptComponent,
  ChatReviewPromptComponent,
  ChatScaffoldPromptComponent,
  ChatStrategyPromptComponent,
  FlowExecutionItemView,
  FlowFileInspectEvent,
  ScaffoldRequestView,
} from '@org/llm-ui-chat';
import {
  ChatGuideMode,
  ChatWelcomeGuideComponent,
} from '@org/llm-ui-guides';
import {
  ActionBarComponent,
  AsideTrackBlockComponent,
  BlockRouterComponent,
  DigestPinChangeEvent,
  DigestTagsUpdateEvent,
  DigestTocDrawerComponent,
  OpenRecipeModalEvent,
  PromptInlineEditEvent,
  ScrollViewportComponent,
  SkeletonBlockComponent,
  ThinkStateTransitionInspectEvent,
  TimelineBatchTagSubmitEvent,
  TimelineBlockRenderContext,
  TimelineBulkAction,
  TimelineCachedRecipeLookup,
  TimelineFileContentLoader,
  TimelineGapBlockComponent,
  TimelineRecipeLoader,
  TimelineSettingsMenuComponent,
  TrackForkBlockComponent,
  TurnGroupComponent,
} from '@org/llm-ui-timeline';

type DivElementRef = ElementRef<HTMLDivElement>;

function resolveTailItemId(turns: Turn[]): string | null {
  if (turns.length === 0) return null;
  const lastTurn = turns[turns.length - 1];
  if (lastTurn.blocks.length > 0) {
    return lastTurn.blocks[lastTurn.blocks.length - 1].id;
  }
  return lastTurn.leader.id;
}

@Component({
  selector: 'feature-linear-feed',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    ScrollViewportComponent,
    BlockRouterComponent,
    SkeletonBlockComponent,
    TurnGroupComponent,
    ActionBarComponent,
    TimelineGapBlockComponent,
    TrackForkBlockComponent,
    AsideTrackBlockComponent,
    DigestTocDrawerComponent,
    ChatFallbackPromptComponent,
    ChatFlowRecoveryPromptComponent,
    ChatStrategyPromptComponent,
    ChatReviewPromptComponent,
    ChatScaffoldPromptComponent,
    ChatPhaseGatePromptComponent,
    TimelineSettingsMenuComponent,
    ChatWelcomeGuideComponent,
  ],
  host: { class: 'block h-full w-full' },
  templateUrl: './linear-feed.component.html',
})
export class LinearFeedComponent {
  private destroyRef = inject(DestroyRef);
  private workspaceState = inject(ThinkspaceStateService, { optional: true });
  private workbenchService = inject(WorkbenchService, { optional: true });
  public facade = inject(TimelineFacade);
  public connection = inject(ChatConnectionService);
  public coordinator = inject(ChatSessionCoordinator);

  public suppressBuiltinToc = input<boolean>(false);

  public feedRoot = viewChild<DivElementRef>('feedRoot');
  public tocDrawer = viewChild(DigestTocDrawerComponent);
  public viewport = viewChild(ScrollViewportComponent);
  public messageBlocks = viewChildren(BlockRouterComponent, { read: ElementRef });
  public turnGroups = viewChildren(TurnGroupComponent, { read: ElementRef });

  public tocNudgePx = signal<number>(0);
  public isTocOverlappingChat = signal<boolean>(false);

  public isPreparingContainer = computed<boolean>(
    () => Boolean(this.workspaceState?.isPreparingContainer?.())
  );

  public containerReadiness = computed<ContainerReadinessStatus | null>(
    () => this.workspaceState?.containerReadiness?.() ?? null
  );

  public isContainerReadyForPendingScaffold = computed<boolean>(() => {
    const req = this.facade.pendingScaffold();
    const ready = this.containerReadiness();
    if (!req || !ready?.ready) {
      return false;
    }
    return ready.thinkState === req.spec.thinkState;
  });

  public selectedTurnsExistingTags = computed<string[]>(() => {
    const selected = this.facade.selectedTurnIds();
    if (selected.size === 0) {
      return [];
    }
    const seen = new Set<string>();
    const out: string[] = [];
    for (const turn of this.facade.visibleFeed()) {
      if (!selected.has(turn.id)) {
        continue;
      }
      for (const tag of turn.tags || []) {
        if (tag && !seen.has(tag)) {
          seen.add(tag);
          out.push(tag);
        }
      }
    }
    return out;
  });

  private readonly fileLoaderFn: TimelineFileContentLoader = (path, ref) =>
    this.facade.getFileContent(path, ref);

  private readonly cachedRecipeLookupFn: TimelineCachedRecipeLookup = (recipeId, mode) =>
    this.facade.getCachedContextRecipe?.(recipeId, mode) ?? null;

  private readonly recipeLoaderFn: TimelineRecipeLoader = (recipeId, mode) =>
    this.facade.inspectContextRecipe(recipeId, mode);

  private readonly isDimmedFn = (item: ChatItem): boolean =>
    Boolean(this.facade.isItemDimmed?.(item));

  private readonly isCollapsedFn = (item: ChatItem): boolean =>
    Boolean(this.facade.isItemCollapsed?.(item));

  public blockRenderContext = computed<TimelineBlockRenderContext>(() => ({
    rawFeed: this.facade.rawFeed?.() ?? [],
    flowStates: this.facade.flowStates?.(),
    pendingPlanReview: this.facade.pendingPlanReview?.() ?? null,
    pendingContextReview: this.facade.pendingContextReview?.() ?? null,
    pendingReview: this.facade.pendingReview?.() ?? null,
    pendingReviewBranch: this.facade.pendingReviewBranch?.() ?? null,
    pendingStrategy: Boolean(this.facade.pendingStrategy?.()),
    hoveredTag: this.facade.hoveredTag?.() ?? null,
    selectedTag: this.facade.selectedTag?.() ?? null,
    isEditMode: this.facade.isEditMode(),
    isFocusMode: this.facade.isFocusMode(),
    isDebugMode: this.facade.isDebugMode(),
    unansweredTailPromptId: this.facade.unansweredTailPromptId?.() ?? null,
    isItemDimmed: this.isDimmedFn,
    isItemCollapsed: this.isCollapsedFn,
    loadFileContent: this.fileLoaderFn,
    getCachedRecipe: this.cachedRecipeLookupFn,
    loadRecipe: this.recipeLoaderFn,
  }));

  public renderBlocks = computed<VisibleTimelineBlock[]>(() => {
    const entries = this.facade.visibleEntries?.();
    if (entries) {
      return entries;
    }
    return this.facade.visibleFeed().map((turn) => ({ kind: 'turn' as const, turn }));
  });

  public isInitialBooting = computed<boolean>(() => {
    const phase = this.connection.sessionPhase?.() ?? 'ready';
    return (
      phase === 'connecting' ||
      phase === 'resolving_chat' ||
      phase === 'hydrating'
    );
  });

  public showFeedSkeleton = computed<boolean>(
    () =>
      (this.facade.isLoadingHistory() || this.isInitialBooting()) &&
      this.renderBlocks().length === 0
  );

  public showHistoryPaginationPill = computed<boolean>(
    () => this.facade.isLoadingHistory() && this.renderBlocks().length > 0
  );

  public hydrationStatusBanner = computed<string | null>(() => {
    const liveMsg = (this.connection.hydrationStatusMessage?.() || '').trim();
    if (liveMsg) {
      return liveMsg;
    }
    const phase = this.connection.sessionPhase?.() ?? 'ready';
    if (phase === 'connecting') {
      return 'Connecting to ThinkSpace...';
    }
    if (phase === 'resolving_chat') {
      return 'Loading workspace chats...';
    }
    return null;
  });

  public guideOverrideMode = signal<ChatGuideMode | null>(null);

  public isNoChatSelected = computed<boolean>(
    () => (this.connection.sessionPhase?.() ?? 'ready') === 'no_chat'
  );

  public showEmptyChatGuide = computed<boolean>(() => {
    if (this.showFeedSkeleton() || this.isNoChatSelected()) {
      return false;
    }
    if (this.renderBlocks().length > 0) {
      return false;
    }
    const isVisualFilterEmpty =
      this.facade.uiSettings.tagFilterMode() === 'visual' &&
      this.facade.activeTagFilters().size > 0;
    return !isVisualFilterEmpty;
  });

  public chatGuideMode = computed<ChatGuideMode>(() => {
    const override = this.guideOverrideMode();
    if (override !== null) {
      return override;
    }
    const showOnNewSpace = this.facade.uiSettings.showNewSpaceGuide?.() ?? true;
    const chatCount = this.workspaceState?.chats?.()?.length ?? 0;
    return showOnNewSpace && chatCount <= 1 ? 'full' : 'minimal';
  });

  public activeSpaceName = computed<string>(() => {
    const spaceId = this.workspaceState?.activeSpaceId?.() ?? '';
    if (!spaceId) return '';
    const match = this.workspaceState?.spaces?.()?.find((s) => s.id === spaceId);
    return match?.name || spaceId;
  });

  public activeChatName = computed<string>(
    () => this.workspaceState?.activeChat?.()?.name || ''
  );

  public activeThinkState = computed<string>(
    () => this.workspaceState?.activeThinkState?.() || ''
  );

  public activeSourceRoot = computed<string>(
    () => this.workspaceState?.activeChatSourceRoot?.() || 'main'
  );

  public prefetchAnchorElement = computed(() => {
    const blocks = this.messageBlocks();
    const index = this.facade.paginationSettings().prefetchIndex;
    return blocks.length > index ? blocks[index].nativeElement : null;
  });

  public latestFlowFailed = computed<boolean>(() => {
    const turns = this.facade.visibleFeed();
    if (turns.length === 0) return false;
    const latestTurn = turns[turns.length - 1];
    const flowBlock = [...latestTurn.blocks].reverse().find((b) => b.type === 'flow_execution');
    return flowBlock?.type === 'flow_execution' && flowBlock.status === 'FAILED';
  });

  public hasNewMessages = signal<boolean>(false);
  private lastSeenTailItemId: string | null = null;
  private lastSeenTurnId: string | null = null;
  private activeAnchorTurnId: string | null = null;
  private lastHandledScrollNonce = 0;
  private scrollSettleTimer: ReturnType<typeof setTimeout> | null = null;
  private layoutResizeObserver: ResizeObserver | null = null;

  constructor() {
    this.destroyRef.onDestroy(() => {
      if (this.scrollSettleTimer) {
        clearTimeout(this.scrollSettleTimer);
      }
      if (this.layoutResizeObserver) {
        this.layoutResizeObserver.disconnect();
      }
    });

    effect(() => {
      this.workspaceState?.activeChatId?.();
      this.guideOverrideMode.set(null);
    });

    effect(() => {
      this.facade.isTocOpen();
      this.facade.externalLeftDrawerOpen?.();
      this.facade.isFocusMode();
      this.facade.fontScale();
      this.recomputeTocGeometry();
    });

    afterNextRender(() => {
      const rootEl = this.feedRoot()?.nativeElement;
      if (rootEl && typeof ResizeObserver !== 'undefined') {
        this.layoutResizeObserver = new ResizeObserver(() => {
          this.recomputeTocGeometry();
        });
        this.layoutResizeObserver.observe(rootEl);
      }
      this.recomputeTocGeometry();
    });

    effect(() => {
      const turns = this.facade.visibleFeed();
      const groups = this.turnGroups();
      const vp = this.viewport();

      if (!vp || turns.length === 0 || groups.length !== turns.length) return;

      const latestTurn = turns[turns.length - 1];
      if (latestTurn.id === this.lastSeenTurnId) return;

      const isInitialHydration = this.lastSeenTurnId === null;
      this.lastSeenTurnId = latestTurn.id;

      if (isInitialHydration) {
        this.activeAnchorTurnId = null;
        requestAnimationFrame(() => vp.scrollToBottom('instant'));
      } else if (latestTurn.leader.type === 'prompt') {
        this.activeAnchorTurnId = latestTurn.id;
        const latestTurnEl = groups[groups.length - 1].nativeElement as HTMLElement;
        requestAnimationFrame(() => vp.scrollElementToTop(latestTurnEl, 'smooth'));
      } else if (vp.scrollState() === 'auto') {
        this.activeAnchorTurnId = null;
        requestAnimationFrame(() => vp.scrollToBottom('smooth'));
      }
    });

    effect(() => {
      const turns = this.facade.visibleFeed();
      const tailId = resolveTailItemId(turns);
      const vp = this.viewport();

      if (!vp) return;

      if (vp.scrollState() === 'auto') {
        this.lastSeenTailItemId = tailId;
        this.hasNewMessages.set(false);
      } else if (tailId !== null && tailId !== this.lastSeenTailItemId) {
        if (this.lastSeenTailItemId !== null) {
          this.hasNewMessages.set(true);
        }
        this.lastSeenTailItemId = tailId;
      }
    });

    effect(() => {
      const req = this.facade.scrollTargetRequest?.();
      const turns = this.facade.visibleFeed();
      const groups = this.turnGroups();
      const vp = this.viewport();

      if (!req || !vp || req.nonce === this.lastHandledScrollNonce || groups.length !== turns.length) {
        return;
      }

      const turnIdx = turns.findIndex(
        (t) =>
          t.id === req.eventId ||
          t.leader.id === req.eventId ||
          t.blocks.some((b) => b.id === req.eventId)
      );
      if (turnIdx < 0) return;

      this.lastHandledScrollNonce = req.nonce;
      this.activeAnchorTurnId = null;
      vp.scrollState.set('manual');
      this.facade.flashHighlightedEvents?.(req.highlightIds);

      const targetEl = groups[turnIdx].nativeElement as HTMLElement;
      requestAnimationFrame(() => vp.scrollElementToTop(targetEl, 'smooth'));
    });
  }

  public onGuideDismissed(): void {
    this.guideOverrideMode.set('minimal');
  }

  public onGuideDontShowAgain(): void {
    this.facade.uiSettings.setShowNewSpaceGuide?.(false);
    this.guideOverrideMode.set('minimal');
  }

  public onShowGuideRequested(): void {
    this.guideOverrideMode.set('full');
  }

  public activeTurnStatus(): string | null {
    return this.facade.activeTurnStatus?.() ?? null;
  }

  public pendingModelFallback(): ModelFallbackRequest | null {
    return this.facade.pendingModelFallback?.() ?? null;
  }

  public pendingFlowRecovery(): FlowRecoveryRequest | null {
    return this.facade.pendingFlowRecovery?.() ?? null;
  }

  public onScaffoldConfigureRequested(req: ScaffoldRequestView): void {
    if (req.spec.thinkState) {
      void this.workspaceState?.loadScaffoldSpec?.(
        req.spec.thinkState,
        undefined,
        req.spec.sourceRoot
      );
    }
  }

  public onTransitionInspectRequested(ev: ThinkStateTransitionInspectEvent): void {
    if (ev.thinkState) {
      void this.workspaceState?.loadScaffoldSpec?.(
        ev.thinkState,
        undefined,
        ev.sourceRoot
      );
    }
  }

  public onActivatePreparedContainer(): void {
    void this.workspaceState?.activatePreparedContainer?.();
  }

  public onDismissContainerReadiness(): void {
    this.workspaceState?.dismissContainerReadiness?.();
  }

  private isAnyLeftDrawerOpen(): boolean {
    return (
      this.facade.isTocOpen() ||
      Boolean(this.facade.externalLeftDrawerOpen?.())
    );
  }

  public recomputeTocGeometry(): void {
    const isDrawerVisible = this.isAnyLeftDrawerOpen() && !this.facade.isFocusMode();
    if (!isDrawerVisible) {
      this.tocNudgePx.set(0);
      this.isTocOverlappingChat.set(false);
      return;
    }

    const containerEl = this.viewport()?.containerRef()?.nativeElement;
    const wrapperEl = this.viewport()?.contentWrapperRef()?.nativeElement;

    const containerWidth = containerEl?.clientWidth || 0;
    const scale = this.facade.fontScale() / 100;
    const fallbackDrawerWidth = Math.min(352 * scale, containerWidth * 0.85);
    const drawerWidth = this.tocDrawer()?.getPanelWidth() || fallbackDrawerWidth;

    const currentShift = this.tocNudgePx();
    const renderedWrapperWidth = wrapperEl?.offsetWidth || 0;
    const estimatedNaturalWidth = Math.min(containerWidth, Math.round(760 * scale), 1280);
    const naturalTextWidth =
      renderedWrapperWidth > 0 && currentShift === 0
        ? renderedWrapperWidth
        : Math.max(renderedWrapperWidth, estimatedNaturalWidth);

    const freeHorizontalSpace = Math.max(0, containerWidth - naturalTextWidth);
    const nudge = Math.round(Math.min(drawerWidth, freeHorizontalSpace));

    this.tocNudgePx.set(nudge);
    this.isTocOverlappingChat.set(drawerWidth > freeHorizontalSpace + 4);
  }

  public onViewportPointerDown(): void {
    if (this.isAnyLeftDrawerOpen() && this.isTocOverlappingChat()) {
      this.facade.isTocOpen.set(false);
      this.facade.externalLeftDrawerOpen?.set(false);
    }
  }

  public hasModelBlock(turn: Turn): boolean {
    if (turn.leader.type === 'model') return true;
    return turn.blocks.some((b) => b.type === 'model');
  }

  public onBlockRetry(eventId: string): void {
    const rawItems = this.facade.rawFeed?.() ?? [];
    const target = rawItems.find((it) => it.id === eventId);
    if (
      target?.metadata?.['action'] === 'workbench_pipe' &&
      target.metadata['source_uri'] &&
      this.workbenchService?.pipeReferenceToWorkbench
    ) {
      void this.workbenchService
        .pipeReferenceToWorkbench({
          uri: target.metadata['source_uri'],
          command: target.metadata['command'],
          path: target.metadata['target_path'],
          sourceRoot: target.metadata['target_root'],
          recordTurn: true,
          retryEventId: eventId,
        })
        .catch(() => undefined);
      return;
    }

    this.connection.retryTurn?.(eventId);
  }

  public onBlockInlineEdit(ev: PromptInlineEditEvent): void {
    this.connection.inlineEdit?.(ev.eventId, ev.newText);
    if (this.facade.isEditMode()) {
      this.facade.toggleEditMode();
    }
  }

  public onBlockFork(eventId: string): void {
    this.connection.forkChat?.(eventId);
    if (this.facade.isEditMode()) {
      this.facade.toggleEditMode();
    }
  }

  public onOpenRecipeModal(ev: OpenRecipeModalEvent): void {
    const mode: TimelineRecipeInspectionMode = ev.mode === 'sent' ? 'sent' : 'compare';
    this.facade.openRecipeModal?.(ev.inspection, mode);
  }

  public onFlowFileClicked(ev: FlowFileInspectEvent & { sourceRoot?: string }): void {
    this.facade.requestOpenInWorkbench?.(
      ev.path,
      ev.ref || undefined,
      ev.sourceRoot
    );
  }

  public onQuickApprovePlan(): void {
    this.connection.submitPlanReviewDecision?.({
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
    this.connection.submitContextApproval?.(true, retainedFiles, retainedHistory);
  }

  public onCancelFlow(item: FlowExecutionItemView): void {
    const planReview = this.facade.pendingPlanReview?.() ?? null;
    if (planReview && item.flowId.startsWith('epic-') && item.status === 'RUNNING') {
      this.connection.submitPlanReviewDecision?.({
        approved: false,
        reason: 'Cancelled from timeline card',
      });
      return;
    }

    const workerReview = this.facade.pendingContextReview?.() ?? null;
    if (
      workerReview?.stage === ContextStage.WORKER &&
      !item.flowId.startsWith('epic-') &&
      item.status === 'RUNNING'
    ) {
      this.connection.submitContextApproval?.(false);
      return;
    }

    this.connection.cancelTurn?.();
  }

  public onJumpToDigest(digestId: string): void {
    this.activeAnchorTurnId = null;
    if (this.isTocOverlappingChat()) {
      this.facade.isTocOpen.set(false);
    }
    void this.coordinator.jumpToDigest(digestId);
  }

  public onFillGap(gap: TimelineGapItem): void {
    this.activeAnchorTurnId = null;
    if (gap.isTrailing) {
      this.viewport()?.scrollState.set('auto');
      this.connection.loadInitialHistory();
      return;
    }
    this.viewport()?.scrollState.set('manual');
    void this.coordinator.fillTimelineGap(gap);
  }

  public onDigestPinChanged(ev: DigestPinChangeEvent): void {
    void this.coordinator.setDigestPin(ev.digestId, {
      pinUI: ev.pinUI,
      pinContext: ev.pinContext,
    });
  }

  public onDigestTagsUpdated(ev: DigestTagsUpdateEvent): void {
    void this.coordinator.updateDigestTags?.(ev.digestId, ev.tags, true);
  }

  public onReachedBottom(): void {
    const tailId = resolveTailItemId(this.facade.visibleFeed());
    if (tailId) {
      this.facade.reportViewportAnchor?.(tailId);
    }
  }

  public onContentGrowth(): void {
    const vp = this.viewport();
    if (!vp) return;

    const turns = this.facade.visibleFeed();
    const groups = this.turnGroups();
    if (turns.length === 0 || groups.length !== turns.length) return;

    const latestTurn = turns[turns.length - 1];
    if (this.activeAnchorTurnId && latestTurn.id === this.activeAnchorTurnId) {
      const latestTurnEl = groups[groups.length - 1].nativeElement as HTMLElement;
      vp.scrollElementToTop(latestTurnEl, 'instant');
    } else if (vp.scrollState() === 'auto') {
      vp.scrollToBottom('instant');
    }
  }

  public onUserScrolled(): void {
    this.activeAnchorTurnId = null;
    if (this.scrollSettleTimer) {
      clearTimeout(this.scrollSettleTimer);
    }
    this.scrollSettleTimer = setTimeout(() => {
      this.scrollSettleTimer = null;
      const vp = this.viewport();
      const container = vp?.containerRef()?.nativeElement;
      const turns = this.facade.visibleFeed();
      const groups = this.turnGroups();
      if (!container || turns.length === 0 || groups.length !== turns.length) return;

      const viewMid = container.scrollTop + container.clientHeight / 2;
      let closestIdx = turns.length - 1;
      let bestDist = Number.POSITIVE_INFINITY;
      for (let i = 0; i < groups.length; i++) {
        const el = groups[i].nativeElement as HTMLElement;
        const center = el.offsetTop + el.offsetHeight / 2;
        const dist = Math.abs(center - viewMid);
        if (dist < bestDist) {
          bestDist = dist;
          closestIdx = i;
        }
      }
      this.facade.reportViewportAnchor?.(turns[closestIdx].leader.id);
    }, 280);
  }

  public onEpicFinalResolution(
    epicFinal: EpicFinalResolutionPrompt,
    action: EpicFinalAction
  ): void {
    this.connection.submitEpicFinalResolution(action);
    if (action === 'manual_review' && epicFinal.epicFlowId) {
      this.facade.viewGraph(epicFinal.epicFlowId);
    }
  }

  public onBatchTagsSubmitted(ev: TimelineBatchTagSubmitEvent): void {
    const eventIds = this.facade.resolveSelectedEventIds?.() ?? [];
    if (eventIds.length > 0 && this.coordinator.batchUpdateTurnTags) {
      void this.coordinator.batchUpdateTurnTags({
        eventIds,
        ...(ev.addTags && ev.addTags.length > 0 ? { addTags: ev.addTags } : {}),
        ...(ev.removeTags && ev.removeTags.length > 0 ? { removeTags: ev.removeTags } : {}),
        ...(ev.replaceTags !== undefined ? { replaceTags: ev.replaceTags } : {}),
        ...(ev.clearExisting ? { clearExisting: true } : {}),
      });
    }
    this.facade.toggleEditMode();
  }

  public handleBulkAction(action: TimelineBulkAction): void {
    if (action === 'tag') {
      return;
    }
    const eventIds = this.facade.resolveSelectedEventIds?.() ?? [];
    if (eventIds.length > 0) {
      if (action === 'pin_ui') {
        void this.coordinator.setTurnPin(eventIds, { pinUI: true });
      } else if (action === 'pin_context') {
        void this.coordinator.setTurnPin(eventIds, { pinUI: true, pinContext: true });
      } else if (action === 'tombstone') {
        void this.coordinator.tombstoneTurns(eventIds);
      } else if (action === 'detach') {
        void this.coordinator.detachTurns(eventIds);
      } else if (action === 'fork') {
        this.connection.forkChat?.(eventIds[eventIds.length - 1]);
      }
    }
    this.facade.toggleEditMode();
  }
}