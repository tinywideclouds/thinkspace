import { DestroyRef, Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import {
  AsideTrackResolution,
  AsideTrackViewModel,
  BranchForkChatItem,
  BranchJoinChatItem,
  BranchJoinMode,
  ChatItem,
  ContextRecipeComparison,
  EnrichedChatItem,
  FlowExecutionChatItem,
  TimelineGapItem,
  TocDigestEntry,
  TrackForkViewModel,
  Turn,
  VisibleTimelineBlock,
  buildTocDigestEntries,
  bundleSegmentItemsIntoTurns,
  enrichSegmentItems,
  mergeUniqueStrings,
  resolveInheritedTagsForItem,
  resolveTurnTailNodeId,
  turnContainsEventId,
} from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import { AsideStore } from './aside.store';
import { ChatConnectionService } from './chat-connection.service';
import { CognitiveStore } from './cognitive.store';
import { FlowStore } from './flow.store';
import { TimelineStore } from './timeline.store';
import { UiSettingsService } from './ui-settings.service';

export type {
  AsideTrackResolution,
  AsideTrackViewModel,
  EnrichedChatItem,
  TocDigestEntry,
  TrackForkViewModel,
  Turn,
  VisibleTimelineBlock,
};
export { resolveTurnTailNodeId };

export const TIMELINE_FONT_SCALE_STORAGE_KEY = 'llm.timeline.fontScale';
export const MIN_TIMELINE_FONT_SCALE = 80;
export const MAX_TIMELINE_FONT_SCALE = 150;
export const TIMELINE_FONT_SCALE_STEP = 10;
export const DEFAULT_TIMELINE_FONT_SCALE = 100;

export type TimelineViewMode = 'linear' | 'cognitive';
export type TimelineRecipeInspectionMode = 'compare' | 'sent';

export interface WorkbenchOpenRequest {
  path: string;
  ref?: string;
  sourceRoot?: string;
  nonce: number;
}

type StringSet = Set<string>;
const PENDING_ASIDE_PLACEHOLDER_BRANCH = '__pending_aside__';

function findForkAnchorIndex(
  blocks: ReadonlyArray<VisibleTimelineBlock>,
  forkPointId: string
): number {
  if (!forkPointId) {
    return -1;
  }
  for (let j = blocks.length - 1; j >= 0; j--) {
    const blk = blocks[j];
    if (blk.kind === 'turn' && turnContainsEventId(blk.turn, forkPointId)) {
      return j;
    }
  }
  return -2;
}

function extractParallelMainTurnsFrom(
  blocks: VisibleTimelineBlock[],
  startIdx: number
): Turn[] {
  if (startIdx < 0 || startIdx >= blocks.length) {
    return [];
  }
  const tailSlice = blocks.slice(startIdx);
  if (tailSlice.some((b) => b.kind === 'gap')) {
    return [];
  }
  const extractedTurns: Turn[] = [];
  const keptNonTurnBlocks: VisibleTimelineBlock[] = [];
  for (const blk of tailSlice) {
    if (blk.kind === 'turn') {
      extractedTurns.push(blk.turn);
    } else {
      keptNonTurnBlocks.push(blk);
    }
  }
  if (extractedTurns.length === 0) {
    return [];
  }
  blocks.splice(startIdx, blocks.length - startIdx, ...keptNonTurnBlocks);
  return extractedTurns;
}

@Injectable({ providedIn: 'root' })
export class TimelineFacade {
  private destroyRef = inject(DestroyRef);
  private domainTimeline = inject(TimelineStore);
  private asideStore = inject(AsideStore);
  private flow = inject(FlowStore);
  private cognitive = inject(CognitiveStore);
  private thinkspaceState = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);
  private connection = inject(ChatConnectionService);
  public uiSettings = inject(UiSettingsService);

  public activeSpaceId = this.thinkspaceState.activeSpaceId;
  public activeChatId = this.thinkspaceState.activeChatId;
  public activeProjectionId = this.domainTimeline.activeProjectionId;

  public viewMode = signal<TimelineViewMode>('linear');
  public isDebugMode = signal<boolean>(false);
  public isEditMode = signal<boolean>(false);
  public isTocOpen = signal<boolean>(false);
  public externalLeftDrawerOpen = signal<boolean>(false);
  public highlightedEventIds = signal<StringSet>(new Set());
  public workbenchOpenRequest = signal<WorkbenchOpenRequest | null>(null);

  public hoveredTag = signal<string | null>(null);
  public selectedTag = signal<string | null>(null);

  public selectedTurnIds = signal<StringSet>(new Set());
  public activeTagFilters = signal<StringSet>(new Set());

  public modalRecipeInspection = signal<ContextRecipeComparison | null>(null);
  public modalRecipeMode = signal<TimelineRecipeInspectionMode>('compare');

  public flowStates = this.flow.flowStates;
  public rawFeed = this.domainTimeline.coreChat;
  public activeDigests = this.cognitive.activeDigests;

  public activeFocus = this.cognitive.activeFocus;
  public activeTagState = this.cognitive.activeTagState;
  public tagWarmTurns = this.cognitive.tagWarmTurns;

  public scrollTargetRequest = this.domainTimeline.scrollTargetRequest;

  public isLoadingHistory = this.domainTimeline.isLoadingHistory;
  public paginationSettings = this.uiSettings.pagination;

  public inspectedFlow = this.flow.inspectedFlow;
  public inspectedGraphId = this.flow.inspectedGraphId;
  public pendingContextReview = this.cognitive.pendingContextReview;
  public activeFlowStagePlan = this.cognitive.activeFlowStagePlan;
  public pendingStrategy = this.cognitive.pendingStrategy;
  public pendingStrategyCanChallenge = this.cognitive.pendingStrategyCanChallenge;
  public pendingStrategyCanMerge = this.cognitive.pendingStrategyCanMerge;
  public pendingReview = this.cognitive.pendingReview;
  public pendingReviewBranch = this.cognitive.pendingReviewBranch;
  public pendingScaffold = this.cognitive.pendingScaffold;
  public pendingPhaseGate = this.cognitive.pendingPhaseGate;
  public pendingPlanReview = this.cognitive.pendingPlanReview;
  public pendingEpicFinalResolution = this.cognitive.pendingEpicFinalResolution;
  public pendingModelFallback = this.cognitive.pendingModelFallback;
  public pendingFlowRecovery = this.cognitive.pendingFlowRecovery;

  public hasMoreDigests = computed<boolean>(() => this.cognitive.hasMoreDigests());
  public isLoadingMoreDigests = computed<boolean>(() => this.cognitive.isLoadingMoreDigests());
  public isFocusMode = computed<boolean>(() => this.uiSettings.isFocusMode());

  public readonly minFontScale = MIN_TIMELINE_FONT_SCALE;
  public readonly maxFontScale = MAX_TIMELINE_FONT_SCALE;
  public fontScale = signal<number>(this.loadInitialFontScale());

  private highlightClearTimer: ReturnType<typeof setTimeout> | null = null;
  private workbenchOpenNonce = 0;

  constructor() {
    effect(() => {
      if (this.isTocOpen()) {
        untracked(() => this.externalLeftDrawerOpen.set(false));
      }
    });

    this.destroyRef.onDestroy(() => {
      if (this.highlightClearTimer) {
        clearTimeout(this.highlightClearTimer);
      }
    });
  }

  private readMainTurnActive(): boolean {
    return this.connection.isMainTurnActive?.() ?? this.connection.isTurnRunning();
  }

  private readMainAwaitingGate(): boolean {
    return Boolean(this.connection.isMainAwaitingGate?.());
  }

  public setFocusMode(enabled: boolean): void {
    this.uiSettings.isFocusMode.set(enabled);
    if (enabled) {
      this.viewMode.set('linear');
      this.isTocOpen.set(false);
      this.externalLeftDrawerOpen.set(false);
      if (this.isEditMode()) {
        this.toggleEditMode();
      }
    }
  }

  public toggleFocusMode(): void {
    this.setFocusMode(!this.isFocusMode());
  }

  public requestOpenInWorkbench(
    path: string,
    ref?: string,
    sourceRoot?: string
  ): void {
    if (!path) return;
    const effectiveRoot =
      (sourceRoot || this.thinkspaceState.activeChatSourceRoot?.() || '').trim() ||
      undefined;
    this.workbenchOpenNonce++;
    this.workbenchOpenRequest.set({
      path,
      ref,
      ...(effectiveRoot ? { sourceRoot: effectiveRoot } : {}),
      nonce: this.workbenchOpenNonce,
    });
  }

  public increaseFontScale(): void {
    this.setFontScale(this.fontScale() + TIMELINE_FONT_SCALE_STEP);
  }

  public decreaseFontScale(): void {
    this.setFontScale(this.fontScale() - TIMELINE_FONT_SCALE_STEP);
  }

  public resetFontScale(): void {
    this.setFontScale(DEFAULT_TIMELINE_FONT_SCALE);
  }

  private setFontScale(next: number): void {
    const clamped = Math.min(
      MAX_TIMELINE_FONT_SCALE,
      Math.max(MIN_TIMELINE_FONT_SCALE, next)
    );
    this.fontScale.set(clamped);
    try {
      globalThis.localStorage?.setItem(
        TIMELINE_FONT_SCALE_STORAGE_KEY,
        String(clamped)
      );
    } catch (error) {
      console.warn('[TimelineFacade] Failed saving fontScale to localStorage:', error);
    }
  }

  private loadInitialFontScale(): number {
    try {
      const raw = globalThis.localStorage?.getItem(TIMELINE_FONT_SCALE_STORAGE_KEY);
      if (!raw) return DEFAULT_TIMELINE_FONT_SCALE;
      const parsed = Number.parseInt(raw, 10);
      if (Number.isNaN(parsed)) return DEFAULT_TIMELINE_FONT_SCALE;
      return Math.min(
        MAX_TIMELINE_FONT_SCALE,
        Math.max(MIN_TIMELINE_FONT_SCALE, parsed)
      );
    } catch (error) {
      console.warn('[TimelineFacade] Failed reading fontScale from localStorage:', error);
      return DEFAULT_TIMELINE_FONT_SCALE;
    }
  }

  public committedHudTags = computed<StringSet>(() => {
    const set = new Set<string>();
    const focus = this.activeFocus();
    for (const t of focus?.primaryFocus || []) set.add(t);
    for (const t of focus?.relatedContext || []) set.add(t);
    for (const t of this.activeTagFilters()) set.add(t);
    const sel = this.selectedTag();
    if (sel) set.add(sel);
    return set;
  });

  public tocEntries = computed<TocDigestEntry[]>(() =>
    buildTocDigestEntries({
      chapters: this.cognitive.digestChapters(),
      expandedIds: this.cognitive.expandedDigestIds(),
      loadingIds: this.cognitive.loadingDigestIds(),
      pinnedUiIds: this.cognitive.pinnedDigestUiIds(),
      hudTags: this.committedHudTags(),
      hoveredTag: this.hoveredTag(),
      hasMoreDigests: this.hasMoreDigests(),
    })
  );

  public pinnedTocEntries = computed<TocDigestEntry[]>(() =>
    this.tocEntries().filter((e) => e.pinnedUI)
  );

  public hudRelevantTocEntries = computed<TocDigestEntry[]>(() => {
    const followHud = this.uiSettings.tocFollowHud();
    const hudTags = this.committedHudTags();
    const unpinned = this.tocEntries().filter((e) => !e.pinnedUI);
    if (!followHud || hudTags.size === 0) {
      return unpinned;
    }
    return unpinned.filter((e) => e.matchesHud);
  });

  public otherTocEntries = computed<TocDigestEntry[]>(() => {
    const followHud = this.uiSettings.tocFollowHud();
    const hudTags = this.committedHudTags();
    if (!followHud || hudTags.size === 0) {
      return [];
    }
    return this.tocEntries().filter((e) => !e.pinnedUI && !e.matchesHud);
  });

  public enhancedFeed = computed<EnrichedChatItem[]>(() =>
    enrichSegmentItems(this.rawFeed(), this.cognitive.eventInheritedTags())
  );

  private buildAsideTrackViewModel(params: {
    asideBranch: string;
    forkPointId: string;
    parallelMainTurns: Turn[];
    canObserveLiveMain: boolean;
    resolution: AsideTrackResolution;
    createdDuringMainTurn: boolean;
    summaryText: string;
    digestId?: string;
    inheritedTagsMap: ReadonlyMap<string, string[]>;
    pinnedUiSet: ReadonlySet<string>;
  }): AsideTrackViewModel {
    const isPendingPlaceholder = params.asideBranch === PENDING_ASIDE_PLACEHOLDER_BRANCH;
    const asideItems = isPendingPlaceholder
      ? []
      : this.asideStore.getAsideItemsForBranch(params.asideBranch, params.forkPointId);
    const asideTurns = bundleSegmentItemsIntoTurns(
      asideItems,
      params.inheritedTagsMap,
      params.pinnedUiSet
    );

    const expanded = isPendingPlaceholder
      ? true
      : this.asideStore.expandedAsideBranch() === params.asideBranch;
    const isActiveAside = isPendingPlaceholder
      ? true
      : this.asideStore.activeAsideBranch() === params.asideBranch;

    const mainActiveOnServer = this.readMainTurnActive();
    const mainAwaitingGate = this.readMainAwaitingGate();
    const isMainRunningHere = params.canObserveLiveMain && mainActiveOnServer;

    const branchRunningOnServer =
      !isPendingPlaceholder &&
      Boolean(this.asideStore.isBranchRunning?.(params.asideBranch));
    const isAsideRunning =
      branchRunningOnServer ||
      (isActiveAside &&
        (this.asideStore.isAsideTurnRunning() || Boolean(this.asideStore.isStartingAside?.())));

    const isLoadingSubGraph =
      !isPendingPlaceholder &&
      Boolean(this.asideStore.isBranchSubGraphLoading?.(params.asideBranch));

    let mainActivityLabel: string | null = null;
    if (isMainRunningHere) {
      mainActivityLabel = mainAwaitingGate
        ? 'Awaiting review...'
        : this.connection.turnActivityMessage() || 'Thinking...';
    }

    return {
      id: `aside-track:${params.asideBranch}`,
      asideBranch: params.asideBranch,
      forkPointId: params.forkPointId,
      asideTurns,
      parallelMainTurns: params.parallelMainTurns,
      isMainRunningHere,
      mainActivityLabel,
      isAsideRunning,
      asideActivityLabel: isActiveAside
        ? this.asideStore.asideActivityMessage() || (isAsideRunning ? 'Thinking...' : null)
        : isAsideRunning
          ? 'Thinking...'
          : null,
      asideError: isActiveAside ? this.asideStore.asideError() : null,
      isRejoining: isActiveAside && this.asideStore.isRejoining(),
      isLoadingSubGraph,
      expanded,
      resolution: params.resolution,
      createdDuringMainTurn: params.createdDuringMainTurn,
      summaryText: params.summaryText,
      digestId: params.digestId,
    };
  }

  public visibleEntries = computed<VisibleTimelineBlock[]>(() => {
    const rawEntries = this.domainTimeline.timelineEntries();
    const currentTrack = this.domainTimeline.activeProjectionId?.() || 'main';
    const inheritedTagsMap = this.cognitive.eventInheritedTags();
    const pinnedUiSet = this.cognitive.pinnedTurnUiIds();
    const filters = this.activeTagFilters();
    const filterMode = this.uiSettings.tagFilterMode();
    const applyVisualFilter = filterMode === 'visual' && filters.size > 0;

    const branchJoinsByBranch = new Map<string, BranchJoinChatItem>();
    const asideForkEventsByBranch = new Map<string, BranchForkChatItem>();
    const trackForkEvents: BranchForkChatItem[] = [];

    for (const entry of rawEntries) {
      if (entry.kind !== 'item') continue;
      if (entry.item.type === 'branch_join' && entry.item.joinedBranch) {
        branchJoinsByBranch.set(entry.item.joinedBranch, entry.item);
      } else if (entry.item.type === 'branch_fork') {
        if (entry.item.kind === 'aside' && entry.item.forkedBranch) {
          asideForkEventsByBranch.set(entry.item.forkedBranch, entry.item);
        } else if (entry.item.kind === 'main' || entry.item.kind === 'origin') {
          trackForkEvents.push(entry.item);
        }
      }
    }

    const baseBlocks: Array<
      | { kind: 'turn'; turn: Turn }
      | { kind: 'gap'; gap: TimelineGapItem }
      | { kind: 'join_marker'; join: BranchJoinChatItem }
    > = [];
    let segmentBuffer: ChatItem[] = [];

    const flushSegment = () => {
      if (segmentBuffer.length === 0) return;
      let turns = bundleSegmentItemsIntoTurns(
        segmentBuffer,
        inheritedTagsMap,
        pinnedUiSet
      );
      if (applyVisualFilter) {
        turns = turns.filter((turn) => turn.tags.some((tag) => filters.has(tag)));
      }
      for (const turn of turns) {
        baseBlocks.push({ kind: 'turn', turn });
      }
      segmentBuffer = [];
    };

    for (const entry of rawEntries) {
      if (entry.kind === 'timeline_gap') {
        flushSegment();
        if (!applyVisualFilter) {
          baseBlocks.push({ kind: 'gap', gap: entry });
        }
      } else if (entry.item.type === 'branch_join') {
        flushSegment();
        if (!applyVisualFilter && entry.item.mode !== 'splice') {
          baseBlocks.push({ kind: 'join_marker', join: entry.item });
        }
      } else if (entry.item.type === 'branch_fork') {
        continue;
      } else {
        segmentBuffer.push(entry.item);
      }
    }
    flushSegment();

    const afterJoins: VisibleTimelineBlock[] = [];
    for (let i = 0; i < baseBlocks.length; i++) {
      const blk = baseBlocks[i];
      if (blk.kind !== 'join_marker') {
        afterJoins.push(blk);
        continue;
      }

      const join = blk.join;
      const anchorIdx = findForkAnchorIndex(afterJoins, join.forkPoint);

      let parallelMainTurns: Turn[] = [];
      if (anchorIdx === -1) {
        parallelMainTurns = extractParallelMainTurnsFrom(afterJoins, 0);
      } else if (anchorIdx >= 0 && anchorIdx < afterJoins.length - 1) {
        parallelMainTurns = extractParallelMainTurnsFrom(afterJoins, anchorIdx + 1);
      }

      afterJoins.push({
        kind: 'aside_track',
        track: this.buildAsideTrackViewModel({
          asideBranch: join.joinedBranch,
          forkPointId: join.forkPoint,
          parallelMainTurns,
          canObserveLiveMain: false,
          resolution: join.mode === 'splice' ? 'splice' : 'aside_digest',
          createdDuringMainTurn: parallelMainTurns.length > 0,
          summaryText: join.content,
          digestId: join.digestId,
          inheritedTagsMap,
          pinnedUiSet,
        }),
      });
    }

    if (!applyVisualFilter) {
      for (const tf of trackForkEvents) {
        const isOrigin = tf.kind === 'origin';
        const targetTrack = isOrigin ? tf.parentBranch || 'main' : tf.forkedBranch;
        if (!targetTrack || targetTrack === currentTrack) {
          continue;
        }

        const forkBlock: VisibleTimelineBlock = {
          kind: 'track_fork',
          fork: {
            id: `track-fork:${tf.id}`,
            direction: isOrigin ? 'origin' : 'outbound',
            targetTrack,
            currentTrack,
            forkPointId: tf.forkPoint,
            label: tf.label || tf.content,
          },
        };

        const anchorIdx = findForkAnchorIndex(afterJoins, tf.forkPoint);
        if (anchorIdx === -1) {
          afterJoins.unshift(forkBlock);
        } else if (anchorIdx >= 0) {
          let insertAt = anchorIdx + 1;
          while (
            insertAt < afterJoins.length &&
            afterJoins[insertAt].kind === 'track_fork'
          ) {
            insertAt++;
          }
          afterJoins.splice(insertAt, 0, forkBlock);
        } else {
          const firstTurnIdx = afterJoins.findIndex((b) => b.kind === 'turn');
          if (firstTurnIdx >= 0) {
            afterJoins.splice(firstTurnIdx, 0, forkBlock);
          } else {
            afterJoins.push(forkBlock);
          }
        }
      }

      const unjoinedAsides = new Map<
        string,
        {
          asideBranch: string;
          forkPointId: string;
          createdDuringMainTurn: boolean;
        }
      >();

      for (const [asideBranch, forkEv] of asideForkEventsByBranch.entries()) {
        if (branchJoinsByBranch.has(asideBranch)) continue;
        const stored = this.asideStore.threads().get(asideBranch);
        if (stored && stored.resolution !== 'ignored') continue;
        unjoinedAsides.set(asideBranch, {
          asideBranch,
          forkPointId: forkEv.forkPoint,
          createdDuringMainTurn: stored?.createdDuringMainTurn ?? false,
        });
      }

      for (const rec of this.asideStore.threads().values()) {
        if (
          rec.resolution === 'ignored' &&
          !branchJoinsByBranch.has(rec.asideBranch) &&
          !unjoinedAsides.has(rec.asideBranch)
        ) {
          unjoinedAsides.set(rec.asideBranch, {
            asideBranch: rec.asideBranch,
            forkPointId: rec.forkPointId,
            createdDuringMainTurn: rec.createdDuringMainTurn,
          });
        }
      }

      for (const rec of unjoinedAsides.values()) {
        const anchorIdx = findForkAnchorIndex(afterJoins, rec.forkPointId);
        const isActive =
          this.asideStore.activeAsideBranch() === rec.asideBranch ||
          this.asideStore.expandedAsideBranch() === rec.asideBranch;

        let parallelMainTurns: Turn[] = [];
        const isRootFork = anchorIdx === -1;
        const isUnloadedEarlierFork = anchorIdx === -2;

        if (isActive) {
          if (isRootFork) {
            parallelMainTurns = extractParallelMainTurnsFrom(afterJoins, 0);
          } else if (anchorIdx >= 0 && anchorIdx < afterJoins.length - 1) {
            parallelMainTurns = extractParallelMainTurnsFrom(afterJoins, anchorIdx + 1);
          }
        }

        const hasLaterTurnsStillBelow =
          anchorIdx >= 0 &&
          afterJoins.slice(anchorIdx + 1).some((b) => b.kind === 'turn');

        const canObserveLiveMain =
          isActive ||
          parallelMainTurns.length > 0 ||
          (!isUnloadedEarlierFork && !hasLaterTurnsStillBelow);

        const trackBlock: VisibleTimelineBlock = {
          kind: 'aside_track',
          track: this.buildAsideTrackViewModel({
            asideBranch: rec.asideBranch,
            forkPointId: rec.forkPointId,
            parallelMainTurns,
            canObserveLiveMain,
            resolution: 'ignored',
            createdDuringMainTurn: rec.createdDuringMainTurn || parallelMainTurns.length > 0,
            summaryText: '',
            inheritedTagsMap,
            pinnedUiSet,
          }),
        };

        if (isActive && parallelMainTurns.length > 0) {
          afterJoins.push(trackBlock);
        } else if (isRootFork) {
          afterJoins.unshift(trackBlock);
        } else if (anchorIdx >= 0) {
          let insertAt = anchorIdx + 1;
          while (
            insertAt < afterJoins.length &&
            (afterJoins[insertAt].kind === 'track_fork' ||
              afterJoins[insertAt].kind === 'aside_track')
          ) {
            insertAt++;
          }
          afterJoins.splice(insertAt, 0, trackBlock);
        } else if (isUnloadedEarlierFork && !isActive) {
          const firstTurnIdx = afterJoins.findIndex((b) => b.kind === 'turn');
          if (firstTurnIdx >= 0) {
            afterJoins.splice(firstTurnIdx, 0, trackBlock);
          } else {
            afterJoins.push(trackBlock);
          }
        } else {
          afterJoins.push(trackBlock);
        }
      }

      const isDispatchingNewAside =
        Boolean(this.asideStore.isStartingAside?.()) &&
        !this.asideStore.activeAsideBranch();

      if (isDispatchingNewAside) {
        afterJoins.push({
          kind: 'aside_track',
          track: this.buildAsideTrackViewModel({
            asideBranch: PENDING_ASIDE_PLACEHOLDER_BRANCH,
            forkPointId: this.asideStore.forkPointId?.() || '',
            parallelMainTurns: [],
            canObserveLiveMain: true,
            resolution: 'ignored',
            createdDuringMainTurn: this.readMainTurnActive(),
            summaryText: '',
            inheritedTagsMap,
            pinnedUiSet,
          }),
        });
      }
    }

    return afterJoins;
  });

  public visibleFeed = computed<Turn[]>(() =>
    this.visibleEntries()
      .filter((b): b is { kind: 'turn'; turn: Turn } => b.kind === 'turn')
      .map((b) => b.turn)
  );

  public switchToConversationTrack(targetTrack: string): void {
    const trimmed = targetTrack.trim();
    if (!trimmed) return;
    this.connection.switchBranch(trimmed);
  }

  public switchToAsideTrack(asideBranch: string): void {
    if (!asideBranch || asideBranch === PENDING_ASIDE_PLACEHOLDER_BRANCH) return;
    const nowOpen = this.asideStore.toggleTrackView(asideBranch, undefined, true);
    if (nowOpen) {
      const alreadyHydrated = Boolean(
        this.asideStore.isBranchSubGraphHydrated?.(asideBranch)
      );
      const existingItems = this.asideStore.getAsideItemsForBranch(asideBranch);
      if (!alreadyHydrated && existingItems.length === 0) {
        this.connection.loadSubGraph(asideBranch);
      }
    }
  }

  public switchToMainTrack(asideBranch?: string): void {
    const target =
      asideBranch === PENDING_ASIDE_PLACEHOLDER_BRANCH ? undefined : asideBranch;
    this.connection.parkAside(target);
  }

  public promoteAsideTrack(asideBranch: string, mode: BranchJoinMode): void {
    if (!asideBranch || asideBranch === PENDING_ASIDE_PLACEHOLDER_BRANCH) return;
    this.connection.rejoinAside(mode, asideBranch);
  }

  public cancelAsideTrackTurn(asideBranch: string): void {
    const target =
      asideBranch === PENDING_ASIDE_PLACEHOLDER_BRANCH ? undefined : asideBranch;
    this.connection.cancelAsideTurn(target);
  }

  public unansweredTailPromptId = computed<string | null>(() => {
    if (this.isLoadingHistory()) {
      return null;
    }

    const entries = this.visibleEntries();
    if (entries.length === 0) {
      return null;
    }

    const lastEntry = entries[entries.length - 1];
    if (lastEntry.kind !== 'turn') {
      return null;
    }

    const tailTurn = lastEntry.turn;
    if (tailTurn.leader.type !== 'prompt') {
      return null;
    }

    const deliveryStatus = tailTurn.leader.metadata?.['delivery_status'];
    if (deliveryStatus === 'failed' || deliveryStatus === 'interrupted') {
      return tailTurn.leader.id;
    }

    const hasSubstantiveResponse = tailTurn.blocks.some((block) => {
      if (block.type === 'system') {
        return false;
      }
      if (block.type === 'model') {
        return (
          block.content.trim().length > 0 || Boolean(block.metadata?.['context_recipe_id'])
        );
      }
      return true;
    });

    if (hasSubstantiveResponse) {
      return null;
    }

    const turnInFlight =
      this.readMainTurnActive() ||
      Boolean(this.pendingContextReview()) ||
      Boolean(this.pendingScaffold()) ||
      Boolean(this.pendingModelFallback()) ||
      Boolean(this.pendingFlowRecovery?.()) ||
      this.pendingStrategy() ||
      Boolean(this.pendingReview()) ||
      Boolean(this.pendingPhaseGate()) ||
      Boolean(this.pendingPlanReview());

    return turnInFlight ? null : tailTurn.leader.id;
  });

  public activeTurnStatus = computed<string | null>(() => {
    if (!this.connection.isTurnRunning()) {
      return null;
    }

    const hasExpandedTailAside = this.visibleEntries().some(
      (entry) =>
        entry.kind === 'aside_track' &&
        entry.track.expanded &&
        entry.track.isMainRunningHere
    );
    if (hasExpandedTailAside) {
      return null;
    }

    if (
      Boolean(this.pendingContextReview()) ||
      Boolean(this.pendingScaffold()) ||
      Boolean(this.pendingModelFallback()) ||
      Boolean(this.pendingFlowRecovery?.()) ||
      this.pendingStrategy() ||
      Boolean(this.pendingReview()) ||
      Boolean(this.pendingPhaseGate()) ||
      Boolean(this.pendingPlanReview()) ||
      Boolean(this.pendingEpicFinalResolution())
    ) {
      return null;
    }

    const feed = this.visibleFeed();
    if (feed.length > 0) {
      const lastTurn = feed[feed.length - 1];
      const hasRunningFlowCard = lastTurn.blocks.some(
        (b) => b.type === 'flow_execution' && b.status === 'RUNNING'
      );
      if (hasRunningFlowCard) {
        return null;
      }
    }

    const msg = this.connection.turnActivityMessage().trim();
    return msg || null;
  });

  public isPromptUnanswered(promptId: string): boolean {
    return this.unansweredTailPromptId() === promptId;
  }

  public toggleToc(): void {
    this.isTocOpen.update((open) => !open);
  }

  public toggleTocFollowHud(): void {
    this.uiSettings.tocFollowHud.update((enabled) => !enabled);
  }

  public toggleDigestExpanded(digestId: string): boolean {
    return this.cognitive.toggleDigestExpanded(digestId);
  }

  public flashHighlightedEvents(eventIds: string[]): void {
    if (this.highlightClearTimer) {
      clearTimeout(this.highlightClearTimer);
    }
    this.highlightedEventIds.set(new Set(eventIds));
    this.highlightClearTimer = setTimeout(() => {
      this.highlightedEventIds.set(new Set());
      this.highlightClearTimer = null;
    }, 2600);
  }

  public isTurnHighlighted(turn: Turn): boolean {
    const highlighted = this.highlightedEventIds();
    if (highlighted.size === 0) return false;
    if (highlighted.has(turn.id) || highlighted.has(turn.leader.id)) return true;
    return turn.blocks.some((b) => highlighted.has(b.id));
  }

  public reportViewportAnchor(anchorEventId: string): void {
    this.connection.reportViewportAnchor(anchorEventId);
  }

  public resolveSelectedEventIds(): string[] {
    const selectedIds = this.selectedTurnIds();
    if (selectedIds.size === 0) return [];
    const out: string[] = [];
    for (const turn of this.visibleFeed()) {
      if (!selectedIds.has(turn.id)) continue;
      out.push(turn.leader.id);
      for (const b of turn.blocks) {
        if (b.id !== turn.leader.id) {
          out.push(b.id);
        }
      }
    }
    return Array.from(new Set(out));
  }

  public toggleViewMode(): void {
    this.viewMode.update((mode) => (mode === 'linear' ? 'cognitive' : 'linear'));
  }

  public toggleDebugMode(): void {
    this.isDebugMode.update((enabled) => !enabled);
  }

  public toggleEditMode(): void {
    this.isEditMode.update((enabled) => !enabled);
    if (!this.isEditMode()) {
      this.selectedTurnIds.set(new Set());
    }
  }

  public inspectFlow(item: FlowExecutionChatItem): void {
    this.flow.inspectFlow(item);
  }

  public viewGraph(flowId: string): void {
    this.flow.inspectedParentGraphId.set(null);
    this.flow.inspectedGraphId.set(flowId);
  }

  public closeInspector(): void {
    this.flow.closeInspection();
  }

  public copyFullContextPreview(previewId: string): void {
    void this.cognitive.copyFullContextPreview(previewId);
  }

  public setHoveredTag(tag: string | null): void {
    this.hoveredTag.set(tag);
  }

  public toggleSelectedTag(tag: string): void {
    this.selectedTag.update((current) => (current === tag ? null : tag));
  }

  public toggleTurnSelection(turnId: string): void {
    this.selectedTurnIds.update((set) => {
      const newSet = new Set(set);
      if (newSet.has(turnId)) newSet.delete(turnId);
      else newSet.add(turnId);
      return newSet;
    });
  }

  public toggleTagFilter(tag: string): void {
    this.activeTagFilters.update((set) => {
      const newSet = new Set(set);
      if (newSet.has(tag)) newSet.delete(tag);
      else newSet.add(tag);
      return newSet;
    });

    if (this.uiSettings.tagFilterMode() === 'context') {
      this.dispatchContextFocus();
    }
  }

  public dispatchContextFocus(): void {
    const tags = Array.from(this.activeTagFilters());
    this.cognitive.activeFocus.update((focus) => ({
      primaryFocus: tags,
      relatedContext: focus?.relatedContext || [],
      dormantLenses: focus?.dormantLenses || [],
    }));
  }

  public isItemDimmed(item: ChatItem): boolean {
    const activeTag = this.hoveredTag() || this.selectedTag();
    if (!activeTag) return false;

    const inherited = resolveInheritedTagsForItem(
      item,
      this.cognitive.eventInheritedTags()
    );
    const effectiveTags = mergeUniqueStrings(item.tags, inherited);
    if (effectiveTags.length === 0) return true;
    return !effectiveTags.includes(activeTag);
  }

  public isItemCollapsed(item: ChatItem): boolean {
    const selected = this.selectedTag();
    if (!selected) return false;

    const inherited = resolveInheritedTagsForItem(
      item,
      this.cognitive.eventInheritedTags()
    );
    const effectiveTags = mergeUniqueStrings(item.tags, inherited);
    if (effectiveTags.length === 0) return true;
    return !effectiveTags.includes(selected);
  }

  public getFileContent(path: string, ref: string): Promise<string> {
    return this.workbench.selectFile(path, ref);
  }

  public getCachedContextRecipe(
    recipeId: string,
    mode: 'compare' | 'sent' = 'compare'
  ): ContextRecipeComparison | null {
    return this.cognitive.getCachedContextRecipe(
      recipeId,
      this.activeChatId() || undefined,
      mode
    );
  }

  public inspectContextRecipe(
    recipeId: string,
    mode: 'compare' | 'sent' = 'compare'
  ): Promise<ContextRecipeComparison> {
    return this.cognitive.inspectContextRecipe(recipeId, {
      chatId: this.activeChatId() || undefined,
      mode,
    });
  }

  public openRecipeModal(
    inspection: ContextRecipeComparison,
    mode: TimelineRecipeInspectionMode = 'compare'
  ): void {
    this.modalRecipeMode.set(mode);
    this.modalRecipeInspection.set(inspection);
  }

  public closeRecipeModal(): void {
    this.modalRecipeInspection.set(null);
  }
}