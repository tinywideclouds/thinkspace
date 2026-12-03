import { Injectable, signal, inject, effect, untracked } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import { TransportService } from '@org/llm-core-transport';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { TimelineStore } from './timeline.store';
import { FlowStore } from './flow.store';
import { CognitiveStore, createDefaultFlowStagePlanConfig } from './cognitive.store';
import { GraphStore } from './graph.store';
import { UiSettingsService } from './ui-settings.service';
import {
  LlmFacade,
  AppEvent,
  ChallengeRetention,
  ContextStage,
  DelegationStrategy,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
  FlowStagePlanConfig,
  GraphEvent,
  PhaseGateAction,
  PreviewContext,
  SubmitPromptOptions,
} from '@org/llm-core-facade';
import { ChatItem, FlowExecutionChatItem } from './chat.models';

export interface SubmitPromptInput extends SubmitPromptOptions {
  text: string;
}

interface RawGraphNodeDTO {
  id: string;
  type: string;
  timestamp: string;
  content?: string;
  tags?: string[];
  tombstoned?: boolean;
  metadata?: Record<string, string>;
  edges?: Record<string, string>;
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
  private flow = inject(FlowStore);
  private cognitive = inject(CognitiveStore);
  private graphStore = inject(GraphStore);
  private uiSettings = inject(UiSettingsService);

  public connected = signal<boolean>(false);
  private lastHydratedCoordinate = '';
  private pendingPaginationChatKey: string | null = null;
  private baselineWorkerInstructions: Record<string, string> = {};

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
        this.connected.set(false);
      },
      complete: () => {
        this.flow.appendSystemLog('INFO', 'Connection closed.');
        this.connected.set(false);
      },
    });
    this.connected.set(true);
  }

  public disconnect(): void {
    this.transport.disconnect();
    this.connected.set(false);
  }

  public clearSession(): void {
    this.pendingPaginationChatKey = null;
    this.baselineWorkerInstructions = {};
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
    this.flow.resetTurn();
    this.cognitive.resetTurn();

    const submitOptions: SubmitPromptOptions = {
      flowOverride: req.flowOverride,
      roleOverride: req.roleOverride,
      additionalContext: req.additionalContext,
      ...(req.targetFlow !== undefined ? { targetFlow: req.targetFlow } : {}),
    };

    this.transport.send(LlmFacade.createSubmitPrompt(req.text, spaceId, chatId, submitOptions));
  }

  public loadInitialHistory(): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.pendingPaginationChatKey = null;
    this.timeline.isLoadingHistory.set(true);
    this.transport.send(
      LlmFacade.createLoadHistory(spaceId, chatId, '', this.uiSettings.pagination().size)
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

  /**
   * Toggles a Digest TOC chapter open/closed and lazily fetches any underlying raw chat
   * events from `/api/spaces/{spaceId}/chats/{chatId}/events?ids=...` not yet in GraphStore.
   */
  public async toggleDigestChapter(digestId: string): Promise<ChatItem[]> {
    const expanded = this.cognitive.toggleDigestChapter(digestId);
    if (!expanded) {
      return [];
    }
    return this.hydrateDigestEvents(digestId);
  }

  public async hydrateDigestEvents(digestId: string): Promise<ChatItem[]> {
    const digest = this.cognitive.activeDigests()[digestId];
    if (!digest || !digest.summarizedEvents || digest.summarizedEvents.length === 0) {
      return [];
    }

    const cache = this.graphStore.nodes();
    const missingIds = digest.summarizedEvents.filter((id) => id && !cache.has(id));

    if (missingIds.length > 0 && this.httpClient) {
      const spaceId = this.workspace.activeSpaceId();
      const chatId = this.workspace.activeChatId();
      if (spaceId && chatId) {
        this.cognitive.loadingDigestIds?.update((set) => new Set(set).add(digestId));
        try {
          const params = new HttpParams().set('ids', missingIds.join(','));
          const url = `/api/spaces/${encodeURIComponent(spaceId)}/chats/${encodeURIComponent(
            chatId
          )}/events`;
          const rawNodes = await firstValueFrom(
            this.httpClient.get<RawGraphNodeDTO[]>(url, { params })
          );
          const mappedItems: ChatItem[] = (rawNodes || [])
            .filter(
              (n) => n && (n.type === 'prompt' || n.type === 'model' || n.type === 'system')
            )
            .map((n) => ({
              id: n.id,
              type: n.type as 'prompt' | 'model' | 'system',
              timestamp: Temporal.Instant.from(n.timestamp),
              content: n.content || '',
              tags: n.tags || [],
              tombstoned: Boolean(n.tombstoned),
              metadata: n.metadata || {},
              edges: n.edges || {},
            }));
          if (mappedItems.length > 0) {
            this.graphStore.upsert(mappedItems);
          }
        } catch (error) {
          console.error(`[ChatConnectionService] Failed hydrating digest ${digestId}`, error);
        } finally {
          this.cognitive.loadingDigestIds?.update((set) => {
            const next = new Set(set);
            next.delete(digestId);
            return next;
          });
        }
      }
    }

    const updatedCache = this.graphStore.nodes();
    return digest.summarizedEvents
      .map((id) => updatedCache.get(id))
      .filter((item): item is ChatItem => item !== undefined && !item.tombstoned);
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
      this.cognitive.activeFlowStagePlan?.set(null);
      this.flow.appendSystemLog('INFO', 'Context review cancelled by user.');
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
    }
  }

  private routeIncomingEvent(event: AppEvent): void {
    switch (event.type) {
      case 'sync_history': {
        this.graphStore.upsert(event.recentEvents.map((e) => this.mapGraphEventToChatItem(e)));

        if (event.coordinate) {
          const historyIds = event.recentEvents.map((e) => e.id);
          const chatKey = `${event.coordinate.spaceId}:${event.coordinate.chatId}`;
          const isPaginatedAppend = this.pendingPaginationChatKey === chatKey;
          this.pendingPaginationChatKey = null;

          if (isPaginatedAppend) {
            this.graphStore.prependToProjection(event.coordinate, historyIds);
          } else {
            this.graphStore.resetProjection(event.coordinate, historyIds);
          }

          if (this.timeline.isActiveView(event.coordinate)) {
            this.timeline.setHistoryMetadata(
              event.nextCursor,
              event.hasMore,
              event.coordinate.projectionId
            );
            if (!isPaginatedAppend) {
              this.cognitive.activeFocus.set(event.focus);
              this.cognitive.activeDigests.set(event.digests);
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

      case 'sync_subgraph':
        this.graphStore.upsert(event.events.map((e) => this.mapGraphEventToChatItem(e)));

        if (event.coordinate) {
          const subGraphIds = event.events.map((e) => e.id);
          this.graphStore.resetProjection(event.coordinate, subGraphIds);
        }
        break;

      case 'streamed_graph_event': {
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

      case 'chat_stream':
        this.graphStore.nodes.update((map) => {
          const next = new Map(map);
          const node = next.get(event.nodeId);

          if (node) {
            next.set(event.nodeId, {
              ...node,
              content: (node.content || '') + event.text,
            });
          }
          return next;
        });
        break;

      case 'telemetry_event':
        this.flow.processTelemetry(event);
        if (event.payload?.type === 'transition') {
          void this.workspace.loadShortcuts({
            thinkState: event.payload.targetThinkState,
          });
        }
        break;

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
    }
  }
}