import { DestroyRef, Injectable, signal, inject, effect, untracked } from '@angular/core';
import { Subscription } from 'rxjs';
import {
  AppEvent,
  BranchJoinMode,
  ContextStage,
  DelegationStrategy,
  DigestMeta,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
  FlowExecutionChatItem,
  FlowStagePlanConfig,
  ModelFallbackAction,
  ModelFallbackScope,
  PhaseGateAction,
  PreviewContext,
  ProjectionCoordinate,
  StartAsideOptions,
  SubmitAsidePromptOptions,
  SubmitPromptOptions,
  TimelineGapItem,
} from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';
import { ChatApiService, ChatSocketService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { TimelineStore } from './timeline.store';
import { AsideStore } from './aside.store';
import { FlowStore } from './flow.store';
import { CognitiveStore, createDefaultFlowStagePlanConfig } from './cognitive.store';
import { GraphStore, ProjectionKey } from './graph.store';
import { UiSettingsService } from './ui-settings.service';

export interface SubmitPromptInput extends SubmitPromptOptions {
  text: string;
}

export interface SubmitAsidePromptInput extends SubmitAsidePromptOptions {
  text: string;
}

function isAsideProjection(projectionId: string | undefined): boolean {
  return Boolean(projectionId && projectionId.startsWith('aside-'));
}

function isTurnTerminalTelemetry(eventType: string): boolean {
  const lower = (eventType || '').trim().toLowerCase();
  return (
    lower === 'turn_complete' ||
    lower === 'turn_completed' ||
    lower === 'aside_complete' ||
    lower === 'aside_turn_complete' ||
    lower === 'done'
  );
}

function isDelegationLeadInMessage(text: string): boolean {
  return (
    text.startsWith('Delegating ') ||
    text.startsWith('Collaborating ') ||
    text.startsWith('Exploring ') ||
    text.startsWith('Executing ') ||
    text.startsWith('Planning ')
  );
}

function extractWorkerInstructionsFromPreview(
  previewContext: PreviewContext,
  runningFlow: FlowExecutionChatItem | null
): Record<string, string> {
  const instructions: Record<string, string> = {};
  if (runningFlow && runningFlow.agents.length > 0) {
    for (const agent of runningFlow.agents) {
      if (agent.agentId && agent.instruction) {
        instructions[agent.agentId] = agent.instruction;
      }
    }
    if (Object.keys(instructions).length > 0) {
      return instructions;
    }
  }

  let branchIndex = 1;
  for (const entry of previewContext.recentHistory) {
    const match = /^\[([^\]]+)\]\s*([\s\S]*)$/.exec(entry);
    if (!match) {
      continue;
    }
    const rawRole = match[1].trim();
    const content = match[2].trim();
    if (!content || rawRole === 'user' || rawRole === 'assistant' || rawRole === 'model') {
      continue;
    }
    const agentId = rawRole === 'catalyst' ? `agent-${branchIndex}` : rawRole;
    instructions[agentId] = content;
    branchIndex++;
  }
  return instructions;
}

@Injectable({ providedIn: 'root' })
export class ChatConnectionService {
  private destroyRef = inject(DestroyRef);
  private chatApi = inject(ChatApiService);
  private socket = inject(ChatSocketService);
  private workspace = inject(ThinkspaceStateService);
  private timeline = inject(TimelineStore);
  private aside = inject(AsideStore);
  private flow = inject(FlowStore);
  private cognitive = inject(CognitiveStore);
  private graphStore = inject(GraphStore);
  private uiSettings = inject(UiSettingsService);

  public connected = signal<boolean>(false);
  public isTurnRunning = signal<boolean>(false);
  public turnActivityMessage = signal<string>('');

  private wsSub: Subscription | null = null;
  private lastHydratedCoordinate = '';
  private pendingPaginationChatKey: string | null = null;
  private baselineWorkerInstructions: Record<string, string> = {};
  private queuedAsidePrompts: SubmitAsidePromptInput[] = [];

  constructor() {
    this.destroyRef.onDestroy(() => {
      this.wsSub?.unsubscribe();
      this.wsSub = null;
    });

    effect(() => {
      const socketConnected = this.socket.connected();
      if (this.wsSub !== null) {
        this.connected.set(socketConnected);
      }
    });

    effect(() => {
      const isConnected = this.connected();
      const spaceId = this.workspace.activeSpaceId();
      const chatId = this.workspace.activeChatId();

      if (!isConnected || !spaceId || !chatId) {
        this.lastHydratedCoordinate = '';
        return;
      }

      const coordKey = `${spaceId}:${chatId}`;
      if (this.lastHydratedCoordinate === coordKey) {
        return;
      }
      this.lastHydratedCoordinate = coordKey;

      untracked(() => {
        this.clearSession();
        this.loadInitialHistory();
      });
    });
  }

  private markTurnIdle(): void {
    this.isTurnRunning.set(false);
    this.turnActivityMessage.set('');
  }

  private protectedProjectionKeys(): ReadonlySet<ProjectionKey> {
    return this.aside.protectedProjectionKeys();
  }

  public reportViewportAnchor(anchorEventId: string, force = false): void {
    this.timeline.reportViewportAnchor(
      anchorEventId,
      this.cognitive.pinnedTurnUiIds(),
      force,
      this.protectedProjectionKeys()
    );
  }

