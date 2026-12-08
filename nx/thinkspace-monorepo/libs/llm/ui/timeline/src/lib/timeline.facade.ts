import { DestroyRef, Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { DigestMeta, deriveDigestHeading } from '@org/llm-core-facade';
import {
  ChatConnectionService,
  TimelineStore,
  FlowStore,
  CognitiveStore,
  ChatItem,
  ContextRecipeComparison,
  ThinkspaceStateService,
  TimelineGapItem,
  WorkbenchService,
  UiSettingsService,
  FlowExecutionChatItem,
} from '@org/llm-state-chat';
import { ContextInspectionMode } from '@org/llm-ui-core';

export const TIMELINE_FONT_SCALE_STORAGE_KEY = 'llm.timeline.fontScale';
export const MIN_TIMELINE_FONT_SCALE = 80;
export const MAX_TIMELINE_FONT_SCALE = 150;
export const TIMELINE_FONT_SCALE_STEP = 10;
export const DEFAULT_TIMELINE_FONT_SCALE = 100;

export type TimelineViewMode = 'linear' | 'cognitive';

export interface WorkbenchOpenRequest {
  path: string;
  ref?: string;
  nonce: number;
}

export interface Turn {
  id: string;
  leader: ChatItem;
  blocks: ChatItem[];
  tags: string[];
  pinnedUI?: boolean;
  pinnedContext?: boolean;
}

export type VisibleTimelineBlock =
  | { kind: 'turn'; turn: Turn }
  | { kind: 'gap'; gap: TimelineGapItem };

export interface TocDigestEntry {
  digest: DigestMeta;
  heading: string;
  chapterNumber: number | null;
  expanded: boolean;
  loading: boolean;
  pinnedUI: boolean;
  pinnedContext: boolean;
  matchesHud: boolean;
  hoverMatch: boolean;
  turnCount: number;
}

export type EnrichedChatItem = ChatItem & { attachments: ChatItem[] };
type StringSet = Set<string>;

function mergeUniqueStrings(a: string[] | undefined, b: string[] | undefined): string[] {
  if (!a?.length && !b?.length) return [];
  return Array.from(new Set([...(a || []), ...(b || [])]));
}

function resolveInheritedTagsForItem(
  item: ChatItem,
  inheritedTagsMap: Map<string, string[]>
): string[] {
  const direct = inheritedTagsMap.get(item.id);
  const parentId = item.edges?.['parent_id'];
  const fromParent = parentId ? inheritedTagsMap.get(parentId) : undefined;
  return mergeUniqueStrings(direct, fromParent);
}

function enrichSegmentItems(
  items: ChatItem[],
  inheritedTagsMap: Map<string, string[]>
): EnrichedChatItem[] {
  const attachmentMap = new Map<string, ChatItem[]>();
  const getParentId = (item: ChatItem): string | undefined =>
    item.type === 'file_delta' ? item.parentId : undefined;

  for (const item of items) {
    const parentId = getParentId(item);
    if (parentId) {
      if (!attachmentMap.has(parentId)) {
        attachmentMap.set(parentId, []);
      }
      attachmentMap.get(parentId)?.push(item);
    }
  }

  const enriched: EnrichedChatItem[] = [];
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (getParentId(item)) continue;

    const mergedItemTags = mergeUniqueStrings(
      item.tags,
      resolveInheritedTagsForItem(item, inheritedTagsMap)
    );

    const enrichedItem: EnrichedChatItem = {
      ...item,
      tags: mergedItemTags,
      attachments: attachmentMap.get(item.id) || [],
    };

    if (enrichedItem.type === 'prompt') {
      const nextItem = items[i + 1];
      if (nextItem && (nextItem.type === 'model' || nextItem.type === 'system')) {
        const nextCombined = mergeUniqueStrings(
          nextItem.tags,
          resolveInheritedTagsForItem(nextItem, inheritedTagsMap)
        );
        if (nextCombined.length > 0) {
          enrichedItem.tags = mergeUniqueStrings(enrichedItem.tags, nextCombined);
        }
      }
    }

    enriched.push(enrichedItem);
  }

  return enriched;
}

