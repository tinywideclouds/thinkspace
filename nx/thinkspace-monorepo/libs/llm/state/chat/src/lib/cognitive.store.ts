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
  public expandedDigestIds = signal<Set<string>>(new Set());
  public loadingDigestIds = signal<Set<string>>(new Set());
  public activeWorkbench = signal<FileContextMetaData[]>([]);

  /**
   * Chronologically ordered DigestMeta chapters (UUIDv7 lexical order) for rendering
   * the interactive Table of Contents above or inline with recent working memory.
   */
  public digestChapters = computed<DigestMeta[]>(() =>
    Object.values(this.activeDigests()).sort((a, b) => a.id.localeCompare(b.id))
  );

  /**
   * Maps each summarized raw event ID to its owning DigestMeta ID so the timeline
   * can collapse digested turns into expandable chapter cards by default.
   */
  public summarizedEventToDigestMap = computed(() => {
    const map = new Map<string, string>();
    for (const digest of this.digestChapters()) {
      for (const eventId of digest.summarizedEvents || []) {
        if (eventId && !map.has(eventId)) {
          map.set(eventId, digest.id);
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

  public activeFlowStagePlan = signal<FlowStagePlanConfig | null>(null);
  public activeTurnAutoChallenged = signal<boolean>(false);

  public autoApproveContext = signal<boolean>(false);

  public isDigestExpanded(digestId: string): boolean {
    return this.expandedDigestIds().has(digestId);
  }

  public toggleDigestChapter(digestId: string): boolean {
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

  public async copyFullContextPreview(previewId: string): Promise<void> {
    const pending = this.pendingContextReview();
    const spaceId = this.thinkspace.activeSpaceId() || pending?.spaceId;
    const chatId = this.thinkspace.activeChatId() || pending?.chatId;

    if (!previewId || !spaceId || !chatId) {
      console.warn('[CognitiveStore] Missing previewId, spaceId, or chatId for preview fetch');
      return;
    }

    const params = new HttpParams().set('space', spaceId);
    const url = `/api/previews/${encodeURIComponent(chatId)}/${encodeURIComponent(previewId)}`;

    try {
      const markdown = await firstValueFrom(
        this.httpClient.get(url, { params, responseType: 'text' })
      );
      await navigator.clipboard.writeText(markdown);
    } catch (error) {
      console.error(`[CognitiveStore] Failed to fetch context preview ${previewId}`, error);
    }
  }

  public clearSession(): void {
    this.activeFocus.set(null);
    this.activeDigests.set({});
    this.expandedDigestIds.set(new Set());
    this.loadingDigestIds.set(new Set());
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
    this.activeFlowStagePlan.set(null);
    this.activeTurnAutoChallenged.set(false);
  }
}