  public connect(url: string): void {
    this.wsSub?.unsubscribe();
    this.wsSub = this.socket.connect(url).subscribe({
      next: (domainEvent) => {
        this.routeIncomingEvent(domainEvent);
      },
      error: (err) => {
        this.flow.appendSystemLog('ERROR', `Connection error: ${err}`);
        this.markTurnIdle();
        this.aside.markAsideIdle();
        this.connected.set(false);
      },
      complete: () => {
        this.flow.appendSystemLog('INFO', 'Connection closed.');
        this.markTurnIdle();
        this.aside.markAsideIdle();
        this.connected.set(false);
      },
    });

    this.connected.set(this.socket.connected());
  }

  public disconnect(): void {
    this.wsSub?.unsubscribe();
    this.wsSub = null;
    this.socket.disconnect();
    this.markTurnIdle();
    this.aside.markAsideIdle();
    this.connected.set(false);
  }

  public clearSession(): void {
    this.pendingPaginationChatKey = null;
    this.baselineWorkerInstructions = {};
    this.queuedAsidePrompts = [];
    this.markTurnIdle();
    this.aside.clearSession();
    this.graphStore.clear();
    this.flow.clearSession();
    this.cognitive.clearSession();
    this.timeline.setHistoryMetadata('', false, 'main');
  }

  public submitPrompt(input: string | SubmitPromptInput): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    const req: SubmitPromptInput = typeof input === 'string' ? { text: input } : input;

    this.baselineWorkerInstructions = {};
    this.isTurnRunning.set(true);
    this.turnActivityMessage.set('Thinking...');
    this.flow.resetTurn();
    this.cognitive.resetTurn();

    const submitOptions: SubmitPromptOptions = {
      flowOverride: req.flowOverride,
      roleOverride: req.roleOverride,
      additionalContext: req.additionalContext,
      ...(req.targetFlow !== undefined ? { targetFlow: req.targetFlow } : {}),
      ...(req.contextSources && req.contextSources.length > 0
        ? { contextSources: req.contextSources }
        : {}),
    };

