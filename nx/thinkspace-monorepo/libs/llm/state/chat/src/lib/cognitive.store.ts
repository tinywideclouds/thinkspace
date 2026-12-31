import { Injectable, computed, inject, signal } from '@angular/core';
import {
  AttentionFocus,
  BranchTagState,
  CandidateReviewRequest,
  ContextRecipeComparison,
  ContextRecipeMeta,
  DigestMeta,
  EpicFinalResolutionPrompt,
  FileContextMetaData,
  FlowRecoveryRequest,
  FlowStagePlanConfig,
  ModelFallbackRequest,
  PendingScaffoldRequest,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
} from '@org/llm-domain-chat';
import { ChatApiService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';

export type DigestTagsByEventMap = Map<string, string[]>;
type StringSet = Set<string>;

export interface CachedContextRecipe {
  comparison: ContextRecipeComparison;
  expiresAt: Temporal.Instant;
}

export type ContextRecipeCacheMap = Map<string, CachedContextRecipe>;

const DEFAULT_RECIPE_TTL_MS = 10 * 60 * 1000;
const MAX_CACHED_RECIPES = 25;

function isBeforeExpiry(now: Temporal.Instant, expiresAt: Temporal.Instant): boolean {
  return Temporal.Instant.compare(now, expiresAt) < 0;
}

export function createDefaultFlowStagePlanConfig(params?: {
  retainedFilePaths?: string[];
  branchInstructions?: Record<string, string>;
  supportsChallenge?: boolean;
  defaultChallengeRetention?: FlowStagePlanConfig['challengeRetention'];
}): FlowStagePlanConfig {
  return {
    fanInPreset: 'ask_at_gate',
    autoAccept: false,
    challengePreset: params?.supportsChallenge ? 'on_demand' : 'off',
    challengeRetention: params?.defaultChallengeRetention ?? '',
    retainedFilePaths: params?.retainedFilePaths ? [...params.retainedFilePaths] : [],
    branchInstructions: params?.branchInstructions ? { ...params.branchInstructions } : {},
  };
}

@Injectable({ providedIn: 'root' })
export class CognitiveStore {
  private chatApi = inject(ChatApiService);
  private thinkspace = inject(ThinkspaceStateService);

  private inFlightRecipes = new Map<string, Promise<ContextRecipeComparison>>();

  public activeFocus = signal<AttentionFocus | null>(null);
  public activeTagState = signal<BranchTagState | null>(null);
  public tagWarmTurns = signal<number>(0);
  public activeDigests = signal<Record<string, DigestMeta>>({});
  public expandedDigestIds = signal<StringSet>(new Set());
  public loadingDigestIds = signal<StringSet>(new Set());
  public hasMoreDigests = signal<boolean>(false);
  public isLoadingMoreDigests = signal<boolean>(false);

  public pinnedDigestUiIds = signal<StringSet>(new Set());
  public pinnedTurnUiIds = signal<StringSet>(new Set());

  public activeWorkbench = signal<FileContextMetaData[]>([]);
  public materializedRecipes = signal<ContextRecipeCacheMap>(new Map());

  public digestChapters = computed<DigestMeta[]>(() =>
    Object.values(this.activeDigests())
      .filter((d) => d.kind !== 'aside')
      .sort((a, b) => a.id.localeCompare(b.id))
  );

  public oldestDigestCursor = computed<string>(() => {
    const chapters = this.digestChapters();
    return chapters.length > 0 ? chapters[0].id : '';
  });

  public eventInheritedTags = computed<DigestTagsByEventMap>(() => {
    const map: DigestTagsByEventMap = new Map();
    const allSorted = Object.values(this.activeDigests()).sort((a, b) =>
      a.id.localeCompare(b.id)
    );
    for (const digest of allSorted) {
      const tags = digest.tags || [];
      if (tags.length === 0) continue;
      for (const eventId of digest.summarizedEvents || []) {
        if (!eventId) continue;
        const existing = map.get(eventId);
        if (!existing) {
          map.set(eventId, [...tags]);
        } else {
          for (const t of tags) {
            if (!existing.includes(t)) {
              existing.push(t);
            }
          }
        }
      }
    }
    return map;
  });

  public pendingContextReview = signal<PreviewContext | null>(null);
  public pendingStrategy = signal<boolean>(false);
  public pendingStrategyCanChallenge = signal<boolean>(false);
  public pendingStrategyCanMerge = signal<boolean>(false);
  public pendingReview = signal<CandidateReviewRequest | null>(null);
  public pendingReviewBranch = computed<string | null>(() => this.pendingReview()?.branch ?? null);
  public pendingScaffold = signal<PendingScaffoldRequest | null>(null);
  public pendingPhaseGate = signal<PhaseGateState | null>(null);
  public pendingPlanReview = signal<PlanReviewRequest | null>(null);
  public pendingEpicFinalResolution = signal<EpicFinalResolutionPrompt | null>(null);
  public pendingModelFallback = signal<ModelFallbackRequest | null>(null);
  public pendingFlowRecovery = signal<FlowRecoveryRequest | null>(null);

  public activeFlowStagePlan = signal<FlowStagePlanConfig | null>(null);
  public activeTurnAutoChallenged = signal<boolean>(false);

  public autoApproveContext = signal<boolean>(false);

  public isDigestExpanded(digestId: string): boolean {
    return this.expandedDigestIds().has(digestId);
  }

  public toggleDigestExpanded(digestId: string): boolean {
    let nowExpanded = false;
    this.expandedDigestIds.update((current) => {
      const next = new Set(current);
      if (next.has(digestId)) {
        next.delete(digestId);
        nowExpanded = false;
      } else {
        next.add(digestId);
        nowExpanded = true;
      }
      return next;
    });
    return nowExpanded;
  }

  public toggleDigestUiPin(digestId: string, force?: boolean): boolean {
    let pinned = false;
    this.pinnedDigestUiIds.update((current) => {
      const next = new Set(current);
      const shouldPin = force !== undefined ? force : !next.has(digestId);
      if (shouldPin) {
        next.add(digestId);
        pinned = true;
      } else {
        next.delete(digestId);
        pinned = false;
      }
      return next;
    });
    return pinned;
  }

  public setTurnUiPin(eventIds: string[], pinned: boolean): void {
    this.pinnedTurnUiIds.update((current) => {
      const next = new Set(current);
      for (const id of eventIds) {
        if (!id) continue;
        if (pinned) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  }

  public upsertDigests(digests: DigestMeta[]): void {
    if (!digests || digests.length === 0) return;
    this.activeDigests.update((curr) => {
      const next = { ...curr };
      for (const d of digests) {
        next[d.id] = d;
      }
      return next;
    });
  }

  public setFlowStagePlan(plan: FlowStagePlanConfig | null): void {
    if (!plan) {
      this.activeFlowStagePlan.set(null);
      return;
    }
    this.activeFlowStagePlan.set({
      ...plan,
      retainedFilePaths: [...plan.retainedFilePaths],
      branchInstructions: { ...plan.branchInstructions },
    });
  }

  public updateFlowStagePlan(patch: Partial<FlowStagePlanConfig>): void {
    const current =
      this.activeFlowStagePlan() ??
      createDefaultFlowStagePlanConfig({
        supportsChallenge: this.thinkspace.supportsChallenge(),
        defaultChallengeRetention:
          this.thinkspace.spaceSettings().challengeRetention ||
          this.thinkspace.defaultChallengeRetention(),
      });

    this.activeFlowStagePlan.set({
      ...current,
      ...patch,
      retainedFilePaths: patch.retainedFilePaths
        ? [...patch.retainedFilePaths]
        : [...current.retainedFilePaths],
      branchInstructions: patch.branchInstructions
        ? { ...patch.branchInstructions }
        : { ...current.branchInstructions },
    });
  }

  public updateBranchInstruction(agentId: string, instruction: string): void {
    if (!agentId) {
      return;
    }
    const current =
      this.activeFlowStagePlan() ??
      createDefaultFlowStagePlanConfig({
        supportsChallenge: this.thinkspace.supportsChallenge(),
        defaultChallengeRetention:
          this.thinkspace.spaceSettings().challengeRetention ||
          this.thinkspace.defaultChallengeRetention(),
      });

    const updatedInstructions = { ...current.branchInstructions };
    updatedInstructions[agentId] = instruction;
    this.activeFlowStagePlan.set({
      ...current,
      branchInstructions: updatedInstructions,
    });
  }

  private makeRecipeCacheKey(chatId: string, recipeId: string, mode: string): string {
    return `${chatId.trim()}:${recipeId.trim()}:${mode}`;
  }

  public evictExpiredRecipes(now: Temporal.Instant = Temporal.Now.instant()): void {
    const current = this.materializedRecipes();
    let mutated = false;
    const next: ContextRecipeCacheMap = new Map();
    for (const [key, value] of current.entries()) {
      if (isBeforeExpiry(now, value.expiresAt)) {
        next.set(key, value);
      } else {
        mutated = true;
      }
    }
    if (mutated) {
      this.materializedRecipes.set(next);
    }
  }

  public getCachedContextRecipe(
    recipeId: string,
    chatId?: string,
    mode: 'compare' | 'sent' = 'compare'
  ): ContextRecipeComparison | null {
    const activeChat = chatId || this.thinkspace.activeChatId() || '';
    if (!activeChat || !recipeId) return null;
    const key = this.makeRecipeCacheKey(activeChat, recipeId, mode);
    const entry = this.materializedRecipes().get(key);
    if (!entry || !isBeforeExpiry(Temporal.Now.instant(), entry.expiresAt)) {
      return null;
    }
    return entry.comparison;
  }

  public async inspectContextRecipe(
    recipeId: string,
    options?: { chatId?: string; mode?: 'compare' | 'sent'; forceRefresh?: boolean }
  ): Promise<ContextRecipeComparison> {
    const spaceId = this.thinkspace.activeSpaceId();
    const chatId = options?.chatId || this.thinkspace.activeChatId();
    if (!spaceId || !chatId) {
      throw new Error('No active space or chat selected.');
    }

    const mode = options?.mode ?? 'compare';
    const cacheKey = this.makeRecipeCacheKey(chatId, recipeId, mode);
    const now = Temporal.Now.instant();

    this.evictExpiredRecipes(now);

    if (!options?.forceRefresh) {
      const existing = this.materializedRecipes().get(cacheKey);
      if (existing && isBeforeExpiry(now, existing.expiresAt)) {
        return existing.comparison;
      }
    }

    const inFlight = this.inFlightRecipes.get(cacheKey);
    if (inFlight && !options?.forceRefresh) {
      return inFlight;
    }

    const requestPromise = (async () => {
      try {
        const comparison = await this.chatApi.inspectContextRecipe(
          spaceId,
          chatId,
          recipeId,
          mode
        );
        this.materializedRecipes.update((map) => {
          const next: ContextRecipeCacheMap = new Map(map);
          next.delete(cacheKey);
          next.set(cacheKey, {
            comparison,
            expiresAt: Temporal.Now.instant().add({ milliseconds: DEFAULT_RECIPE_TTL_MS }),
          });
          while (next.size > MAX_CACHED_RECIPES) {
            const oldestKey = next.keys().next().value;
            if (oldestKey === undefined) break;
            next.delete(oldestKey);
          }
          return next;
        });
        return comparison;
      } finally {
        this.inFlightRecipes.delete(cacheKey);
      }
    })();

    this.inFlightRecipes.set(cacheKey, requestPromise);
    return requestPromise;
  }

  public async listNodeRecipes(nodeId: string, chatId?: string): Promise<ContextRecipeMeta[]> {
    const spaceId = this.thinkspace.activeSpaceId();
    const targetChatId = chatId || this.thinkspace.activeChatId();
    if (!spaceId || !targetChatId || !nodeId) {
      return [];
    }
    return this.chatApi.listNodeRecipes(spaceId, targetChatId, nodeId);
  }

  public async copyFullContextPreview(previewId: string): Promise<boolean> {
    const pending = this.pendingContextReview();
    const spaceId = this.thinkspace.activeSpaceId() || pending?.spaceId;
    const chatId = this.thinkspace.activeChatId() || pending?.chatId;

    if (!previewId || !spaceId || !chatId) {
      console.warn('[CognitiveStore] Missing previewId, spaceId, or chatId for preview fetch');
      return false;
    }

    if (typeof navigator === 'undefined' || !navigator.clipboard?.writeText) {
      console.warn('[CognitiveStore] Clipboard API is unavailable in this browser context');
      return false;
    }

    try {
      const markdown = await this.chatApi.getContextPreviewMarkdown(spaceId, chatId, previewId);
      await navigator.clipboard.writeText(markdown);
      return true;
    } catch (error) {
      console.error(`[CognitiveStore] Failed to fetch context preview ${previewId}`, error);
      return false;
    }
  }

  public clearSession(): void {
    this.activeFocus.set(null);
    this.activeTagState.set(null);
    this.tagWarmTurns.set(0);
    this.activeDigests.set({});
    this.expandedDigestIds.set(new Set());
    this.loadingDigestIds.set(new Set());
    this.hasMoreDigests.set(false);
    this.isLoadingMoreDigests.set(false);
    this.pinnedDigestUiIds.set(new Set());
    this.pinnedTurnUiIds.set(new Set());
    this.activeWorkbench.set([]);
    this.inFlightRecipes.clear();
    this.materializedRecipes.set(new Map());
    this.resetTurn();
  }

  public resetTurn(): void {
    this.pendingContextReview.set(null);
    this.pendingStrategy.set(false);
    this.pendingStrategyCanChallenge.set(false);
    this.pendingStrategyCanMerge.set(false);
    this.pendingReview.set(null);
    this.pendingScaffold.set(null);
    this.pendingPhaseGate.set(null);
    this.pendingPlanReview.set(null);
    this.pendingEpicFinalResolution.set(null);
    this.pendingModelFallback.set(null);
    this.pendingFlowRecovery.set(null);
    this.activeFlowStagePlan.set(null);
    this.activeTurnAutoChallenged.set(false);
  }
}