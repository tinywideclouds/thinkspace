import { Injectable, computed, inject, signal } from '@angular/core';
import {
  TimelineStore,
  FlowStore,
  CognitiveStore,
  ChatItem,
  ContextRecipeComparison,
  ThinkspaceStateService,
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

export interface Turn {
  id: string;
  leader: ChatItem;
  blocks: ChatItem[];
  tags: string[];
}

export type EnrichedChatItem = ChatItem & { attachments: ChatItem[] };

@Injectable({ providedIn: 'root' })
export class TimelineFacade {
  private domainTimeline = inject(TimelineStore);
  private flow = inject(FlowStore);
  private cognitive = inject(CognitiveStore);
  private thinkspaceState = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);
  public uiSettings = inject(UiSettingsService);

  public activeSpaceId = this.thinkspaceState.activeSpaceId;
  public activeChatId = this.thinkspaceState.activeChatId;

  public viewMode = signal<TimelineViewMode>('linear');
  public isDebugMode = signal<boolean>(false);
  public isEditMode = signal<boolean>(false);

  public hoveredTag = signal<string | null>(null);
  public selectedTag = signal<string | null>(null);

  public selectedTurnIds = signal<Set<string>>(new Set());
  public activeTagFilters = signal<Set<string>>(new Set());

  public modalRecipeInspection = signal<ContextRecipeComparison | null>(null);
  public modalRecipeMode = signal<ContextInspectionMode>('compare');

  public flowStates = this.flow.flowStates;
  public rawFeed = this.domainTimeline.coreChat;
  public activeDigests = this.cognitive.activeDigests;
  public activeFocus = this.cognitive.activeFocus;

  public isLoadingHistory = this.domainTimeline.isLoadingHistory;
  public paginationSettings = this.uiSettings.pagination;

  // --- Exposed Interactive Prompt Signals ---
  public inspectedFlow = this.flow.inspectedFlow;
  public inspectedGraphId = this.flow.inspectedGraphId;
  public pendingContextReview = this.cognitive.pendingContextReview;
  public activeFlowStagePlan = this.cognitive.activeFlowStagePlan;
  public pendingStrategy = this.cognitive.pendingStrategy;
  public pendingStrategyCanChallenge = this.cognitive.pendingStrategyCanChallenge;
  public pendingReview = this.cognitive.pendingReview;
  public pendingReviewBranch = this.cognitive.pendingReviewBranch;
  public pendingTransition = this.cognitive.pendingTransition;
  public pendingPhaseGate = this.cognitive.pendingPhaseGate;
  public pendingPlanReview = this.cognitive.pendingPlanReview;
  public pendingEpicFinalResolution = this.cognitive.pendingEpicFinalResolution;

  public readonly minFontScale = MIN_TIMELINE_FONT_SCALE;
  public readonly maxFontScale = MAX_TIMELINE_FONT_SCALE;
  public fontScale = signal<number>(this.loadInitialFontScale());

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

  public enhancedFeed = computed<EnrichedChatItem[]>(() => {
    const feed = this.rawFeed();
    const bundledFeed: EnrichedChatItem[] = [];
    const attachmentMap = new Map<string, ChatItem[]>();

    const getParentId = (item: ChatItem): string | undefined => {
      return item.type === 'file_delta' ? item.parentId : undefined;
    };

    for (const item of feed) {
      const parentId = getParentId(item);
      if (parentId) {
        if (!attachmentMap.has(parentId)) attachmentMap.set(parentId, []);
        attachmentMap.get(parentId)?.push(item);
      }
    }

    for (let i = 0; i < feed.length; i++) {
      const item = feed[i];
      if (getParentId(item)) continue;

      const enrichedItem: EnrichedChatItem = {
        ...item,
        attachments: attachmentMap.get(item.id) || [],
      };

      if (enrichedItem.type === 'prompt') {
        const nextItem = feed[i + 1];
        if (
          nextItem &&
          (nextItem.type === 'model' || nextItem.type === 'system') &&
          nextItem.tags
        ) {
          enrichedItem.tags = Array.from(
            new Set([...(enrichedItem.tags || []), ...nextItem.tags])
          );
        }
      }

      bundledFeed.push(enrichedItem);
    }

    return bundledFeed;
  });

  public visibleFeed = computed<Turn[]>(() => {
    const feed = this.enhancedFeed();
    const filters = this.activeTagFilters();
    const filterMode = this.uiSettings.tagFilterMode();

    const turns: Turn[] = [];
    let currentTurn: Turn | null = null;

    for (const item of feed) {
      if (item.type === 'prompt' || !currentTurn) {
        if (currentTurn) turns.push(currentTurn);
        currentTurn = {
          id: item.id,
          leader: item,
          blocks: [],
          tags: item.tags || [],
        };
        if (item.type !== 'prompt') {
          currentTurn.blocks.push(item);
        }
      } else {
        currentTurn.blocks.push(item);
        if (item.tags) {
          currentTurn.tags = Array.from(new Set([...currentTurn.tags, ...item.tags]));
        }
      }
    }
    if (currentTurn) turns.push(currentTurn);

    if (filterMode === 'visual' && filters.size > 0) {
      return turns.filter((turn) => turn.tags.some((tag) => filters.has(tag)));
    }

    return turns;
  });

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

    if (!item.tags || item.tags.length === 0) return true;
    return !item.tags.includes(activeTag);
  }

  public isItemCollapsed(item: ChatItem): boolean {
    const selected = this.selectedTag();
    if (!selected) return false;

    if (!item.tags || item.tags.length === 0) return true;
    return !item.tags.includes(selected);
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