function bundleSegmentItemsIntoTurns(
  items: ChatItem[],
  inheritedTagsMap: Map<string, string[]>,
  pinnedUiSet: ReadonlySet<string>
): Turn[] {
  const enriched = enrichSegmentItems(items, inheritedTagsMap);
  const turns: Turn[] = [];
  let currentTurn: Turn | null = null;

  const isNodePinnedContext = (it: ChatItem): boolean =>
    it.metadata?.['pinned_context'] === 'true';
  const isNodePinnedUI = (it: ChatItem): boolean =>
    isNodePinnedContext(it) ||
    it.metadata?.['pinned_ui'] === 'true' ||
    pinnedUiSet.has(it.id);

  for (const item of enriched) {
    if (item.type === 'prompt' || !currentTurn) {
      if (currentTurn) turns.push(currentTurn);
      currentTurn = {
        id: item.id,
        leader: item,
        blocks: [],
        tags: item.tags || [],
        pinnedUI: isNodePinnedUI(item),
        pinnedContext: isNodePinnedContext(item),
      };
      if (item.type !== 'prompt') {
        currentTurn.blocks.push(item);
      }
    } else {
      currentTurn.blocks.push(item);
      if (item.tags && item.tags.length > 0) {
        currentTurn.tags = mergeUniqueStrings(currentTurn.tags, item.tags);
      }
      if (isNodePinnedUI(item)) currentTurn.pinnedUI = true;
      if (isNodePinnedContext(item)) {
        currentTurn.pinnedContext = true;
        currentTurn.pinnedUI = true;
      }
    }
  }
  if (currentTurn) turns.push(currentTurn);

  for (const turn of turns) {
    if (turn.tags.length === 0) continue;
    turn.leader = {
      ...turn.leader,
      tags: mergeUniqueStrings(turn.leader.tags, turn.tags),
    };
    turn.blocks = turn.blocks.map((block) =>
      block.type === 'model'
        ? { ...block, tags: mergeUniqueStrings(block.tags, turn.tags) }
        : block
    );
  }

  return turns;
}

