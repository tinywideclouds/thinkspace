import {
  Component,
  inject,
  computed,
  signal,
  viewChild,
  viewChildren,
  ElementRef,
  effect,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { EpicFinalAction, EpicFinalResolutionPrompt } from '@org/llm-core-facade';
import { ChatConnectionService } from '@org/llm-state-chat';
import { ScrollViewportComponent } from '../scroll-viewport/scroll-viewport.component';
import { TimelineFacade, Turn } from '../timeline.facade';
import { TimelineSettingsMenuComponent } from '../timeline-settings-menu.component';
import { BlockRouterComponent } from '../blocks/block-router/block-router.component';
import { SkeletonBlockComponent } from '../blocks/skeleton-block.component';
import { TurnGroupComponent } from './turn-group.component';
import { ActionBarComponent } from '../action-bar.component';
import {
  ChatDigestChapterComponent,
  ChatStrategyPromptComponent,
  ChatReviewPromptComponent,
  ChatScaffoldPromptComponent,
  ChatPhaseGatePromptComponent,
} from '@org/llm-ui-core';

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
  imports: [
    CommonModule,
    ScrollViewportComponent,
    BlockRouterComponent,
    SkeletonBlockComponent,
    TurnGroupComponent,
    ActionBarComponent,
    ChatDigestChapterComponent,
    ChatStrategyPromptComponent,
    ChatReviewPromptComponent,
    ChatScaffoldPromptComponent,
    ChatPhaseGatePromptComponent,
    TimelineSettingsMenuComponent,
  ],
  host: { class: 'block h-full w-full' },
  templateUrl: './linear-feed.component.html',
})
export class LinearFeedComponent {
  public facade = inject(TimelineFacade);
  public connection = inject(ChatConnectionService);

  public viewport = viewChild(ScrollViewportComponent);
  public messageBlocks = viewChildren(BlockRouterComponent, { read: ElementRef });
  public turnGroups = viewChildren(TurnGroupComponent, { read: ElementRef });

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

  constructor() {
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
  }

  public onToggleDigestChapter(digestId: string): void {
    this.activeAnchorTurnId = null;
    this.viewport()?.scrollState.set('manual');
    void this.connection.toggleDigestChapter(digestId);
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

  public handleBulkAction(action: 'tag' | 'tombstone' | 'fork'): void {
    console.log(
      `[LinearFeed] Bulk action requested: ${action} on ${this.facade.selectedTurnIds().size} turns.`
    );
    this.facade.toggleEditMode();
  }
}