    this.socket.submitPrompt(req.text, spaceId, chatId, submitOptions);
  }

  public startAside(options?: StartAsideOptions): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    if (this.aside.isStartingAside()) {
      if (options?.initialPrompt?.trim() || options?.contextSources?.length) {
        this.queuedAsidePrompts.push({
          text: options.initialPrompt || '',
          contextSources: options.contextSources,
        });
      }
      return;
    }

    const hasInitialTurn =
      Boolean(options?.initialPrompt?.trim()) ||
      Boolean(options?.contextSources && options.contextSources.length > 0);

    this.aside.openDrawer(options?.forkPoint, this.isTurnRunning());
    this.aside.isStartingAside.set(true);
    if (hasInitialTurn) {
      this.aside.isAsideTurnRunning.set(true);
      this.aside.asideActivityMessage.set('Thinking...');
    }

    this.socket.startAside(spaceId, chatId, options);
  }

  public submitAsidePrompt(input: string | SubmitAsidePromptInput, asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const req: SubmitAsidePromptInput = typeof input === 'string' ? { text: input } : input;
    const branch = (asideBranch || this.aside.activeAsideBranch() || '').trim();
    if (!spaceId || !chatId) return;

    if (!branch) {
      if (this.aside.isStartingAside()) {
        this.queuedAsidePrompts.push(req);
        return;
      }
      this.startAside({
        forkPoint: this.aside.forkPointId() || undefined,
        initialPrompt: req.text,
        contextSources: req.contextSources,
      });
      return;
    }

    this.aside.expandedAsideBranch.set(branch);
    this.aside.isDrawerOpen.set(true);
    this.aside.asideError.set(null);
    this.aside.isAsideTurnRunning.set(true);
    this.aside.asideActivityMessage.set('Thinking...');

    this.socket.submitAsidePrompt(spaceId, chatId, branch, req.text, {
      additionalContext: req.additionalContext,
      contextSources: req.contextSources,
    });
  }

  public rejoinAside(mode?: BranchJoinMode, asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const branch = (asideBranch || this.aside.activeAsideBranch() || '').trim();
    if (!spaceId || !chatId || !branch) return;

    const effectiveMode: BranchJoinMode =
      mode ||
      this.aside.selectedRejoinMode() ||
      this.uiSettings.defaultAsideRejoinMode() ||
      'splice';

    this.aside.asideError.set(null);
    this.aside.isRejoining.set(true);
    this.aside.asideActivityMessage.set(
      effectiveMode === 'splice'
        ? 'Rejoining onto main timeline...'
        : 'Distilling digest & rejoining...'
    );

    this.socket.rejoinAside(spaceId, chatId, branch, effectiveMode);
  }

  public cancelAsideTurn(asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const branch = (asideBranch ?? this.aside.activeAsideBranch() ?? '').trim();

    this.aside.markAsideIdle();

    if (spaceId && chatId) {
      this.socket.cancelAsideTurn(spaceId, chatId, branch);
    }
  }

  public retryTurn(
    targetEventId: string,
    options?: Pick<SubmitPromptOptions, 'roleOverride' | 'targetFlow' | 'flowOverride'>
  ): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId || !targetEventId) return;

    this.baselineWorkerInstructions = {};
    this.isTurnRunning.set(true);
    this.turnActivityMessage.set('Thinking...');
    this.flow.resetTurn();
    this.cognitive.resetTurn();

    this.graphStore.patchNodeMetadata(targetEventId, {
      delivery_status: '',
      delivery_error: '',
    });

    this.socket.retryTurn(spaceId, chatId, targetEventId, options);
  }

  public cancelTurn(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    this.baselineWorkerInstructions = {};
    this.markTurnIdle();
    this.cognitive.resetTurn();
    this.flow.appendSystemLog('INFO', 'Turn cancellation requested.');

    if (spaceId && chatId) {
      this.socket.cancelTurn(spaceId, chatId);
    }
  }

  public loadInitialHistory(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    const digestLimit = this.uiSettings.digestLimit();
    this.pendingPaginationChatKey = null;
    this.timeline.isLoadingHistory.set(true);
    this.socket.loadHistory(
      spaceId,
      chatId,
      '',
      this.uiSettings.pagination().size,
      digestLimit
    );
  }

  public loadHistoryPage(): void {
    if (this.timeline.isLoadingHistory() || !this.timeline.hasMore()) return;
    const cursor = this.timeline.nextCursor();
    if (!cursor) return;

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.pendingPaginationChatKey = `${spaceId}:${chatId}`;
    this.timeline.isLoadingHistory.set(true);
    this.socket.loadHistory(spaceId, chatId, cursor, this.uiSettings.pagination().size);
  }

  public async loadPreviousDigests(): Promise<DigestMeta[]> {
    if (this.cognitive.isLoadingMoreDigests()) {
      return [];
    }
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const cursor = this.cognitive.oldestDigestCursor();
    if (!spaceId || !chatId || !cursor) {
      return [];
    }

    const limit = this.uiSettings.digestLimit();
    this.cognitive.isLoadingMoreDigests.set(true);
    try {
      const mapped = await this.chatApi.getDigests(spaceId, chatId, cursor, limit);
      this.cognitive.upsertDigests(mapped);
      this.cognitive.hasMoreDigests.set(mapped.length >= limit);
      return mapped;
    } catch (error) {
      console.error('[ChatConnectionService] Failed loading previous digests', error);
      return [];
    } finally {
      this.cognitive.isLoadingMoreDigests.set(false);
    }
  }

  public loadMoreDigests(): Promise<DigestMeta[]> {
    return this.loadPreviousDigests();
  }

  public async jumpToDigest(digestId: string): Promise<boolean> {
    const digest = this.cognitive.activeDigests()[digestId];
    const eventIds = digest?.summarizedEvents ?? [];
    if (eventIds.length === 0) {
      return false;
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.timeline.activeProjectionId() || 'main';
    if (!spaceId || !chatId) {
      return false;
    }

    const coordinate = { spaceId, chatId, projectionId };
    const key = GraphStore.makeKey(coordinate);
    const mountedSet = new Set(this.graphStore.projections().get(key) || []);
    const firstId = eventIds[0];

    if (mountedSet.has(firstId)) {
      this.timeline.requestScrollToEvent(firstId, eventIds);
      this.timeline.reportViewportAnchor(
        firstId,
        this.cognitive.pinnedTurnUiIds(),
        true,
        this.protectedProjectionKeys()
      );
      return true;
    }

    if (!this.uiSettings.digestClickLoadsBlocks()) {
      return false;
    }

    this.cognitive.loadingDigestIds.update((set) => new Set(set).add(digestId));
    try {
      const cache = this.graphStore.nodes();
      const missingIds = eventIds.filter((id) => id && !cache.has(id));

      if (missingIds.length > 0) {
        const mappedItems = await this.chatApi.getEventsByIds(spaceId, chatId, missingIds);
        if (mappedItems.length > 0) {
          this.graphStore.upsert(mappedItems);
        }
      }

      const chapters = this.cognitive.digestChapters();
      const isVeryFirstDigest =
        chapters.length > 0 &&
        chapters[0].id === digestId &&
        !this.cognitive.hasMoreDigests();

      this.graphStore.upsertIslandSegment(coordinate, eventIds, !isVeryFirstDigest);
      this.timeline.reportViewportAnchor(
        firstId,
        this.cognitive.pinnedTurnUiIds(),
        true,
        this.protectedProjectionKeys()
      );
      this.timeline.requestScrollToEvent(firstId, eventIds);
      return true;
    } catch (error) {
      console.error(`[ChatConnectionService] Failed jumping to digest ${digestId}`, error);
      return false;
    } finally {
      this.cognitive.loadingDigestIds.update((set) => {
        const next = new Set(set);
        next.delete(digestId);
        return next;
      });
    }
  }

  public async fillTimelineGap(gap: TimelineGapItem): Promise<void> {
    if (gap.isTrailing) {
      this.loadInitialHistory();
      return;
    }
    if (!gap.beforeEventId) {
      return;
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.timeline.activeProjectionId() || 'main';
    if (!spaceId || !chatId) return;

    const pageSize = this.uiSettings.pagination().size || 20;

    try {
      const mapped = await this.chatApi.getEventsWindow(
        spaceId,
        chatId,
        gap.beforeEventId,
        pageSize,
        gap.afterEventId || undefined
      );

      if (mapped.length > 0) {
        this.graphStore.upsert(mapped);
      }

      const sealed = mapped.length < pageSize;
      this.graphStore.resolveGapBefore(
        { spaceId, chatId, projectionId },
        gap.beforeEventId,
        mapped.map((m) => m.id),
        sealed
      );
    } catch (error) {
      console.error('[ChatConnectionService] Failed filling timeline gap', error);
    }
  }

  public async tombstoneTurns(eventIds: string[]): Promise<void> {
    const cleanIds = eventIds.filter(Boolean);
    if (cleanIds.length === 0) return;

    this.markNodesHiddenLocally(cleanIds);

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    await Promise.all(
      cleanIds.map((id) =>
        this.chatApi
          .tombstoneEvent(spaceId, chatId, id)
          .catch((err) =>
            console.error(`[ChatConnectionService] Failed tombstoning event ${id}`, err)
          )
      )
    );
  }

  public async detachTurns(eventIds: string[], reason = 'Detached from timeline'): Promise<void> {
    const cleanIds = eventIds.filter(Boolean);
    if (cleanIds.length === 0) return;

    this.markNodesHiddenLocally(cleanIds);

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    await Promise.all(
      cleanIds.map((id) =>
        this.chatApi
          .detachEvent(spaceId, chatId, id, reason)
          .catch((err) =>
            console.error(`[ChatConnectionService] Failed detaching event ${id}`, err)
          )
      )
    );
  }

  private markNodesHiddenLocally(eventIds: string[]): void {
    const idSet = new Set(eventIds);
    this.graphStore.nodes.update((map) => {
      const next = new Map(map);
      for (const id of idSet) {
        const existing = next.get(id);
        if (existing) {
          next.set(id, { ...existing, tombstoned: true });
        }
      }
      return next;
    });
  }

  public async setTurnPin(
    eventIds: string[],
    options: { pinUI?: boolean; pinContext?: boolean }
  ): Promise<void> {
    const cleanIds = eventIds.filter(Boolean);
    if (cleanIds.length === 0) return;

    const effectivePinUI = options.pinContext === true ? true : options.pinUI;

    if (effectivePinUI !== undefined) {
      this.cognitive.setTurnUiPin(cleanIds, effectivePinUI);
    }

    const metaPatch: Record<string, string> = {};
    if (effectivePinUI !== undefined) {
      metaPatch['pinned_ui'] = effectivePinUI ? 'true' : '';
    }
    if (options.pinContext !== undefined) {
      metaPatch['pinned_context'] = options.pinContext ? 'true' : '';
    }

    for (const id of cleanIds) {
      this.graphStore.patchNodeMetadata(id, metaPatch);
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    await Promise.all(
      cleanIds.map((id) =>
        this.chatApi
          .pinEvent(spaceId, chatId, id, {
            pinUi: effectivePinUI,
            pinContext: options.pinContext,
          })
          .catch((err) => console.error(`[ChatConnectionService] Failed pinning event ${id}`, err))
      )
    );
  }

  public async setDigestPin(
    digestId: string,
    options: { pinUI?: boolean; pinContext?: boolean }
  ): Promise<void> {
    if (!digestId) return;

    if (options.pinUI !== undefined) {
      this.cognitive.toggleDigestUiPin(digestId, options.pinUI);
    } else if (options.pinContext === true) {
      this.cognitive.toggleDigestUiPin(digestId, true);
    }

    if (options.pinContext === undefined) {
      return;
    }

    const existing = this.cognitive.activeDigests()[digestId];
    if (existing) {
      this.cognitive.upsertDigests([{ ...existing, isSticky: options.pinContext }]);
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    try {
      const updated = await this.chatApi.patchDigest(spaceId, chatId, digestId, {
        isSticky: options.pinContext,
      });
      if (updated.id) {
        this.cognitive.upsertDigests([updated]);
      }
    } catch (error) {
      console.error(`[ChatConnectionService] Failed updating sticky digest ${digestId}`, error);
    }
  }

  public loadSubGraph(graphId: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.socket.loadSubGraph(spaceId, chatId, graphId);
  }

  public submitContextApproval(
    approved: boolean,
    paths: string[] = [],
    indices: number[] = [],
    branchInstructions?: Record<string, string>,
    stagePlan?: FlowStagePlanConfig | null
  ): void {
    const pendingPreview = this.cognitive.pendingContextReview();
    const isWorkerStage = pendingPreview?.stage === ContextStage.WORKER;

    if (stagePlan !== undefined) {
      this.cognitive.setFlowStagePlan(stagePlan);
    }

    const activeStagePlan = this.cognitive.activeFlowStagePlan();
    let effectiveBranchInstructions: Record<string, string> = {};

    if (branchInstructions && Object.keys(branchInstructions).length > 0) {
      effectiveBranchInstructions = { ...branchInstructions };
    } else if (approved && isWorkerStage && activeStagePlan) {
      for (const [agentId, instruction] of Object.entries(activeStagePlan.branchInstructions)) {
        const trimmed = instruction.trim();
        if (trimmed && trimmed !== (this.baselineWorkerInstructions[agentId] || '').trim()) {
          effectiveBranchInstructions[agentId] = trimmed;
        }
      }
    }

    this.cognitive.pendingContextReview.set(null);
    this.baselineWorkerInstructions = {};

    if (!approved) {
      this.markTurnIdle();
      this.cognitive.activeFlowStagePlan.set(null);
      this.flow.appendSystemLog('INFO', 'Context review cancelled by user.');
    } else {
      this.isTurnRunning.set(true);
      this.turnActivityMessage.set(
        isWorkerStage ? 'Running worker branches...' : 'Thinking...'
      );
    }

    this.socket.approveContext(approved, paths, indices, effectiveBranchInstructions);
  }

  public selectStrategy(decision: {
    strategy: DelegationStrategy;
    autoAccept: boolean;
    challengeRetention?: ChallengeRetention | '';
  }): void {
    this.flow.resetTurn();
    this.cognitive.pendingStrategy.set(false);
    this.cognitive.pendingStrategyCanChallenge.set(false);
    this.cognitive.pendingEpicFinalResolution.set(null);
    if (
      decision.strategy === DelegationStrategy.SKIP ||
      decision.strategy === DelegationStrategy.MANUAL
    ) {
      this.markTurnIdle();
    } else {
      this.isTurnRunning.set(true);
      this.turnActivityMessage.set('Synthesizing & verifying candidates...');
    }
    if (decision.strategy !== DelegationStrategy.CHALLENGE) {
      this.cognitive.activeFlowStagePlan.set(null);
    }
    this.socket.selectStrategy(
      decision.strategy,
      decision.autoAccept,
      decision.challengeRetention || ''
    );
  }

  public submitEpicFinalResolution(
    action: EpicFinalAction,
    options?: { autoAccept?: boolean; challengeRetention?: ChallengeRetention | '' }
  ): void {
    switch (action) {
      case 'manual_review':
        this.selectStrategy({ strategy: DelegationStrategy.MANUAL, autoAccept: false });
        break;
      case 'assisted_review':
        this.selectStrategy({ strategy: DelegationStrategy.REVIEW, autoAccept: false });
        break;
      case 'auto_refine':
        this.selectStrategy({
          strategy: DelegationStrategy.REFINE,
          autoAccept: options?.autoAccept ?? true,
        });
        break;
      case 'adversarial_audit':
        this.selectStrategy({
          strategy: DelegationStrategy.CHALLENGE,
          autoAccept: false,
          challengeRetention: options?.challengeRetention || '',
        });
        break;
      case 'cancel':
        this.selectStrategy({ strategy: DelegationStrategy.SKIP, autoAccept: false });
        break;
    }
  }

  public submitReview(decision: {
    selectedBranch?: string;
    accepted: boolean;
    reason: string;
  }): void {
    this.flow.resetTurn();
    const activeReview = this.cognitive.pendingReview();
    this.cognitive.pendingReview.set(null);
    this.cognitive.pendingEpicFinalResolution.set(null);
    this.markTurnIdle();

    const targetBranch = decision.accepted
      ? decision.selectedBranch || activeReview?.branch || ''
      : '';

    this.socket.submitReviewDecision(targetBranch, decision.accepted, decision.reason);
  }

  public submitScaffoldDecision(approved: boolean): void {
    this.flow.resetTurn();
    this.cognitive.pendingScaffold.set(null);
    if (!approved) {
      this.markTurnIdle();
    } else {
      this.isTurnRunning.set(true);
      this.turnActivityMessage.set('Provisioning environment...');
    }
    this.flow.appendSystemLog(
      'INFO',
      approved ? 'Environment scaffolding approved.' : 'Environment scaffolding denied.'
    );
    this.socket.submitScaffoldDecision(approved);
  }

  public submitPhaseGateDecision(decision: {
    action: PhaseGateAction;
    guidance?: string;
  }): void {
    this.flow.resetTurn();
    this.cognitive.pendingPhaseGate.set(null);
    if (decision.action === PhaseGateAction.STOP) {
      this.markTurnIdle();
    } else {
      this.isTurnRunning.set(true);
      this.turnActivityMessage.set('Advancing to next phase...');
    }
    this.socket.submitPhaseGateDecision(decision.action, decision.guidance || '');
  }

  public submitPlanReviewDecision(decision: {
    approved: boolean;
    tunedPlan?: EpicGraphPlan;
    reason?: string;
  }): void {
    const fallbackPlan = this.cognitive.pendingPlanReview()?.plan;
    this.cognitive.pendingPlanReview.set(null);
    if (!decision.approved) {
      this.markTurnIdle();
    } else {
      this.isTurnRunning.set(true);
      this.turnActivityMessage.set('Executing planned waves...');
    }
    this.flow.appendSystemLog(
      'INFO',
      decision.approved ? 'Epic blueprint approved.' : 'Epic blueprint cancelled.'
    );
    this.socket.submitPlanReviewDecision(
      decision.approved,
      decision.tunedPlan ?? fallbackPlan,
      decision.reason || ''
    );
  }

  public submitModelFallbackDecision(decision: {
    action: ModelFallbackAction;
    scope?: ModelFallbackScope | '';
  }): void {
    const pending = this.cognitive.pendingModelFallback();
    this.cognitive.pendingModelFallback.set(null);

    if (decision.action === 'cancel') {
      this.markTurnIdle();
    } else {
      this.isTurnRunning.set(true);
      const chosenModel =
        decision.action === 'use_fallback'
          ? pending?.fallbackModel || 'fallback model'
          : pending?.primaryModel || 'primary model';
      this.turnActivityMessage.set(`Thinking (${chosenModel})...`);
    }

    this.socket.submitModelFallbackDecision(decision.action, decision.scope || '');

    if (decision.scope && decision.scope !== 'ask') {
      void this.workspace.loadSpaceSettings();
    }
  }

  public setPhaseGatePaused(paused: boolean): void {
    const current = this.cognitive.pendingPhaseGate();
    if (!current || current.paused === paused) {
      return;
    }
    this.socket.pausePhaseGate(paused);
  }

  public pausePhaseGateOnActivity(): void {
    const current = this.cognitive.pendingPhaseGate();
    if (!current || current.paused || current.autoContinueAt === null) {
      return;
    }
    this.setPhaseGatePaused(true);
  }

  public forkChat(targetEventId: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.pendingPaginationChatKey = null;
    this.socket.forkChat(spaceId, chatId, targetEventId);
  }

  public inlineEdit(targetEventId: string, newText: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.socket.inlineEdit(spaceId, chatId, targetEventId, newText);
  }

  public switchBranch(targetBranch: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.pendingPaginationChatKey = null;
    this.markTurnIdle();
    this.aside.clearSession();
    this.graphStore.clear();
    this.timeline.isLoadingHistory.set(true);

    this.socket.switchBranch(spaceId, chatId, targetBranch);
  }

  private findActiveRunningFlow(prefix?: 'epic-' | 'flow-'): FlowExecutionChatItem | null {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.timeline.activeProjectionId() || 'main';

    const items =
      spaceId && chatId
        ? this.graphStore.getProjectionItems({ spaceId, chatId, projectionId })
        : Array.from(this.graphStore.nodes().values());

    for (let i = items.length - 1; i >= 0; i--) {
      const item = items[i];
      if (
        item.type === 'flow_execution' &&
        item.status === 'RUNNING' &&
        (!prefix || item.flowId.startsWith(prefix))
      ) {
        return item;
      }
    }
    return null;
  }

  private buildEpicFinalResolutionPrompt(
    epicItem: FlowExecutionChatItem,
    canChallenge: boolean
  ): EpicFinalResolutionPrompt {
    const packages = epicItem.epicPlan?.packages ?? [];
    const completedPackages = packages.filter((pkg) => pkg.status === 'completed').length;
    const primaryAgent = epicItem.agents[0];
    const branchName =
      primaryAgent?.targetRef ||
      (primaryAgent?.candidateId ? `candidate/${primaryAgent.candidateId}` : '');

    return {
      epicFlowId: epicItem.flowId,
      goal: epicItem.epicPlan?.goal || epicItem.task,
      branchName,
      completedPackages,
      totalPackages: packages.length,
      summary: epicItem.content || '',
      canChallenge,
    };
  }

  private handleRequestStrategyGate(active: boolean, canChallenge: boolean): void {
    if (!active) {
      this.cognitive.pendingStrategy.set(false);
      this.cognitive.pendingStrategyCanChallenge.set(false);
      this.cognitive.pendingEpicFinalResolution.set(null);
      return;
    }

    const stagePlan = this.cognitive.activeFlowStagePlan();
    if (stagePlan) {
      const alreadyChallenged = this.cognitive.activeTurnAutoChallenged();
      if (stagePlan.challengePreset === 'auto' && canChallenge && !alreadyChallenged) {
        this.cognitive.activeTurnAutoChallenged.set(true);
        this.selectStrategy({
          strategy: DelegationStrategy.CHALLENGE,
          autoAccept: false,
          challengeRetention: stagePlan.challengeRetention,
        });
        return;
      }

      if (stagePlan.fanInPreset !== 'ask_at_gate') {
        const mappedStrategy =
          stagePlan.fanInPreset === 'refine'
            ? DelegationStrategy.REFINE
            : stagePlan.fanInPreset === 'review'
              ? DelegationStrategy.REVIEW
              : DelegationStrategy.MANUAL;
        this.selectStrategy({
          strategy: mappedStrategy,
          autoAccept: stagePlan.fanInPreset === 'refine' ? stagePlan.autoAccept : false,
          challengeRetention: stagePlan.challengeRetention,
        });
        return;
      }
    }

    const runningEpic = this.findActiveRunningFlow('epic-');
    if (runningEpic) {
      this.cognitive.pendingStrategy.set(false);
      this.cognitive.pendingStrategyCanChallenge.set(false);
      this.cognitive.pendingEpicFinalResolution.set(
        this.buildEpicFinalResolutionPrompt(runningEpic, canChallenge)
      );
      return;
    }

    const allowChallengeAtGate = canChallenge && stagePlan?.challengePreset !== 'off';
    this.cognitive.pendingStrategy.set(true);
    this.cognitive.pendingStrategyCanChallenge.set(allowChallengeAtGate);
  }

  private resolveChatStreamCoordinate(
    nodeId: string,
    explicit?: ProjectionCoordinate
  ): ProjectionCoordinate | null {
    if (!explicit?.projectionId && this.aside.hasActiveAside()) {
      console.warn(
        `[ChatConnectionService] chat_stream for node ${nodeId} arrived without coordinate.projectionId while an aside branch is active.`
      );
    }

    const spaceId = explicit?.spaceId || this.workspace.activeSpaceId() || '';
    const chatId = explicit?.chatId || this.workspace.activeChatId() || '';
    const projectionId =
      explicit?.projectionId || this.timeline.activeProjectionId() || 'main';

    if (!spaceId || !chatId) {
      return null;
    }
    return { spaceId, chatId, projectionId };
  }

  private isCurrentChat(spaceId: string, chatId: string): boolean {
    return (
      this.workspace.activeSpaceId() === spaceId &&
      this.workspace.activeChatId() === chatId
    );
  }

  private routeIncomingEvent(event: AppEvent): void {
    switch (event.type) {
      case 'aside_started': {
        if (!this.isCurrentChat(event.spaceId, event.chatId)) {
          this.queuedAsidePrompts = [];
          break;
        }
        this.aside.onAsideStarted(event.asideBranch, event.forkPoint);
        this.loadSubGraph(event.asideBranch);
        if (this.queuedAsidePrompts.length > 0) {
          const pending = [...this.queuedAsidePrompts];
          this.queuedAsidePrompts = [];
          for (const item of pending) {
            this.submitAsidePrompt(item, event.asideBranch);
          }
        }
        break;
      }

      case 'aside_rejoined': {
        if (!this.isCurrentChat(event.spaceId, event.chatId)) {
          break;
        }
        if (event.digests.length > 0) {
          this.cognitive.upsertDigests(event.digests);
        }
        this.aside.completeRejoin({
          asideBranch: event.asideBranch,
          mode: event.mode,
          joinNodeId: event.joinNodeId,
          digestId: event.digests[0]?.id,
        });
        if (event.mode === 'splice') {
          this.loadInitialHistory();
        }
        break;
      }

      case 'sync_history': {
        this.graphStore.upsert(event.recentEvents);

        if (event.coordinate) {
          const historyIds = event.recentEvents.map((e) => e.id);
          const chatKey = `${event.coordinate.spaceId}:${event.coordinate.chatId}`;
          const isPaginatedAppend = this.pendingPaginationChatKey === chatKey;
          this.pendingPaginationChatKey = null;

          if (isPaginatedAppend) {
            this.graphStore.prependToProjection(
              event.coordinate,
              historyIds,
              event.hasMore
            );
          } else {
            this.markTurnIdle();
            this.graphStore.resetProjection(
              event.coordinate,
              historyIds,
              event.hasMore
            );
          }

          if (this.timeline.isActiveView(event.coordinate)) {
            this.timeline.setHistoryMetadata(
              event.nextCursor,
              event.hasMore,
              event.coordinate.projectionId
            );
            if (!isPaginatedAppend) {
              const digestLimit = this.uiSettings.digestLimit();
              this.cognitive.activeFocus.set(event.focus);
              this.cognitive.activeDigests.set(event.digests);
              this.cognitive.hasMoreDigests.set(
                Object.keys(event.digests).length >= digestLimit
              );
              void this.workspace.loadShortcuts({
                spaceId: event.coordinate.spaceId,
                chatId: event.coordinate.chatId,
              });
            }
          }
        }
        this.timeline.isLoadingHistory.set(false);
        break;
      }

      case 'sync_subgraph': {
        this.graphStore.upsert(event.events);

        if (event.coordinate) {
          const subGraphIds = event.events.map((e) => e.id);
          const existingIds =
            this.graphStore.projections().get(GraphStore.makeKey(event.coordinate)) || [];
          const mergedIds = isAsideProjection(event.coordinate.projectionId)
            ? [
                ...subGraphIds,
                ...existingIds.filter((id) => !subGraphIds.includes(id)),
              ]
            : subGraphIds;
          this.graphStore.resetProjection(event.coordinate, mergedIds, false);

          if (
            isAsideProjection(event.coordinate.projectionId) &&
            this.isCurrentChat(event.coordinate.spaceId, event.coordinate.chatId)
          ) {
            const asideItems = this.aside.getAsideItemsForBranch(event.coordinate.projectionId);
            const tailAsideItem = asideItems[asideItems.length - 1];
            if (
              tailAsideItem?.type === 'model' &&
              (tailAsideItem.content.trim().length > 0 ||
                Boolean(tailAsideItem.metadata?.['context_recipe_id']))
            ) {
              this.aside.isAsideTurnRunning.set(false);
              this.aside.asideActivityMessage.set('');
            }
          }
        }
        break;
      }

      case 'streamed_graph_event': {
        const projId = event.coordinate.projectionId || 'main';
        const normalizedCoordinate: ProjectionCoordinate = {
          ...event.coordinate,
          projectionId: projId,
        };
        const isAsideEvent = isAsideProjection(projId);

        const existingNode = this.graphStore.nodes().get(event.event.id);
        const mergedEvent =
          event.event.type === 'model' &&
          !event.event.content &&
          existingNode?.type === 'model' &&
          existingNode.content
            ? { ...event.event, content: existingNode.content }
            : event.event;

        const hasCompletedModelContent =
          mergedEvent.type === 'model' &&
          (mergedEvent.content.length > 0 ||
            Boolean(mergedEvent.metadata?.['context_recipe_id']) ||
            mergedEvent.metadata?.['stream_interrupted'] === 'true');

        if (this.cognitive.pendingPhaseGate() && projId === 'main') {
          this.cognitive.pendingPhaseGate.set(null);
        }
        if (
          mergedEvent.type === 'flow_execution' &&
          (mergedEvent.status === 'COMPLETED' || mergedEvent.status === 'FAILED') &&
          this.cognitive.pendingEpicFinalResolution()?.epicFlowId === mergedEvent.flowId
        ) {
          this.cognitive.pendingEpicFinalResolution.set(null);
        }

        if (
          isAsideEvent &&
          this.isCurrentChat(normalizedCoordinate.spaceId, normalizedCoordinate.chatId)
        ) {
          if (!this.aside.threads().has(projId)) {
            this.aside.onAsideStarted(
              projId,
              this.aside.forkPointId() || '',
              this.isTurnRunning()
            );
          }

          const matchesActiveOrTrackedAside =
            this.aside.activeAsideBranch() === projId ||
            this.aside.expandedAsideBranch() === projId ||
            this.aside.threads().has(projId);

          if (matchesActiveOrTrackedAside) {
            if (hasCompletedModelContent) {
              this.aside.isAsideTurnRunning.set(false);
              this.aside.asideActivityMessage.set('');
            } else if (
              mergedEvent.type === 'prompt' &&
              mergedEvent.metadata?.['delivery_status'] === 'failed'
            ) {
              this.aside.isAsideTurnRunning.set(false);
              this.aside.asideActivityMessage.set('');
            }
          }
        }

        const activeProj = this.timeline.activeProjectionId() || 'main';
        if (
          !isAsideEvent &&
          this.isCurrentChat(normalizedCoordinate.spaceId, normalizedCoordinate.chatId) &&
          projId === activeProj
        ) {
          if (
            hasCompletedModelContent &&
            !isDelegationLeadInMessage(mergedEvent.content)
          ) {
            this.markTurnIdle();
          } else if (
            mergedEvent.type === 'prompt' &&
            mergedEvent.metadata?.['delivery_status'] === 'failed'
          ) {
            this.markTurnIdle();
          } else if (
            mergedEvent.type === 'flow_execution' &&
            (mergedEvent.status === 'COMPLETED' || mergedEvent.status === 'FAILED')
          ) {
            this.markTurnIdle();
          }
        }

        this.graphStore.upsert([mergedEvent]);
        this.graphStore.appendToProjection(normalizedCoordinate, [mergedEvent.id]);
        break;
      }

      case 'preview_context': {
        const hasFocus =
          event.context.focus.primaryFocus.length > 0 ||
          event.context.focus.relatedContext.length > 0 ||
          event.context.focus.dormantLenses.length > 0;
        if (event.context.stage !== ContextStage.WORKER || hasFocus) {
          this.cognitive.activeFocus.set(event.context.focus);
        }
        this.cognitive.activeWorkbench.set(event.context.fileContexts);

        const injectedPaths = event.context.fileContexts
          .filter((f) => f.level === 'injected')
          .map((f) => f.path);

        if (event.context.stage === ContextStage.WORKER) {
          const runningFlow = this.findActiveRunningFlow('flow-');
          const extractedInstructions = extractWorkerInstructionsFromPreview(
            event.context,
            runningFlow
          );
          this.baselineWorkerInstructions = { ...extractedInstructions };

          if (!this.cognitive.autoApproveContext()) {
            const supportsChallenge = this.workspace.supportsChallenge();
            const defaultRetention =
              this.workspace.spaceSettings().challengeRetention ||
              this.workspace.defaultChallengeRetention() ||
              '';
            this.cognitive.setFlowStagePlan(
              createDefaultFlowStagePlanConfig({
                retainedFilePaths: injectedPaths,
                branchInstructions: extractedInstructions,
                supportsChallenge,
                defaultChallengeRetention: defaultRetention,
              })
            );
          }
        }

        if (this.cognitive.autoApproveContext()) {
          const historyIndices = event.context.recentHistory.map((_, i) => i);
          this.submitContextApproval(true, injectedPaths, historyIndices);
        } else {
          this.cognitive.pendingContextReview.set(event.context);
        }
        break;
      }

      case 'chat_stream': {
        if (!event.text) {
          break;
        }

        const targetCoord = this.resolveChatStreamCoordinate(event.nodeId, event.coordinate);
        if (
          event.coordinate &&
          event.coordinate.spaceId &&
          event.coordinate.chatId &&
          !this.isCurrentChat(event.coordinate.spaceId, event.coordinate.chatId)
        ) {
          break;
        }

        const isAsideStream = isAsideProjection(targetCoord?.projectionId);
        const existing = this.graphStore.nodes().get(event.nodeId);
        if (existing) {
          this.graphStore.nodes.update((map) => {
            const next = new Map(map);
            const cur = next.get(event.nodeId);
            if (cur) {
              next.set(event.nodeId, {
                ...cur,
                content: (cur.content || '') + event.text,
              });
            }
            return next;
          });
        } else {
          this.graphStore.upsert([
            {
              id: event.nodeId,
              type: 'model',
              timestamp: Temporal.Now.instant(),
              tombstoned: false,
              tags: [],
              metadata: {},
              edges: {},
              content: event.text,
            },
          ]);
          if (targetCoord) {
            this.graphStore.appendToProjection(targetCoord, [event.nodeId]);
          }
        }

        if (isAsideStream) {
          this.aside.asideActivityMessage.set('');
        } else {
          this.turnActivityMessage.set('');
        }
        break;
      }

      case 'telemetry_event': {
        if (event.channel === 'aside') {
          if (
            event.eventType === 'turn_cancelled' ||
            isTurnTerminalTelemetry(event.eventType)
          ) {
            this.aside.markAsideIdle();
          } else if (event.eventType === 'error') {
            this.aside.markAsideIdle();
            this.aside.asideError.set(event.message || 'Aside error');
          } else if (this.aside.isAsideTurnRunning() && event.message) {
            this.aside.asideActivityMessage.set(event.message);
          }
          break;
        }

        this.flow.processTelemetry(event);
        if (
          event.eventType === 'turn_cancelled' ||
          isTurnTerminalTelemetry(event.eventType)
        ) {
          this.markTurnIdle();
        } else if (
          event.eventType === 'flow_complete' &&
          !this.findActiveRunningFlow()
        ) {
          this.markTurnIdle();
        } else if (
          (event.channel === 'system' || event.channel === 'manager') &&
          event.eventType === 'error'
        ) {
          this.markTurnIdle();
        } else if (
          this.isTurnRunning() &&
          event.channel === 'manager' &&
          event.message &&
          !event.message.startsWith('Raw propose_change payload:')
        ) {
          this.turnActivityMessage.set(event.message);
        }
        if (event.payload?.type === 'transition') {
          void this.workspace.loadShortcuts({
            thinkState: event.payload.targetThinkState,
          });
        }
        break;
      }

      case 'request_strategy':
        this.handleRequestStrategyGate(event.active, Boolean(event.canChallenge));
        break;

      case 'request_review':
        this.cognitive.pendingReview.set({
          branch: event.branch,
          prompt: event.prompt,
          candidates: event.candidates,
        });
        break;

      case 'request_scaffold':
        this.cognitive.pendingScaffold.set({
          targetThinkState: event.targetThinkState,
          reasoning: event.reasoning,
          runtime: event.runtime,
          image: event.image,
          scaffoldDirectories: event.scaffoldDirectories,
        });
        break;

      case 'request_phase_gate':
        this.cognitive.pendingPhaseGate.set(event.gate);
        break;

      case 'request_plan_review':
        this.cognitive.pendingPlanReview.set(event.review);
        break;

      case 'request_model_fallback':
        this.cognitive.pendingModelFallback.set(event.request);
        break;
    }
  }
}