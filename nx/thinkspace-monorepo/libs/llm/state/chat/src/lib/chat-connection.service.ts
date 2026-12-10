import { Injectable, signal, inject, effect, untracked } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import { TransportService } from '@org/llm-core-transport';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { TimelineStore } from './timeline.store';
import { AsideStore } from './aside.store';
import { FlowStore } from './flow.store';
import { CognitiveStore, createDefaultFlowStagePlanConfig } from './cognitive.store';
import { GraphStore, ProjectionKey } from './graph.store';
import { UiSettingsService } from './ui-settings.service';
import {
  LlmFacade,
  RestFacade,
  AppEvent,
  BranchJoinMode,
  ChallengeRetention,
  ContextStage,
  DelegationStrategy,
  DigestMeta,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
  FlowStagePlanConfig,
  GraphEvent,
  ModelFallbackAction,
  ModelFallbackScope,
  PhaseGateAction,
  PreviewContext,
  ProjectionCoordinate,
  StartAsideOptions,
  SubmitAsidePromptOptions,
  SubmitPromptOptions,
} from '@org/llm-core-facade';
import { ChatItem, FlowExecutionChatItem, TimelineGapItem } from './chat.models';

export interface SubmitPromptInput extends SubmitPromptOptions {
  text: string;
}

export interface SubmitAsidePromptInput extends SubmitAsidePromptOptions {
  text: string;
}

