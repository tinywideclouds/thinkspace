import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  afterNextRender,
  inject,
  input,
  computed,
  signal,
  viewChild,
  viewChildren,
  ElementRef,
  effect,
} from '@angular/core';
import {
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  ModelFallbackRequest,
} from '@org/llm-core-facade';
import { ChatConnectionService, TimelineGapItem } from '@org/llm-state-chat';
import { ScrollViewportComponent } from '../scroll-viewport/scroll-viewport.component';
import { TimelineFacade, Turn, VisibleTimelineBlock } from '../timeline.facade';
import { TimelineSettingsMenuComponent } from '../timeline-settings-menu.component';
import { BlockRouterComponent } from '../blocks/block-router/block-router.component';
import { SkeletonBlockComponent } from '../blocks/skeleton-block.component';
import { TurnGroupComponent } from './turn-group.component';
import { ActionBarComponent, TimelineBulkAction } from '../action-bar.component';
import { TimelineGapBlockComponent } from '../blocks/timeline-gap-block.component';
import { AsideTrackBlockComponent } from '../blocks/aside-track-block.component';
import {
  DigestPinChangeEvent,
  DigestTocDrawerComponent,
} from '../digest-toc-drawer/digest-toc-drawer.component';
import {
  ChatFallbackPromptComponent,
  ChatStrategyPromptComponent,
  ChatReviewPromptComponent,
  ChatScaffoldPromptComponent,
  ChatPhaseGatePromptComponent,
} from '@org/llm-ui-chat';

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
  selector: 'llm-linear-feed',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    ScrollViewportComponent,
    BlockRouterComponent,
    SkeletonBlockComponent,
    TurnGroupComponent,
    ActionBarComponent,
    TimelineGapBlockComponent,
    AsideTrackBlockComponent,
    DigestTocDrawerComponent,
    ChatFallbackPromptComponent,
    ChatStrategyPromptComponent,
    ChatReviewPromptComponent,
    ChatScaffoldPromptComponent,
    ChatPhaseGatePromptComponent,
    TimelineSettingsMenuComponent,
  ],
  host: { class: 'block h-full w-full' },
  templateUrl: './linear-feed.component.html',
  styleUrl: './linear-feed.component.scss',
})
export class LinearFeedComponent {
  private destroyRef = inject(DestroyRef);
  public facade = inject(TimelineFacade);
  public connection = inject(ChatConnectionService);

  /** When true, an outer container hosts the shared <llm-left-drawer> */
  public suppressBuiltinToc = input<boolean>(false);

  public feedRoot = viewChild<DivElementRef>('feedRoot');
  public tocDrawer = viewChild(DigestTocDrawerComponent);
  public viewport = viewChild(ScrollViewportComponent);
  public messageBlocks = viewChildren(BlockRouterComponent, { read: ElementRef });
  public turnGroups = viewChildren(TurnGroupComponent, { read: ElementRef });

  public tocNudgePx = signal<number>(0);
  public isTocOverlappingChat = signal<boolean>(false);

  public renderBlocks = computed<VisibleTimelineBlock[]>(() => {
    const entries = this.facade.visibleEntries?.();
    if (entries) {
      return entries;
    }
    return this.facade.visibleFeed().map((turn) => ({ kind: 'turn' as const, turn }));
  });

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

  public activeTurnStatus(): string | null {
    return this.facade.activeTurnStatus?.() ?? null;
  }

  public pendingModelFallback(): ModelFallbackRequest | null {
    return this.facade.pendingModelFallback?.() ?? null;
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

  public onMainTurnClicked(): void {
    this.facade.switchToMainTrack?.();
  }

  public hasModelBlock(turn: Turn): boolean {
    if (turn.leader.type === 'model') return true;
    return turn.blocks.some((b) => b.type === 'model');
  }

  public onJumpToDigest(digestId: string): void {
    this.activeAnchorTurnId = null;
    if (this.isTocOverlappingChat()) {
      this.facade.isTocOpen.set(false);
    }
    void this.connection.jumpToDigest(digestId);
  }

  public onFillGap(gap: TimelineGapItem): void {
    this.activeAnchorTurnId = null;
    this.viewport()?.scrollState.set('manual');
    void this.connection.fillTimelineGap(gap);
  }

  public onDigestPinChanged(ev: DigestPinChangeEvent): void {
    void this.connection.setDigestPin(ev.digestId, {
      pinUI: ev.pinUI,
      pinContext: ev.pinContext,
    });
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

  public handleBulkAction(action: TimelineBulkAction): void {
    const eventIds = this.facade.resolveSelectedEventIds?.() ?? [];
    if (eventIds.length > 0) {
      if (action === 'pin_ui') {
        void this.connection.setTurnPin?.(eventIds, { pinUI: true });
      } else if (action === 'pin_context') {
        void this.connection.setTurnPin?.(eventIds, { pinUI: true, pinContext: true });
      } else if (action === 'tombstone') {
        void this.connection.tombstoneTurns?.(eventIds);
      } else if (action === 'detach') {
        void this.connection.detachTurns?.(eventIds);
      } else if (action === 'fork') {
        this.connection.forkChat?.(eventIds[eventIds.length - 1]);
      }
    }
    this.facade.toggleEditMode();
  }
}