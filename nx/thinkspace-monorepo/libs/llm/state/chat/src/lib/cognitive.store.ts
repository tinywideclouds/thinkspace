import { Injectable, computed, inject, signal } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import {
  AttentionFocus,
  CandidateReviewRequest,
  DigestMeta,
  EpicFinalResolutionPrompt,
  FileContextMetaData,
  FlowStagePlanConfig,
  ModelFallbackRequest,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
} from '@org/llm-core-facade';
import { ThinkspaceStateService } from './thinkspace-state.service';

export interface PendingScaffoldRequest {
  targetThinkState: string;
  reasoning: string;
  runtime?: string;
  image?: string;
  scaffoldDirectories?: string[];
}

export type DigestTagsByEventMap = Map<string, string[]>;
type StringSet = Set<string>;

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
  private httpClient = inject(HttpClient);
  private thinkspace = inject(ThinkspaceStateService);

  public activeFocus = signal<AttentionFocus | null>(null);
  public activeDigests = signal<Record<string, DigestMeta>>({});
  public expandedDigestIds = signal<StringSet>(new Set());
  public loadingDigestIds = signal<StringSet>(new Set());
  public hasMoreDigests = signal<boolean>(false);
  public isLoadingMoreDigests = signal<boolean>(false);

  /** UI-pinned digest IDs (kept in TOC top strip / immune to HUD hiding without costing LLM tokens) */
  public pinnedDigestUiIds = signal<StringSet>(new Set());
  /** UI-pinned chat event IDs (immune to 2-layer DOM/memory eviction without costing LLM tokens) */
  public pinnedTurnUiIds = signal<StringSet>(new Set());

  public activeWorkbench = signal<FileContextMetaData[]>([]);

  /**
   * Chronologically ordered DigestMeta entries (UUIDv7 lexical order) for the left Slide-Over TOC.
   */
  public digestChapters = computed<DigestMeta[]>(() =>
    Object.values(this.activeDigests()).sort((a, b) => a.id.localeCompare(b.id))
  );

  public oldestDigestCursor = computed<string>(() => {
    const chapters = this.digestChapters();
    return chapters.length > 0 ? chapters[0].id : '';
  });

  /**
   * Reactive signal mapping each summarized event ID to the union of `#tags` from all
   * Digests that summarize it, so raw chat blocks automatically inherit rich digest tags.
   */
  public eventInheritedTags = computed<DigestTagsByEventMap>(() => {
    const map: DigestTagsByEventMap = new Map();
    for (const digest of this.digestChapters()) {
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
  public pendingReview = signal<CandidateReviewRequest | null>(null);
  public pendingReviewBranch = computed<string | null>(() => this.pendingReview()?.branch ?? null);
  public pendingScaffold = signal<PendingScaffoldRequest | null>(null);
  public pendingPhaseGate = signal<PhaseGateState | null>(null);
  public pendingPlanReview = signal<PlanReviewRequest | null>(null);
  public pendingEpicFinalResolution = signal<EpicFinalResolutionPrompt | null>(null);
  public pendingModelFallback = signal<ModelFallbackRequest | null>(null);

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

    const params = new HttpParams().set('space', spaceId);
    const url = `/api/previews/${encodeURIComponent(chatId)}/${encodeURIComponent(previewId)}`;

    try {
      const markdown = await firstValueFrom(
        this.httpClient.get(url, { params, responseType: 'text' })
      );
      await navigator.clipboard.writeText(markdown);
      return true;
    } catch (error) {
      console.error(`[CognitiveStore] Failed to fetch context preview ${previewId}`, error);
      return false;
    }
  }

  public clearSession(): void {
    this.activeFocus.set(null);
    this.activeDigests.set({});
    this.expandedDigestIds.set(new Set());
    this.loadingDigestIds.set(new Set());
    this.hasMoreDigests.set(false);
    this.isLoadingMoreDigests.set(false);
    this.pinnedDigestUiIds.set(new Set());
    this.pinnedTurnUiIds.set(new Set());
    this.activeWorkbench.set([]);
    this.resetTurn();
  }

  public resetTurn(): void {
    this.pendingContextReview.set(null);
    this.pendingStrategy.set(false);
    this.pendingStrategyCanChallenge.set(false);
    this.pendingReview.set(null);
    this.pendingScaffold.set(null);
    this.pendingPhaseGate.set(null);
    this.pendingPlanReview.set(null);
    this.pendingEpicFinalResolution.set(null);
    this.pendingModelFallback.set(null);
    this.activeFlowStagePlan.set(null);
    this.activeTurnAutoChallenged.set(false);
  }
}