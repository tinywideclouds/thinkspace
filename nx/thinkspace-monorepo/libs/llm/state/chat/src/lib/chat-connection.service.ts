import { Injectable, signal, inject, effect, untracked } from '@angular/core';
import { TransportService } from '@org/llm-core-transport';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { TimelineStore } from './timeline.store';
import { FlowStore } from './flow.store';
import { CognitiveStore } from './cognitive.store';
import { GraphStore } from './graph.store';
import { UiSettingsService } from './ui-settings.service';
import {
  LlmFacade,
  AppEvent,
  ChallengeRetention,
  ContextStage,
  DelegationStrategy,
  EpicGraphPlan,
  GraphEvent,
  PhaseGateAction,
  SubmitPromptOptions,
} from '@org/llm-core-facade';
import { ChatItem } from './chat.models';

export interface SubmitPromptInput extends SubmitPromptOptions {
  text: string;
}

@Injectable({ providedIn: 'root' })
export class ChatConnectionService {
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

    this.flow.resetTurn();
    this.cognitive.resetTurn();

    this.transport.send(
      LlmFacade.createSubmitPrompt(req.text, spaceId, chatId, {
        flowOverride: req.flowOverride,
        roleOverride: req.roleOverride,
        additionalContext: req.additionalContext,
      })
    );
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

  public loadSubGraph(graphId: string): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    this.transport.send(LlmFacade.createLoadSubGraph(spaceId, chatId, graphId));
  }

  public submitContextApproval(
    approved: boolean,
    paths: string[] = [],
    indices: number[] = []
  ): void {
    this.cognitive.pendingContextReview.set(null);
    if (!approved) {
      this.flow.appendSystemLog('INFO', 'Context review cancelled by user.');
    }
    this.transport.send(LlmFacade.createApproveContext(approved, paths, indices));
  }

  public selectStrategy(decision: {
    strategy: DelegationStrategy;
    autoAccept: boolean;
    challengeRetention?: ChallengeRetention | '';
  }): void {
    this.flow.resetTurn();
    this.cognitive.pendingStrategy.set(false);
    this.cognitive.pendingStrategyCanChallenge.set(false);
    this.transport.send(
      LlmFacade.createSelectStrategy(
        decision.strategy,
        decision.autoAccept,
        decision.challengeRetention || ''
      )
    );
  }

  public submitReview(decision: {
    selectedBranch?: string;
    accepted: boolean;
    reason: string;
  }): void {
    this.flow.resetTurn();
    const activeReview = this.cognitive.pendingReview();
    this.cognitive.pendingReview.set(null);

    const targetBranch = decision.accepted
      ? decision.selectedBranch || activeReview?.branch || ''
      : '';

    this.transport.send(
      LlmFacade.createReviewDecision(targetBranch, decision.accepted, decision.reason)
    );
  }

  public submitTransitionDecision(approved: boolean): void {
    this.flow.resetTurn();
    this.cognitive.pendingTransition.set(null);
    this.flow.appendSystemLog('INFO', approved ? 'Transition approved.' : 'Transition aborted.');
    this.transport.send(LlmFacade.createTransitionDecision(approved));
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
              // Refresh active ThinkState shortcuts/capabilities after history sync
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

      case 'streamed_graph_event':
        if (this.cognitive.pendingPhaseGate() && event.coordinate.projectionId === 'main') {
          this.cognitive.pendingPhaseGate.set(null);
        }
        this.graphStore.upsert([this.mapGraphEventToChatItem(event.event)]);

        if (event.coordinate) {
          this.graphStore.appendToProjection(event.coordinate, [event.event.id]);
        }
        break;

      case 'preview_context': {
        const hasFocus =
          event.context.focus.primaryFocus.length > 0 ||
          event.context.focus.relatedContext.length > 0 ||
          event.context.focus.dormantLenses.length > 0;
        if (event.context.stage !== ContextStage.WORKER || hasFocus) {
          this.cognitive.activeFocus.set(event.context.focus);
        }
        this.cognitive.activeWorkbench.set(event.context.fileContexts);
        if (this.cognitive.autoApproveContext()) {
          const filePaths = event.context.fileContexts
            .filter((f) => f.level === 'injected')
            .map((f) => f.path);
          const historyIndices = event.context.recentHistory.map((_, i) => i);
          this.submitContextApproval(true, filePaths, historyIndices);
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
        this.cognitive.pendingStrategy.set(event.active);
        this.cognitive.pendingStrategyCanChallenge.set(
          event.active && Boolean(event.canChallenge)
        );
        break;
      case 'request_review':
        this.cognitive.pendingReview.set({
          branch: event.branch,
          prompt: event.prompt,
          candidates: event.candidates,
        });
        break;
      case 'request_transition':
        this.cognitive.pendingTransition.set({
          targetThinkState: event.targetThinkState,
          reasoning: event.reasoning,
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