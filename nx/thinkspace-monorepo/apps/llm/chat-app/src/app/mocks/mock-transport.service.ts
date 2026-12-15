import { Injectable, inject, signal } from '@angular/core';
import { Observable, Subject } from 'rxjs';
import {
  AttentionFocusSchema,
  BranchForkKind,
  BranchJoinMode,
  DigestKind,
  DigestMeta,
  DigestMetaSchema,
  EpicGraphPlanSchema,
  EscalationFlow,
  GraphEventSchema,
  MessageType,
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
  digests: Record<string, JsonValue>;
  focus: JsonValue;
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
  private asideForkPoints = new Map<string, string>();
  private uiSettings = inject(UiSettingsService);
  private workspaceState = inject(ThinkspaceStateService);
  private currentLatencyMs = 500;

  private readonly _connected = signal<boolean>(true);
  public readonly connected = this._connected.asReadonly();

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

  public validateMockGraph(): boolean {
    let hasErrors = false;
    this.logger.info('MockTransport', 'Validating mock-graph.json structure against Protobuf schemas...');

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
      try {
        fromJson(GraphEventSchema, event, PROTO_PARSE_OPTS);
      } catch (err) {
        this.logger.error('MockTransport', `[Invalid GraphEvent] Index ${index}:`, err);
        hasErrors = true;
      }
    });

    for (const [id, rawDigest] of Object.entries(mockGraph.digests ?? {})) {
      try {
        fromJson(DigestMetaSchema, rawDigest, PROTO_PARSE_OPTS);
      } catch (err) {
        this.logger.error('MockTransport', `[Invalid DigestMeta] ${id}:`, err);
        hasErrors = true;
      }
    }

    for (const [subId, nodes] of Object.entries(mockGraph.subgraphs ?? {})) {
      nodes.forEach((node, idx) => {
        try {
          fromJson(GraphEventSchema, node, PROTO_PARSE_OPTS);
        } catch (err) {
          this.logger.error(
            'MockTransport',
            `[Invalid Subgraph Node] ${subId}[${idx}]:`,
            err
          );
          hasErrors = true;
        }
      });
    }

    for (const [epicId, rawPlan] of Object.entries(mockGraph.epics ?? {})) {
      try {
        fromJson(EpicGraphPlanSchema, rawPlan, PROTO_PARSE_OPTS);
      } catch (err) {
        this.logger.error('MockTransport', `[Invalid EpicGraphPlan] ${epicId}:`, err);
        hasErrors = true;
      }
    }

    for (const [scenarioName, steps] of Object.entries(mockGraph.scenarios ?? {})) {
      steps.forEach((step, idx) => {
        if (!step.payload) return;
        try {
          fromJson(WSEventSchema, step.payload, PROTO_PARSE_OPTS);
        } catch (err) {
          this.logger.error(
            'MockTransport',
            `[Invalid Scenario Step] ${scenarioName}[${idx}]:`,
            err
          );
          hasErrors = true;
        }
      });
    }

    if (hasErrors) {
      this.logger.error(
        'MockTransport',
        'Mock graph validation failed! Run `npx nx run chat-app:generate-mock`.'
      );
    } else {
      this.logger.success('MockTransport', 'Mock graph is valid Protobuf JSON.');
    }
    return !hasErrors;
  }

  public connect(_url: string): Observable<WSEvent> {
    this._connected.set(true);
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
      showMockToast(
        `🕸️ DAG Projection Triggered: Loading SubGraph ${message.payload.value.graphId}`
      );
      this.handleLoadSubGraph(message.payload.value);
      return;
    }

    if (actionCase === 'startAside') {
      this.handleStartAside(message.payload.value);
      return;
    }

    if (actionCase === 'submitAsidePrompt') {
      this.handleSubmitAsidePrompt(
        message.payload.value.asideBranch,
        message.payload.value.text
      );
      return;
    }

    if (actionCase === 'rejoinAside') {
      this.handleRejoinAside(message.payload.value.asideBranch, message.payload.value.mode);
      return;
    }

    if (actionCase === 'parkAside' || actionCase === 'cancelAsideTurn') {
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
    this._connected.set(false);
    this.inbound$.complete();
  }

  private handleStartAside(val: { forkPoint: string; initialPrompt: string }): void {
    const { spaceId, chatId } = this.activeCoord();
    const asideBranch = `aside-${crypto.randomUUID().slice(0, 8)}`;
    const tailEvent = this.allEvents[this.allEvents.length - 1] as
      | Record<string, unknown>
      | undefined;
    const forkPoint = val.forkPoint || String(tailEvent?.['id'] || '');
    this.asideForkPoints.set(asideBranch, forkPoint);
    this.dynamicSubgraphs.set(asideBranch, []);

    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: 'main',
            event: {
              id: `bf-${asideBranch}`,
              timestamp: this.nowIso(),
              metadata: { aside_status: 'open' },
              payload: {
                case: 'branchFork',
                value: {
                  forkedBranch: asideBranch,
                  parentBranch: 'main',
                  forkPoint,
                  kind: BranchForkKind.ASIDE,
                  label: `Aside ${asideBranch}`,
                },
              },
            },
          },
        },
      })
    );

    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'asideStarted',
          value: { spaceId, chatId, asideBranch, forkPoint },
        },
      })
    );

    if (val.initialPrompt?.trim()) {
      this.handleSubmitAsidePrompt(asideBranch, val.initialPrompt.trim());
    }
  }

  private handleSubmitAsidePrompt(asideBranch: string, text: string): void {
    const promptId = `aside-p-${crypto.randomUUID().slice(0, 8)}`;
    const replyId = `aside-m-${crypto.randomUUID().slice(0, 8)}`;

    this.appendSubgraphEvent(asideBranch, {
      id: promptId,
      timestamp: this.nowIso(),
      message: { type: 'PROMPT', text },
    });

    setTimeout(() => {
      this.appendSubgraphEvent(asideBranch, {
        id: replyId,
        timestamp: this.nowIso(),
        edges: { parent_id: promptId },
        message: {
          type: 'MODEL',
          text: `Mock aside answer on \`${asideBranch}\`: ${text}`,
        },
      });
      this.inbound$.next(
        create(WSEventSchema, {
          payload: {
            case: 'telemetryEvent',
            value: {
              channel: 'aside',
              event: {
                id: crypto.randomUUID(),
                type: 'aside_turn_complete',
                timestamp: this.nowIso(),
                message: '',
              },
            },
          },
        })
      );
    }, 250);
  }

  private handleRejoinAside(asideBranch: string, mode: BranchJoinMode): void {
    const { spaceId, chatId } = this.activeCoord();
    const forkPoint = this.asideForkPoints.get(asideBranch) || '';
    const joinNodeId = `bj-${crypto.randomUUID().slice(0, 8)}`;
    const digestId = `d-aside-${crypto.randomUUID().slice(0, 8)}`;

    const digests: DigestMeta[] =
      mode === BranchJoinMode.SPLICE
        ? []
        : [
            create(DigestMetaSchema, {
              id: digestId,
              kind: DigestKind.ASIDE,
              title: 'Aside Takeaways',
              summary: `Distilled takeaways from ${asideBranch}.`,
              isSticky: false,
              tags: ['aside'],
              summarizedEvents: [],
            }),
          ];

    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId,
            chatId,
            projectionId: 'main',
            event: {
              id: joinNodeId,
              timestamp: this.nowIso(),
              payload: {
                case: 'branchJoin',
                value: {
                  joinedBranch: asideBranch,
                  forkPoint,
                  tipNodeId: '',
                  mode,
                  digestId: digests[0]?.id || '',
                  summary:
                    digests[0]?.summary || `Spliced ${asideBranch} onto main timeline.`,
                },
              },
            },
          },
        },
      })
    );

    this.inbound$.next(
      create(WSEventSchema, {
        payload: {
          case: 'asideRejoined',
          value: {
            spaceId,
            chatId,
            asideBranch,
            parentBranch: 'main',
            joinNodeId,
            mode,
            digests,
          },
        },
      })
    );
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

  private decodeDigestsMap(): Record<string, DigestMeta> {
    const out: Record<string, DigestMeta> = {};
    for (const [id, raw] of Object.entries(mockGraph.digests ?? {})) {
      out[id] = fromJson(DigestMetaSchema, raw, PROTO_PARSE_OPTS);
    }
    return out;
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
        const mappedDigests = payload.cursor ? {} : this.decodeDigestsMap();
        const mappedFocus = payload.cursor
          ? undefined
          : fromJson(AttentionFocusSchema, mockGraph.focus, PROTO_PARSE_OPTS);

        const syncMsg = create(WSEventSchema, {
          payload: {
            case: 'syncHistory',
            value: {
              recentEvents: mappedEvents,
              digests: mappedDigests,
              focus: mappedFocus,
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