@Injectable({ providedIn: 'root' })
export class TimelineFacade {
  private destroyRef = inject(DestroyRef);
  private domainTimeline = inject(TimelineStore);
  private flow = inject(FlowStore);
  private cognitive = inject(CognitiveStore);
  private thinkspaceState = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);
  private connection = inject(ChatConnectionService, { optional: true });
  public uiSettings = inject(UiSettingsService);

  public activeSpaceId = this.thinkspaceState.activeSpaceId;
  public activeChatId = this.thinkspaceState.activeChatId;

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
  public modalRecipeMode = signal<ContextInspectionMode>('compare');

  public flowStates = this.flow.flowStates;
  public rawFeed = this.domainTimeline.coreChat;
  public activeDigests = this.cognitive.activeDigests;
  public activeFocus = this.cognitive.activeFocus;
  public scrollTargetRequest = this.domainTimeline.scrollTargetRequest;

  public isLoadingHistory = this.domainTimeline.isLoadingHistory;
  public paginationSettings = this.uiSettings.pagination;

  public inspectedFlow = this.flow.inspectedFlow;
  public inspectedGraphId = this.flow.inspectedGraphId;
  public pendingContextReview = this.cognitive.pendingContextReview;
  public activeFlowStagePlan = this.cognitive.activeFlowStagePlan;
  public pendingStrategy = this.cognitive.pendingStrategy;
  public pendingStrategyCanChallenge = this.cognitive.pendingStrategyCanChallenge;
  public pendingReview = this.cognitive.pendingReview;
  public pendingReviewBranch = this.cognitive.pendingReviewBranch;
  public pendingScaffold = this.cognitive.pendingScaffold;
  public pendingPhaseGate = this.cognitive.pendingPhaseGate;
  public pendingPlanReview = this.cognitive.pendingPlanReview;
  public pendingEpicFinalResolution = this.cognitive.pendingEpicFinalResolution;
  public pendingModelFallback = this.cognitive.pendingModelFallback;

  public hasMoreDigests = computed<boolean>(() => this.cognitive.hasMoreDigests?.() ?? false);
  public isLoadingMoreDigests = computed<boolean>(
    () => this.cognitive.isLoadingMoreDigests?.() ?? false
  );

  public isFocusMode = computed<boolean>(() => this.uiSettings.isFocusMode?.() ?? false);

  public setFocusMode(enabled: boolean): void {
    this.uiSettings.isFocusMode?.set(enabled);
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

  public requestOpenInWorkbench(path: string, ref?: string): void {
    if (!path) return;
    this.workbenchOpenNonce++;
    this.workbenchOpenRequest.set({
      path,
      ref,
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
    } catch {
      // Ignore storage failures in restricted/test environments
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
    } catch {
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

  public tocEntries = computed<TocDigestEntry[]>(() => {
    const chapters =
      this.cognitive.digestChapters?.() ??
      Object.values(this.activeDigests() || {}).sort((a, b) => a.id.localeCompare(b.id));
    if (chapters.length === 0) {
      return [];
    }

    const expandedSet = this.cognitive.expandedDigestIds?.() ?? new Set<string>();
    const loadingSet = this.cognitive.loadingDigestIds?.() ?? new Set<string>();
    const pinnedUiSet = this.cognitive.pinnedDigestUiIds?.() ?? new Set<string>();
    const hudTags = this.committedHudTags();
    const hover = this.hoveredTag();

    let chapterCounter = 0;
    return chapters.map((digest) => {
      const turnCount = Math.max(
        0,
        Math.ceil((digest.summarizedEvents?.length ?? 0) / 2)
      );
      const isNumbered = (digest.summarizedEvents?.length ?? 0) > 0;
      const chapterNumber = isNumbered ? ++chapterCounter : null;
      const pinnedContext = Boolean(digest.isSticky);
      const pinnedUI = pinnedContext || pinnedUiSet.has(digest.id);
      const tags = digest.tags || [];
      const matchesHud =
        hudTags.size > 0 && tags.some((t) => hudTags.has(t));
      const hoverMatch = Boolean(hover && tags.includes(hover));

      return {
        digest,
        heading: deriveDigestHeading(digest),
        chapterNumber,
        expanded: expandedSet.has(digest.id),
        loading: loadingSet.has(digest.id),
        pinnedUI,
        pinnedContext,
        matchesHud,
        hoverMatch,
        turnCount: turnCount || (digest.summarizedEvents?.length ? 1 : 0),
      };
    });
  });

  public pinnedTocEntries = computed<TocDigestEntry[]>(() =>
    this.tocEntries().filter((e) => e.pinnedUI)
  );

  public hudRelevantTocEntries = computed<TocDigestEntry[]>(() => {
    const followHud = this.uiSettings.tocFollowHud?.() ?? true;
    const hudTags = this.committedHudTags();
    const unpinned = this.tocEntries().filter((e) => !e.pinnedUI);
    if (!followHud || hudTags.size === 0) {
      return unpinned;
    }
    return unpinned.filter((e) => e.matchesHud);
  });

  public otherTocEntries = computed<TocDigestEntry[]>(() => {
    const followHud = this.uiSettings.tocFollowHud?.() ?? true;
    const hudTags = this.committedHudTags();
    if (!followHud || hudTags.size === 0) {
      return [];
    }
    return this.tocEntries().filter((e) => !e.pinnedUI && !e.matchesHud);
  });

  public enhancedFeed = computed<EnrichedChatItem[]>(() =>
    enrichSegmentItems(
      this.rawFeed(),
      this.cognitive.eventInheritedTags?.() ?? new Map<string, string[]>()
    )
  );

  public visibleEntries = computed<VisibleTimelineBlock[]>(() => {
    const rawEntries =
      this.domainTimeline.timelineEntries?.() ??
      this.rawFeed().map((item) => ({ kind: 'item' as const, item }));

    const inheritedTagsMap =
      this.cognitive.eventInheritedTags?.() ?? new Map<string, string[]>();
    const pinnedUiSet = this.cognitive.pinnedTurnUiIds?.() ?? new Set<string>();
    const filters = this.activeTagFilters();
    const filterMode = this.uiSettings.tagFilterMode();
    const applyVisualFilter = filterMode === 'visual' && filters.size > 0;

    const result: VisibleTimelineBlock[] = [];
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
        result.push({ kind: 'turn', turn });
      }
      segmentBuffer = [];
    };

    for (const entry of rawEntries) {
      if (entry.kind === 'timeline_gap') {
        flushSegment();
        if (!applyVisualFilter) {
          result.push({ kind: 'gap', gap: entry });
        }
      } else {
        segmentBuffer.push(entry.item);
      }
    }
    flushSegment();

    return result;
  });

  public visibleFeed = computed<Turn[]>(() =>
    this.visibleEntries()
      .filter((b): b is { kind: 'turn'; turn: Turn } => b.kind === 'turn')
      .map((b) => b.turn)
  );

  public unansweredTailPromptId = computed<string | null>(() => {
    if (this.isLoadingHistory()) {
      return null;
    }

    const entries = this.visibleEntries();
    if (entries.length === 0) {
      return null;
    }

    const lastEntry = entries[entries.length - 1];
    if (lastEntry.kind === 'gap') {
      return null;
    }

    const tailTurn = lastEntry.turn;
    if (tailTurn.leader.type !== 'prompt') {
      return null;
    }

    if (tailTurn.leader.metadata?.['delivery_status'] === 'failed') {
      return tailTurn.leader.id;
    }

    const hasSubstantiveResponse = tailTurn.blocks.some((block) => {
      if (block.type === 'system') {
        return false;
      }
      if (block.type === 'model') {
        return block.content.trim().length > 0 || Boolean(block.metadata?.['context_recipe_id']);
      }
      return true;
    });

    if (hasSubstantiveResponse) {
      return null;
    }

    const turnInFlight =
      Boolean(this.connection?.isTurnRunning?.()) ||
      Boolean(this.pendingContextReview?.()) ||
      Boolean(this.pendingScaffold?.()) ||
      Boolean(this.pendingModelFallback?.()) ||
      Boolean(this.pendingStrategy?.()) ||
      Boolean(this.pendingReview?.()) ||
      Boolean(this.pendingPhaseGate?.()) ||
      Boolean(this.pendingPlanReview?.());

    return turnInFlight ? null : tailTurn.leader.id;
  });

  public isPromptUnanswered(promptId: string): boolean {
    return this.unansweredTailPromptId() === promptId;
  }

  public activeTurnStatus = computed<string | null>(() => {
    if (!this.connection?.isTurnRunning?.()) {
      return null;
    }
    if (
      Boolean(this.pendingContextReview?.()) ||
      Boolean(this.pendingScaffold?.()) ||
      Boolean(this.pendingModelFallback?.()) ||
      Boolean(this.pendingStrategy?.()) ||
      Boolean(this.pendingReview?.()) ||
      Boolean(this.pendingPhaseGate?.()) ||
      Boolean(this.pendingPlanReview?.()) ||
      Boolean(this.pendingEpicFinalResolution?.())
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

    const msg = this.connection.turnActivityMessage?.()?.trim() ?? '';
    return msg || null;
  });

  public toggleToc(): void {
    this.isTocOpen.update((open) => !open);
  }

  public toggleTocFollowHud(): void {
    this.uiSettings.tocFollowHud?.update((enabled) => !enabled);
  }

  public toggleDigestExpanded(digestId: string): boolean {
    return this.cognitive.toggleDigestExpanded?.(digestId) ?? false;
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
    this.domainTimeline.reportViewportAnchor?.(
      anchorEventId,
      this.cognitive.pinnedTurnUiIds?.()
    );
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
    this.flow.inspectedParentGraphId?.set(null);
    this.flow.inspectedGraphId.set(flowId);
  }

  public closeInspector(): void {
    if (this.flow.closeInspection) {
      this.flow.closeInspection();
    } else {
      this.flow.inspectedFlow.set(null);
    }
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
      this.cognitive.eventInheritedTags?.() ?? new Map<string, string[]>()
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
      this.cognitive.eventInheritedTags?.() ?? new Map<string, string[]>()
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
    return this.workbench.getCachedContextRecipe
      ? this.workbench.getCachedContextRecipe(recipeId, this.activeChatId() || undefined, mode)
      : null;
  }

  public inspectContextRecipe(
    recipeId: string,
    mode: 'compare' | 'sent' = 'compare'
  ): Promise<ContextRecipeComparison> {
    return this.workbench.inspectContextRecipe(recipeId, {
      chatId: this.activeChatId() || undefined,
      mode,
    });
  }

  public openRecipeModal(
    inspection: ContextRecipeComparison,
    mode: ContextInspectionMode = 'compare'
  ): void {
    this.modalRecipeMode.set(mode);
    this.modalRecipeInspection.set(inspection);
  }

  public closeRecipeModal(): void {
    this.modalRecipeInspection.set(null);
  }
}