function isAsideProjection(projectionId: string | undefined): boolean {
  return Boolean(projectionId && projectionId.startsWith('aside-'));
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
  private httpClient = inject(HttpClient, { optional: true });
  private transport = inject(TransportService);
  private workspace = inject(ThinkspaceStateService);
  private timeline = inject(TimelineStore);
  private aside = inject(AsideStore, { optional: true });
  private flow = inject(FlowStore);
  private cognitive = inject(CognitiveStore);
  private graphStore = inject(GraphStore);
  private uiSettings = inject(UiSettingsService);

  public connected = signal<boolean>(false);
  public isTurnRunning = signal<boolean>(false);
  public turnActivityMessage = signal<string>('');
  private lastHydratedCoordinate = '';
  private pendingPaginationChatKey: string | null = null;
  private baselineWorkerInstructions: Record<string, string> = {};
  private queuedAsidePrompts: SubmitAsidePromptInput[] = [];

  constructor() {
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

  private protectedProjectionKeys(): ReadonlySet<ProjectionKey> | undefined {
    return this.aside?.protectedProjectionKeys?.();
  }

  public reportViewportAnchor(anchorEventId: string, force = false): void {
    this.timeline.reportViewportAnchor?.(
      anchorEventId,
      this.cognitive.pinnedTurnUiIds?.(),
      force,
      this.protectedProjectionKeys()
    );
  }

  public connect(url: string): void {
    this.transport.connect(url).subscribe({
      next: (protocolBufferEvent) => {
        const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
        if (domainEvent) {
          this.routeIncomingEvent(domainEvent);
        } else {
          console.warn(
            '[DEBUG ChatConnection] LlmFacade.toDomain returned null for:',
            protocolBufferEvent
          );
        }
      },
      error: (err) => {
        this.flow.appendSystemLog('ERROR', `Connection error: ${err}`);
        this.markTurnIdle();
        this.aside?.markAsideIdle();
        this.connected.set(false);
      },
      complete: () => {
        this.flow.appendSystemLog('INFO', 'Connection closed.');
        this.markTurnIdle();
        this.aside?.markAsideIdle();
        this.connected.set(false);
      },
    });
    this.connected.set(true);
  }

  public disconnect(): void {
    this.transport.disconnect();
    this.markTurnIdle();
    this.aside?.markAsideIdle();
    this.connected.set(false);
  }

  public clearSession(): void {
    this.pendingPaginationChatKey = null;
    this.baselineWorkerInstructions = {};
    this.markTurnIdle();
    this.aside?.clearSession();
    this.graphStore.clear();
    this.flow.manualClearLogs();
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

    this.transport.send(LlmFacade.createSubmitPrompt(req.text, spaceId, chatId, submitOptions));
  }

  public startAside(options?: StartAsideOptions): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    if (this.aside?.isStartingAside()) {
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

    if (this.aside) {
      this.aside.openDrawer(options?.forkPoint, this.isTurnRunning());
      this.aside.isStartingAside.set(true);
      if (hasInitialTurn) {
        this.aside.isAsideTurnRunning.set(true);
        this.aside.asideActivityMessage.set('Thinking...');
      }
    }

    this.transport.send(LlmFacade.createStartAside(spaceId, chatId, options));
  }

  public submitAsidePrompt(input: string | SubmitAsidePromptInput, asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const req: SubmitAsidePromptInput = typeof input === 'string' ? { text: input } : input;
    const branch = (asideBranch || this.aside?.activeAsideBranch() || '').trim();
    if (!spaceId || !chatId) return;

    if (!branch) {
      if (this.aside?.isStartingAside()) {
        this.queuedAsidePrompts.push(req);
        return;
      }
      this.startAside({
        forkPoint: this.aside?.forkPointId() || undefined,
        initialPrompt: req.text,
        contextSources: req.contextSources,
      });
      return;
    }

    if (this.aside) {
      this.aside.asideError.set(null);
      this.aside.isAsideTurnRunning.set(true);
      this.aside.asideActivityMessage.set('Thinking...');
    }

    this.transport.send(
      LlmFacade.createSubmitAsidePrompt(spaceId, chatId, branch, req.text, {
        additionalContext: req.additionalContext,
        contextSources: req.contextSources,
      })
    );
  }

  public rejoinAside(mode?: BranchJoinMode, asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const branch = (asideBranch || this.aside?.activeAsideBranch() || '').trim();
    if (!spaceId || !chatId || !branch) return;

    const effectiveMode: BranchJoinMode =
      mode ||
      this.aside?.selectedRejoinMode() ||
      this.uiSettings.defaultAsideRejoinMode() ||
      'splice';

    if (this.aside) {
      this.aside.asideError.set(null);
      this.aside.isRejoining.set(true);
      this.aside.asideActivityMessage.set(
        effectiveMode === 'splice'
          ? 'Rejoining onto main timeline...'
          : 'Distilling digest & rejoining...'
      );
    }

    this.transport.send(LlmFacade.createRejoinAside(spaceId, chatId, branch, effectiveMode));
  }

  public cancelAsideTurn(asideBranch?: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const branch = (asideBranch ?? this.aside?.activeAsideBranch() ?? '').trim();

    this.aside?.markAsideIdle();

    if (spaceId && chatId) {
      this.transport.send(LlmFacade.createCancelAsideTurn(spaceId, chatId, branch));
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

    this.transport.send(
      LlmFacade.createRetryTurn(spaceId, chatId, targetEventId, options)
    );
  }

  public cancelTurn(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    this.baselineWorkerInstructions = {};
    this.markTurnIdle();
    this.cognitive.resetTurn();
    this.flow.appendSystemLog('INFO', 'Turn cancellation requested.');

    if (spaceId && chatId) {
      this.transport.send(LlmFacade.createCancelTurn(spaceId, chatId));
    }
  }

  public loadInitialHistory(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    const digestLimit = this.uiSettings.digestLimit?.() ?? 10;
    this.pendingPaginationChatKey = null;
    this.timeline.isLoadingHistory.set(true);
    this.transport.send(
      LlmFacade.createLoadHistory(
        spaceId,
        chatId,
        '',
        this.uiSettings.pagination().size,
        digestLimit
      )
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
    this.transport.send(
      LlmFacade.createLoadHistory(
        spaceId,
        chatId,
        cursor,
        this.uiSettings.pagination().size
      )
    );
  }

  public async loadPreviousDigests(): Promise<DigestMeta[]> {
    if (!this.httpClient || this.cognitive.isLoadingMoreDigests?.()) {
      return [];
    }
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const cursor = this.cognitive.oldestDigestCursor?.() || '';
    if (!spaceId || !chatId || !cursor) {
      return [];
    }

    const limit = this.uiSettings.digestLimit?.() ?? 10;
    this.cognitive.isLoadingMoreDigests?.set(true);
    try {
      const params = new HttpParams()
        .set('cursor', cursor)
        .set('limit', String(limit));
      const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
        chatId
      )}/digests`;
      const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
      const mapped = RestFacade.parseDigestList(raw);
      this.cognitive.upsertDigests?.(mapped);
      this.cognitive.hasMoreDigests?.set(mapped.length >= limit);
      return mapped;
    } catch (error) {
      console.error('[ChatConnectionService] Failed loading previous digests', error);
      return [];
    } finally {
      this.cognitive.isLoadingMoreDigests?.set(false);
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
    const projectionId = this.timeline.activeProjectionId?.() || 'main';
    if (!spaceId || !chatId) {
      return false;
    }

    const coordinate = { spaceId, chatId, projectionId };
    const key = GraphStore.makeKey(coordinate);
    const mountedSet = new Set(this.graphStore.projections().get(key) || []);
    const firstId = eventIds[0];

    if (mountedSet.has(firstId)) {
      this.timeline.requestScrollToEvent?.(firstId, eventIds);
      this.timeline.reportViewportAnchor?.(
        firstId,
        this.cognitive.pinnedTurnUiIds?.(),
        true,
        this.protectedProjectionKeys()
      );
      return true;
    }

    const allowLoad = this.uiSettings.digestClickLoadsBlocks?.() ?? true;
    if (!allowLoad || !this.httpClient) {
      return false;
    }

    this.cognitive.loadingDigestIds?.update((set) => new Set(set).add(digestId));
    try {
      const cache = this.graphStore.nodes();
      const missingIds = eventIds.filter((id) => id && !cache.has(id));

      if (missingIds.length > 0) {
        const params = new HttpParams().set('ids', missingIds.join(','));
        const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
          chatId
        )}/events`;
        const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
        const mappedItems = RestFacade.parseGraphEvents(raw).map((ev) =>
          this.mapGraphEventToChatItem(ev)
        );
        if (mappedItems.length > 0) {
          this.graphStore.upsert(mappedItems);
        }
      }

      const chapters = this.cognitive.digestChapters?.() ?? [];
      const isVeryFirstDigest =
        chapters.length > 0 &&
        chapters[0].id === digestId &&
        !(this.cognitive.hasMoreDigests?.() ?? false);

      this.graphStore.upsertIslandSegment(coordinate, eventIds, !isVeryFirstDigest);
      this.timeline.reportViewportAnchor?.(
        firstId,
        this.cognitive.pinnedTurnUiIds?.(),
        true,
        this.protectedProjectionKeys()
      );
      this.timeline.requestScrollToEvent?.(firstId, eventIds);
      return true;
    } catch (error) {
      console.error(`[ChatConnectionService] Failed jumping to digest ${digestId}`, error);
      return false;
    } finally {
      this.cognitive.loadingDigestIds?.update((set) => {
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
    if (!this.httpClient || !gap.beforeEventId) {
      return;
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.timeline.activeProjectionId?.() || 'main';
    if (!spaceId || !chatId) return;

    const pageSize = this.uiSettings.pagination().size || 20;
    let params = new HttpParams()
      .set('cursor', gap.beforeEventId)
      .set('limit', String(pageSize));
    if (gap.afterEventId) {
      params = params.set('after', gap.afterEventId);
    }

    const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
      chatId
    )}/events`;

    try {
      const raw = await firstValueFrom(this.httpClient.get<unknown>(url, { params }));
      const mapped = RestFacade.parseGraphEvents(raw).map((ev) =>
        this.mapGraphEventToChatItem(ev)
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

    if (!this.httpClient) return;
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    await Promise.all(
      cleanIds.map((id) =>
        firstValueFrom(
          this.httpClient!.delete(
            `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
              chatId
            )}/events/${encodeURIComponent(id)}`
          )
        ).catch((err) =>
          console.error(`[ChatConnectionService] Failed tombstoning event ${id}`, err)
        )
      )
    );
  }

  public async detachTurns(eventIds: string[], reason = 'Detached from timeline'): Promise<void> {
    const cleanIds = eventIds.filter(Boolean);
    if (cleanIds.length === 0) return;

    this.markNodesHiddenLocally(cleanIds);

    if (!this.httpClient) return;
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    const body = RestFacade.buildDetachEventBody(reason);
    await Promise.all(
      cleanIds.map((id) =>
        firstValueFrom(
          this.httpClient!.post(
            `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
              chatId
            )}/events/${encodeURIComponent(id)}/detach`,
            body
          )
        ).catch((err) =>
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

    const effectivePinUI =
      options.pinContext === true ? true : options.pinUI;

    if (effectivePinUI !== undefined) {
      this.cognitive.setTurnUiPin?.(cleanIds, effectivePinUI);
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

    if (!this.httpClient) return;
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    const body = RestFacade.buildPinEventBody({
      pinUi: effectivePinUI,
      pinContext: options.pinContext,
    });

    await Promise.all(
      cleanIds.map((id) =>
        firstValueFrom(
          this.httpClient!.patch(
            `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
              chatId
            )}/events/${encodeURIComponent(id)}/pin`,
            body
          )
        ).catch((err) => console.error(`[ChatConnectionService] Failed pinning event ${id}`, err))
      )
    );
  }

  public async setDigestPin(
    digestId: string,
    options: { pinUI?: boolean; pinContext?: boolean }
  ): Promise<void> {
    if (!digestId) return;

    if (options.pinUI !== undefined) {
      this.cognitive.toggleDigestUiPin?.(digestId, options.pinUI);
    } else if (options.pinContext === true) {
      this.cognitive.toggleDigestUiPin?.(digestId, true);
    }

    if (options.pinContext === undefined) {
      return;
    }

    const existing = this.cognitive.activeDigests()[digestId];
    if (existing) {
      this.cognitive.upsertDigests?.([{ ...existing, isSticky: options.pinContext }]);
    }

    if (!this.httpClient) return;
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    try {
      const raw = await firstValueFrom(
        this.httpClient.patch<unknown>(
          `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
            chatId
          )}/digests/${encodeURIComponent(digestId)}`,
          RestFacade.buildPatchDigestBody({ isSticky: options.pinContext })
        )
      );
      const updated = RestFacade.parseDigestMeta(raw);
      if (updated.id) {
        this.cognitive.upsertDigests?.([updated]);
      }
    } catch (error) {
      console.error(`[ChatConnectionService] Failed updating sticky digest ${digestId}`, error);
    }
  }

  public loadSubGraph(graphId: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.transport.send(LlmFacade.createLoadSubGraph(spaceId, chatId, graphId));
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
      this.cognitive.setFlowStagePlan?.(stagePlan);
    }

    const activeStagePlan = this.cognitive.activeFlowStagePlan?.() ?? null;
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
      this.cognitive.activeFlowStagePlan?.set(null);
      this.flow.appendSystemLog('INFO', 'Context review cancelled by user.');
    } else {
      this.isTurnRunning.set(true);
      this.turnActivityMessage.set(
        isWorkerStage ? 'Running worker branches...' : 'Thinking...'
      );
    }

    this.transport.send(
      LlmFacade.createApproveContext(approved, paths, indices, effectiveBranchInstructions)
    );
  }

  public selectStrategy(decision: {
    strategy: DelegationStrategy;
    autoAccept: boolean;
    challengeRetention?: ChallengeRetention | '';
  }): void {
    this.flow.resetTurn();
    this.cognitive.pendingStrategy.set(false);
    this.cognitive.pendingStrategyCanChallenge.set(false);
    this.cognitive.pendingEpicFinalResolution?.set(null);
    if (decision.strategy === DelegationStrategy.SKIP || decision.strategy === DelegationStrategy.MANUAL) {
      this.markTurnIdle();
    } else {
      this.isTurnRunning.set(true);
      this.turnActivityMessage.set('Synthesizing & verifying candidates...');
    }
    if (decision.strategy !== DelegationStrategy.CHALLENGE) {
      this.cognitive.activeFlowStagePlan?.set(null);
    }
    this.transport.send(
      LlmFacade.createSelectStrategy(
        decision.strategy,
        decision.autoAccept,
        decision.challengeRetention || ''
      )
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
    this.cognitive.pendingEpicFinalResolution?.set(null);
    this.markTurnIdle();

    const targetBranch = decision.accepted
      ? decision.selectedBranch || activeReview?.branch || ''
      : '';

    this.transport.send(
      LlmFacade.createReviewDecision(targetBranch, decision.accepted, decision.reason)
    );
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
    this.transport.send(LlmFacade.createScaffoldDecision(approved));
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
    this.transport.send(
      LlmFacade.createPhaseGateDecision(decision.action, decision.guidance || '')
    );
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
    this.transport.send(
      LlmFacade.createPlanReviewDecision(
        decision.approved,
        decision.tunedPlan ?? fallbackPlan,
        decision.reason || ''
      )
    );
  }

  public submitModelFallbackDecision(decision: {
    action: ModelFallbackAction;
    scope?: ModelFallbackScope | '';
  }): void {
    const pending = this.cognitive.pendingModelFallback?.() ?? null;
    this.cognitive.pendingModelFallback?.set(null);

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

    this.transport.send(
      LlmFacade.createModelFallbackDecision(decision.action, decision.scope || '')
    );

    if (decision.scope && decision.scope !== 'ask') {
      void this.workspace.loadSpaceSettings?.();
    }
  }

  public setPhaseGatePaused(paused: boolean): void {
    const current = this.cognitive.pendingPhaseGate();
    if (!current || current.paused === paused) {
      return;
    }
    this.transport.send(LlmFacade.createPausePhaseGate(paused));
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
    this.transport.send(LlmFacade.createForkChat(spaceId, chatId, targetEventId));
  }

  public inlineEdit(targetEventId: string, newText: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.transport.send(LlmFacade.createInlineEdit(spaceId, chatId, targetEventId, newText));
  }

  public switchBranch(targetBranch: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.pendingPaginationChatKey = null;
    this.markTurnIdle();
    this.aside?.clearSession();
    this.graphStore.clear();
    this.timeline.isLoadingHistory.set(true);

    this.transport.send(LlmFacade.createSwitchBranch(spaceId, chatId, targetBranch));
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
      this.cognitive.pendingEpicFinalResolution?.set(null);
      return;
    }

    const stagePlan = this.cognitive.activeFlowStagePlan?.() ?? null;
    if (stagePlan) {
      const alreadyChallenged = this.cognitive.activeTurnAutoChallenged?.() ?? false;
      if (stagePlan.challengePreset === 'auto' && canChallenge && !alreadyChallenged) {
        this.cognitive.activeTurnAutoChallenged?.set(true);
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
    if (runningEpic && this.cognitive.pendingEpicFinalResolution) {
      this.cognitive.pendingStrategy.set(false);
      this.cognitive.pendingStrategyCanChallenge.set(false);
      this.cognitive.pendingEpicFinalResolution.set(
        this.buildEpicFinalResolutionPrompt(runningEpic, canChallenge)
      );
      return;
    }

    const allowChallengeAtGate =
      canChallenge && stagePlan?.challengePreset !== 'off';
    this.cognitive.pendingStrategy.set(true);
    this.cognitive.pendingStrategyCanChallenge.set(allowChallengeAtGate);
  }

  private resolveChatStreamCoordinate(
    explicit?: ProjectionCoordinate
  ): ProjectionCoordinate | null {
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

  private mapGraphEventToChatItem(ev: GraphEvent): ChatItem {
    const base = {
      id: ev.id,
      timestamp: ev.timestamp,
      tombstoned: ev.tombstoned,
      tags: ev.tags,
      metadata: ev.metadata,
      edges: ev.edges,
    };

    switch (ev.type) {
      case 'prompt':
      case 'model':
      case 'system':
        return {
          ...base,
          type: ev.type,
          content: ev.content,
        };

      case 'file_delta':
        return {
          ...base,
          type: 'file_delta',
          content: ev.content,
          path: ev.path,
          previewSnippet: ev.previewSnippet,
          fileRef: ev.fileRef,
          parentId: ev.parentId,
        };

      case 'candidate_proposal':
        return {
          ...base,
          type: 'candidate_proposal',
          content: ev.content,
          candidateId: ev.candidateId,
          description: ev.description,
          files: ev.files,
          diffSnippet: ev.diffSnippet,
        };

      case 'candidate_resolution':
        return {
          ...base,
          type: 'candidate_resolution',
          content: ev.content,
          candidateId: ev.candidateId,
          accepted: ev.accepted,
          reason: ev.reason,
          passed: ev.passed,
          verificationStatus: ev.verificationStatus,
          resolutionStatus: ev.resolutionStatus,
          baseRef: ev.baseRef,
          targetRef: ev.targetRef,
          files: ev.files,
        };

      case 'flow_execution':
        return {
          ...base,
          type: 'flow_execution',
          content: ev.content,
          flowId: ev.flowId,
          taskId: ev.taskId,
          task: ev.task,
          status: ev.status,
          error: ev.error,
          agents: ev.agents,
          epicPlan: ev.epicPlan,
        };

      case 'branch_join':
        return {
          ...base,
          type: 'branch_join',
          content: ev.content,
          joinedBranch: ev.joinedBranch,
          forkPoint: ev.forkPoint,
          tipNodeId: ev.tipNodeId,
          mode: ev.mode,
          digestId: ev.digestId,
          compactedNodeIds: ev.compactedNodeIds,
        };
    }
  }

  private routeIncomingEvent(event: AppEvent): void {
    switch (event.type) {
      case 'aside_started': {
        if (!this.isCurrentChat(event.spaceId, event.chatId)) {
          this.queuedAsidePrompts = [];
          break;
        }
        this.aside?.onAsideStarted(event.asideBranch, event.forkPoint);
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
          this.cognitive.upsertDigests?.(event.digests);
        }
        this.aside?.completeRejoin({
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
        this.graphStore.upsert(event.recentEvents.map((e) => this.mapGraphEventToChatItem(e)));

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
              const digestLimit = this.uiSettings.digestLimit?.() ?? 10;
              this.cognitive.activeFocus.set(event.focus);
              this.cognitive.activeDigests.set(event.digests);
              this.cognitive.hasMoreDigests?.set(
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
        this.graphStore.upsert(event.events.map((e) => this.mapGraphEventToChatItem(e)));

        if (event.coordinate) {
          const subGraphIds = event.events.map((e) => e.id);
          const existingIds =
            this.graphStore.projections().get(GraphStore.makeKey(event.coordinate)) || [];
          // Preserve any live-streamed Aside nodes that arrived between aside_started and sync_subgraph
          const mergedIds = isAsideProjection(event.coordinate.projectionId)
            ? [
                ...subGraphIds,
                ...existingIds.filter((id) => !subGraphIds.includes(id)),
              ]
            : subGraphIds;
          this.graphStore.resetProjection(event.coordinate, mergedIds, false);
        }
        break;
      }

      case 'streamed_graph_event': {
        const isAsideEvent = isAsideProjection(event.coordinate.projectionId);

        if (this.cognitive.pendingPhaseGate() && event.coordinate.projectionId === 'main') {
          this.cognitive.pendingPhaseGate.set(null);
        }
        if (
          event.event.type === 'flow_execution' &&
          (event.event.status === 'COMPLETED' || event.event.status === 'FAILED') &&
          this.cognitive.pendingEpicFinalResolution?.()?.epicFlowId === event.event.flowId
        ) {
          this.cognitive.pendingEpicFinalResolution?.set(null);
        }

        if (
          isAsideEvent &&
          this.isCurrentChat(event.coordinate.spaceId, event.coordinate.chatId) &&
          this.aside?.activeAsideBranch() === event.coordinate.projectionId
        ) {
          if (event.event.type === 'model' && event.event.content.length > 0) {
            this.aside.isAsideTurnRunning.set(false);
            this.aside.asideActivityMessage.set('');
          } else if (
            event.event.type === 'prompt' &&
            event.event.metadata?.['delivery_status'] === 'failed'
          ) {
            this.aside.isAsideTurnRunning.set(false);
            this.aside.asideActivityMessage.set('');
          }
        }

        const activeProj = this.timeline.activeProjectionId() || 'main';
        if (
          !isAsideEvent &&
          this.isCurrentChat(event.coordinate.spaceId, event.coordinate.chatId) &&
          event.coordinate.projectionId === activeProj
        ) {
          if (
            event.event.type === 'model' &&
            event.event.content.length > 0 &&
            !event.event.content.startsWith('Delegating ') &&
            !event.event.content.startsWith('Collaborating ') &&
            !event.event.content.startsWith('Exploring ') &&
            !event.event.content.startsWith('Executing ') &&
            !event.event.content.startsWith('Planning ')
          ) {
            this.markTurnIdle();
          } else if (
            event.event.type === 'prompt' &&
            event.event.metadata?.['delivery_status'] === 'failed'
          ) {
            this.markTurnIdle();
          } else if (
            event.event.type === 'flow_execution' &&
            (event.event.status === 'COMPLETED' || event.event.status === 'FAILED')
          ) {
            this.markTurnIdle();
          }
        }

        this.graphStore.upsert([this.mapGraphEventToChatItem(event.event)]);

        if (event.coordinate) {
          this.graphStore.appendToProjection(event.coordinate, [event.event.id]);
        }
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

          if (!this.cognitive.autoApproveContext() && this.cognitive.setFlowStagePlan) {
            const supportsChallenge = this.workspace.supportsChallenge?.() ?? false;
            const defaultRetention =
              this.workspace.spaceSettings?.()?.challengeRetention ||
              this.workspace.defaultChallengeRetention?.() ||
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

        const targetCoord = this.resolveChatStreamCoordinate(event.coordinate);
        // Drop late chunks belonging to a different space or chat after a session switch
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
          this.aside?.asideActivityMessage.set('');
        } else {
          this.turnActivityMessage.set('');
        }
        break;
      }

      case 'telemetry_event': {
        if (event.channel === 'aside') {
          if (event.eventType === 'turn_cancelled') {
            this.aside?.markAsideIdle();
          } else if (event.eventType === 'error') {
            this.aside?.markAsideIdle();
            this.aside?.asideError.set(event.message || 'Aside error');
          } else if (this.aside?.isAsideTurnRunning() && event.message) {
            this.aside.asideActivityMessage.set(event.message);
          }
          break;
        }

        this.flow.processTelemetry(event);
        if (event.eventType === 'turn_cancelled') {
          this.markTurnIdle();
        } else if (event.channel === 'system' && event.eventType === 'error') {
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
        this.cognitive.pendingModelFallback?.set(event.request);
        break;
    }
  }
}