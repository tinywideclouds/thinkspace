import { Injectable, inject } from '@angular/core';
import { Observable, Subject } from 'rxjs';
import {
  AttentionFocus,
  DigestMeta,
  EscalationFlow,
  GraphEventSchema,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { create, fromJson, JsonValue } from '@bufbuild/protobuf';
import { UiSettingsService } from '@org/llm-state-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { LoggerService } from '@org/core-logger';
import rawMockGraph from './mock-graph.json';
import { MockEpicSimulator } from './turns/mock-epic-simulator';
import { MockFlowSimulator } from './turns/mock-flow-simulator';
import { playMockFakeTurn, showMockToast } from './turns/mock-fake-turn';

export interface MockScenarioStep {
  offsetMs: number;
  payload?: JsonValue;
  latencyMs?: number;
  awaitAction?: string;
  uiSettings?: {
    pagination: {
      size: number;
      prefetchIndex: number;
    };
  };
}

export interface MockGraphData {
  events: JsonValue[];
  digests: Record<string, DigestMeta>;
  focus: AttentionFocus;
  scenarios: Record<string, MockScenarioStep[]>;
  files: Record<string, string>;
  diffs?: Record<string, string>;
  subgraphs: Record<string, JsonValue[]>;
  epics?: Record<string, JsonValue>;
}

const mockGraph = rawMockGraph as unknown as MockGraphData;
const PROTO_PARSE_OPTS = { ignoreUnknownFields: true } as const;

@Injectable({ providedIn: 'root' })
export class MockTransportService {
  private logger = inject(LoggerService);
  private inbound$ = new Subject<WSEvent>();
  private allEvents: JsonValue[] = [...mockGraph.events];
  private dynamicSubgraphs = new Map<string, JsonValue[]>();
  private uiSettings = inject(UiSettingsService);
  private workspaceState = inject(ThinkspaceStateService);
  private currentLatencyMs = 500;

  private pendingActionResolver: ((value: unknown) => void) | null = null;
  private expectedAction: string | null = null;

  private readonly epicSimulator = new MockEpicSimulator({
    emit: (ev) => this.inbound$.next(ev),
    getActiveCoord: () => this.activeCoord(),
    getAutoContinueSeconds: () =>
      this.workspaceState.spaceSettings().guidedAutoContinueSeconds ?? 300,
    getSupportsChallenge: () => this.workspaceState.supportsChallenge?.() ?? true,
    upsertSubgraphEvent: (graphId, evJson) => this.appendSubgraphEvent(graphId, evJson),
    setSubgraph: (graphId, eventsJson) => this.dynamicSubgraphs.set(graphId, eventsJson),
    appendCompletedMainEvent: (evJson) => this.allEvents.push(evJson),
    awaitClientAction: <T>(actionCase: string) => this.awaitClientAction<T>(actionCase),
    nowIso: () => this.nowIso(),
  });

  private readonly flowSimulator = new MockFlowSimulator({
    emit: (ev) => this.inbound$.next(ev),
    getActiveCoord: () => this.activeCoord(),
    getSupportsChallenge: () => this.workspaceState.supportsChallenge?.() ?? true,
    upsertSubgraphEvent: (graphId, evJson) => this.appendSubgraphEvent(graphId, evJson),
    appendCompletedMainEvent: (evJson) => this.allEvents.push(evJson),
    awaitClientAction: <T>(actionCase: string) => this.awaitClientAction<T>(actionCase),
    nowIso: () => this.nowIso(),
  });

  constructor() {
    this.validateMockGraph();
  }

  private validateMockGraph(): void {
    let hasErrors = false;
    this.logger.info('MockTransport', 'Validating mock-graph.json structure...');

    this.allEvents.forEach((event, index) => {
      const ev = event as Record<string, unknown>;
      if (ev['type'] || (ev['payload'] && (ev['payload'] as Record<string, unknown>)['case'])) {
        this.logger.error(
          'MockTransport',
          `[Invalid History Event] Index ${index} (ID: ${ev['id']}): Uses legacy format.`
        );
        hasErrors = true;
      }
      if (ev['branchId']) {
        this.logger.error(
          'MockTransport',
          `[Invalid History Event] Index ${index} (ID: ${ev['id']}): Deprecated branchId field.`
        );
        hasErrors = true;
      }
    });

    if (hasErrors) {
      this.logger.error(
        'MockTransport',
        'Mock graph validation failed! Run `npx nx run chat-app:generate-mock`.'
      );
    } else {
      this.logger.success('MockTransport', 'Mock graph is valid Protobuf JSON.');
    }
  }

  public connect(_url: string): Observable<WSEvent> {
    this.logger.info(
      'MockTransport',
      '🔌 Connected. Type "/" for commands or "/d" to browse mock scenarios.'
    );
    setTimeout(
      () => this.handleLoadHistory({ limit: this.uiSettings.pagination().size, cursor: '' }),
      150
    );
    return this.inbound$.asObservable();
  }

  public send(message: WSEvent): void {
    if (!message.payload || message.payload.case === undefined) return;

    const actionCase = message.payload.case;

    if (actionCase === 'pausePhaseGate') {
      this.epicSimulator.handlePausePhaseGate(message.payload.value.paused);
      return;
    }

    if (actionCase === 'phaseGateDecision') {
      this.epicSimulator.handlePhaseGateDecision(message.payload.value);
      return;
    }

    if (this.pendingActionResolver && actionCase === this.expectedAction) {
      const resolver = this.pendingActionResolver;
      this.pendingActionResolver = null;
      this.expectedAction = null;
      resolver(message.payload.value);
      return;
    }

    if (
      (actionCase === 'selectStrategy' ||
        (actionCase as string) === 'epicFinalResolution') &&
      this.epicSimulator.handleFinalResolution(actionCase, message.payload.value)
    ) {
      return;
    }

    if (actionCase === 'loadHistory') {
      showMockToast(`📡 Pagination Triggered: Loading ${message.payload.value.limit} items`);
      this.handleLoadHistory(message.payload.value);
      return;
    }

    if (actionCase === 'loadSubGraph') {
      showMockToast(`🕸️ DAG Projection Triggered: Loading SubGraph ${message.payload.value.graphId}`);
      this.handleLoadSubGraph(message.payload.value);
      return;
    }

    if (actionCase === 'submitPrompt') {
      const submitVal = message.payload.value;
      const text = submitVal.text.trim();
      const targetFlow = (submitVal.targetFlow || '').trim();

      if (this.epicSimulator.handleSteerFromPrompt(text, submitVal.additionalContext)) {
        return;
      }

      if (targetFlow.startsWith('debug:')) {
        const scenarioName = targetFlow.slice('debug:'.length).trim();
        this.launchScenarioByName(scenarioName);
        return;
      }

      if (text.startsWith('/debug ') || text.startsWith('/d ')) {
        const scenarioName = text.replace(/^\/(debug|d)\s+/i, '').trim();
        this.launchScenarioByName(scenarioName);
        return;
      }

      if (
        text.startsWith('/guided') ||
        text.startsWith('/epic') ||
        targetFlow === 'guided_epic' ||
        targetFlow === 'epic' ||
        submitVal.flowOverride === EscalationFlow.GUIDED_EPIC ||
        submitVal.flowOverride === EscalationFlow.EPIC
      ) {
        const displayPrompt = [
          text.replace(/^\/(guided|epic)\s*/i, '') || 'Execute Guided Epic plan',
          submitVal.additionalContext
            ? `\n\nAdditional Context:\n${submitVal.additionalContext}`
            : '',
        ].join('');
        void this.epicSimulator.playInteractiveGuidedEpic(
          displayPrompt,
          'guided/epic_0017',
          mockGraph.epics
        );
        return;
      }

      if (
        text.startsWith('/fanout') ||
        text.startsWith('/flow') ||
        targetFlow === 'fanout' ||
        submitVal.flowOverride === EscalationFlow.FANOUT
      ) {
        const cleanPrompt = [
          text.replace(/^\/(fanout|flow)\s*/i, '') ||
            'Explore 2 competing approaches for extracting ProjectionEngine',
          submitVal.additionalContext
            ? `\n\nAdditional Context:\n${submitVal.additionalContext}`
            : '',
        ].join('');
        void this.flowSimulator.playInteractiveFanOut(cleanPrompt);
        return;
      }

      const combinedPrompt = [
        text,
        submitVal.additionalContext
          ? `Additional Context:\n${submitVal.additionalContext}`
          : '',
      ]
        .filter(Boolean)
        .join('\n\n');

      const { spaceId, chatId } = this.activeCoord();
      playMockFakeTurn({
        promptText: combinedPrompt,
        spaceId,
        chatId,
        nowIso: () => this.nowIso(),
        emit: (ev) => this.inbound$.next(ev),
      });
    }
  }

  public disconnect(): void {
    this.inbound$.complete();
  }

  private launchScenarioByName(scenarioName: string): void {
    if (
      scenarioName === 'guided-epic' ||
      scenarioName === 'epic' ||
      scenarioName === 'epic_0017'
    ) {
      showMockToast(`🎬 Scenario: Guided Epic (epic_0017)`);
      void this.epicSimulator.playInteractiveGuidedEpic(
        'Run Guided Epic refactor (epic_0017)',
        'guided/epic_0017',
        mockGraph.epics
      );
      return;
    }

    if (scenarioName === 'blueprint' || scenarioName === 'fanout') {
      showMockToast(`🎬 Scenario: Interactive 2-Branch FanOut`);
      void this.flowSimulator.playInteractiveFanOut(
        'Explore 2 competing approaches for extracting ProjectionEngine'
      );
      return;
    }

    showMockToast(`🎬 Scenario: ${scenarioName}`);
    void this.playScenario(scenarioName);
  }

  private activeCoord(): { spaceId: string; chatId: string } {
    return {
      spaceId: this.workspaceState.activeSpaceId() || 'project-alpha',
      chatId: this.workspaceState.activeChatId() || 'chat-1',
    };
  }

  private awaitClientAction<T>(actionCase: string): Promise<T> {
    this.logger.info('MockTransport', `⏸️ Waiting for client action: ${actionCase}`);
    return new Promise<T>((resolve) => {
      this.expectedAction = actionCase;
      this.pendingActionResolver = (val) => resolve(val as T);
    });
  }

  private appendSubgraphEvent(graphId: string, evJson: Record<string, unknown>): void {
    const { spaceId, chatId } = this.activeCoord();
    const list = this.dynamicSubgraphs.get(graphId) ?? [];
    const existingIdx = list.findIndex(
      (n) => (n as Record<string, unknown>)['id'] === evJson['id']
    );
    if (existingIdx >= 0) {
      list[existingIdx] = evJson as JsonValue;
    } else {
      list.push(evJson as JsonValue);
    }
    this.dynamicSubgraphs.set(graphId, list);

    const parsedNode = fromJson(GraphEventSchema, evJson as JsonValue, PROTO_PARSE_OPTS);
    const envelope = create(WSEventSchema, {
      payload: {
        case: 'streamedGraphEvent',
        value: {
          spaceId,
          chatId,
          projectionId: graphId,
          event: parsedNode,
        },
      },
    });
    this.inbound$.next(envelope);
  }

  private handleLoadHistory(payload: { cursor?: string; limit: number }): void {
    setTimeout(() => {
      let endIndex = this.allEvents.length;
      if (payload.cursor) {
        const cursorIdx = this.allEvents.findIndex(
          (e) => (e as Record<string, unknown>)['id'] === payload.cursor
        );
        if (cursorIdx !== -1) endIndex = cursorIdx;
      }

      const startIndex = Math.max(0, endIndex - payload.limit);
      const page = this.allEvents.slice(startIndex, endIndex);
      const hasMore = startIndex > 0;
      const nextCursor =
        page.length > 0
          ? ((page[0] as Record<string, unknown>)['id'] as string)
          : payload.cursor || '';
      const { spaceId, chatId } = this.activeCoord();

      try {
        const mappedEvents = page.map((e) => fromJson(GraphEventSchema, e, PROTO_PARSE_OPTS));
        const syncMsg = create(WSEventSchema, {
          payload: {
            case: 'syncHistory',
            value: {
              recentEvents: mappedEvents,
              digests: payload.cursor ? {} : mockGraph.digests,
              focus: payload.cursor ? undefined : mockGraph.focus,
              nextCursor,
              hasMore,
              spaceId,
              chatId,
              projectionId: 'main',
            },
          },
        });
        this.inbound$.next(syncMsg);
      } catch (err) {
        this.logger.error('MockTransport', 'FATAL: Failed to construct syncHistory payload!', err);
      }
    }, this.currentLatencyMs);
  }

  private handleLoadSubGraph(payload: { spaceId: string; chatId: string; graphId: string }): void {
    setTimeout(() => {
      const graphData =
        this.dynamicSubgraphs.get(payload.graphId) || mockGraph.subgraphs[payload.graphId] || [];

      try {
        const mappedEvents = graphData.map((e) => fromJson(GraphEventSchema, e, PROTO_PARSE_OPTS));
        const subMsg = create(WSEventSchema, {
          payload: {
            case: 'syncSubGraph',
            value: {
              events: mappedEvents,
              spaceId: payload.spaceId,
              chatId: payload.chatId,
              projectionId: payload.graphId,
            },
          },
        });
        this.inbound$.next(subMsg);
      } catch (err) {
        this.logger.error('MockTransport', 'FATAL: Failed to construct syncSubGraph payload!', err);
      }
    }, this.currentLatencyMs);
  }

  private async playScenario(name: string): Promise<void> {
    const scenarioData = mockGraph.scenarios[name];
    if (!scenarioData || !Array.isArray(scenarioData)) {
      this.logger.warn('MockTransport', `Scenario "${name}" not found in mock-graph.scenarios`);
      return;
    }

    this.logger.info('MockTransport', `🎬 Playing scenario: ${name}`);

    for (const step of scenarioData) {
      if (step.offsetMs) {
        await new Promise((resolve) => setTimeout(resolve, step.offsetMs));
      }
      if (step.latencyMs !== undefined) {
        this.currentLatencyMs = step.latencyMs;
      }
      if (step.uiSettings?.pagination !== undefined) {
        this.uiSettings.pagination.set(step.uiSettings.pagination);
      }
      if (step.payload) {
        try {
          const payloadRecord = step.payload as Record<string, unknown>;
          if (payloadRecord['syncHistory']) {
            this.allEvents = (payloadRecord['syncHistory'] as Record<string, unknown>)[
              'recentEvents'
            ] as JsonValue[];
            this.handleLoadHistory({ limit: this.uiSettings.pagination().size, cursor: '' });
          } else {
            if (payloadRecord['streamedGraphEvent']) {
              const sge = payloadRecord['streamedGraphEvent'] as Record<string, unknown>;
              sge['spaceId'] = sge['spaceId'] || 'project-alpha';
              sge['chatId'] = sge['chatId'] || 'chat-1';
              sge['projectionId'] = sge['projectionId'] || 'main';
            }
            const parsedEvent = fromJson(WSEventSchema, step.payload, PROTO_PARSE_OPTS);
            this.inbound$.next(parsedEvent);
          }
        } catch (err) {
          this.logger.error('MockTransport', 'Failed to parse scenario payload', err);
        }
      }

      if (step.awaitAction) {
        await this.awaitClientAction(step.awaitAction);
        this.logger.info('MockTransport', `▶️ Resuming after ${step.awaitAction}`);
      }
    }
  }

  private nowIso(): string {
    return Temporal.Now.instant().toString();
  }
}