import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ChatConnectionService } from './chat-connection.service';
import { TransportService } from '@org/llm-core-transport';
import { GraphStore } from './graph.store';
import { TimelineStore } from './timeline.store';
import { AsideStore } from './aside.store';
import { FlowStore } from './flow.store';
import { CognitiveStore, PendingScaffoldRequest } from './cognitive.store';
import { DEFAULT_SPACE_SETTINGS, ThinkspaceStateService } from './thinkspace-state.service';
import { UiSettingsService } from './ui-settings.service';
import { Subject } from 'rxjs';
import {
  AppEvent,
  CandidateReviewRequest,
  ContextStage,
  DelegationStrategy,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
  EscalationFlow,
  FlowStagePlanConfig,
  LlmFacade,
  PhaseGateAction,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
  AttentionFocus,
  DigestMeta,
  FileContextMetaData,
} from '@org/llm-core-facade';
import { describe, beforeEach, afterEach, it, expect, vi, Mock } from 'vitest';
import { signal, computed, Signal, WritableSignal } from '@angular/core';
import { ChatItem } from './chat.models';

type StringSet = Set<string>;
type ReadonlyStringSet = ReadonlySet<string>;

interface MockTransportService {
  connect: Mock<(url: string) => Subject<unknown>>;
  disconnect: Mock<() => void>;
  send: Mock<(msg: unknown) => void>;
}

interface MockTimelineStore {
  isLoadingHistory: WritableSignal<boolean>;
  activeProjectionId: WritableSignal<string>;
  nextCursor: WritableSignal<string>;
  hasMore: WritableSignal<boolean>;
  coreChat: Signal<ChatItem[]>;
  setHistoryMetadata: Mock<(cursor: string, more: boolean, branch: string) => void>;
  isActiveView: Mock<(coordinate: unknown) => boolean>;
  requestScrollToEvent: Mock<(eventId: string, highlightIds?: string[]) => void>;
  reportViewportAnchor: Mock<
    (
      anchorId: string,
      pinned?: ReadonlyStringSet,
      force?: boolean,
      protectedKeys?: ReadonlyStringSet
    ) => void
  >;
}

interface MockThinkspaceStateService {
  activeSpaceId: WritableSignal<string | null>;
  activeChatId: WritableSignal<string | null>;
  supportsChallenge: WritableSignal<boolean>;
  defaultChallengeRetention: WritableSignal<'ephemeral' | 'keep_on_fix' | 'keep_always' | ''>;
  spaceSettings: WritableSignal<typeof DEFAULT_SPACE_SETTINGS>;
  loadShortcuts: Mock<(options?: unknown) => Promise<unknown>>;
}

interface MockFlowStore {
  resetTurn: Mock<() => void>;
  clearSession: Mock<() => void>;
  appendSystemLog: Mock<(level: string, msg: string) => void>;
  processTelemetry: Mock<(event: AppEvent) => void>;
  manualClearLogs: Mock<() => void>;
}

interface MockCognitiveStore {
  resetTurn: Mock<() => void>;
  clearSession: Mock<() => void>;
  pendingContextReview: WritableSignal<PreviewContext | null>;
  pendingStrategy: WritableSignal<boolean>;
  pendingStrategyCanChallenge: WritableSignal<boolean>;
  pendingReview: WritableSignal<CandidateReviewRequest | null>;
  pendingReviewBranch: Signal<string | null>;
  pendingScaffold: WritableSignal<PendingScaffoldRequest | null>;
  pendingPhaseGate: WritableSignal<PhaseGateState | null>;
  pendingPlanReview: WritableSignal<PlanReviewRequest | null>;
  pendingEpicFinalResolution: WritableSignal<EpicFinalResolutionPrompt | null>;
  activeFlowStagePlan: WritableSignal<FlowStagePlanConfig | null>;
  activeTurnAutoChallenged: WritableSignal<boolean>;
  setFlowStagePlan: Mock<(plan: FlowStagePlanConfig | null) => void>;
  activeFocus: WritableSignal<AttentionFocus | null>;
  activeDigests: WritableSignal<Record<string, DigestMeta>>;
  digestChapters: Signal<DigestMeta[]>;
  oldestDigestCursor: Signal<string>;
  loadingDigestIds: WritableSignal<StringSet>;
  hasMoreDigests: WritableSignal<boolean>;
  isLoadingMoreDigests: WritableSignal<boolean>;
  pinnedTurnUiIds: WritableSignal<StringSet>;
  setTurnUiPin: Mock<(ids: string[], pinned: boolean) => void>;
  toggleDigestUiPin: Mock<(id: string, force?: boolean) => boolean>;
  upsertDigests: Mock<(digests: DigestMeta[]) => void>;
  activeWorkbench: WritableSignal<FileContextMetaData[]>;
  autoApproveContext: WritableSignal<boolean>;
}

describe('ChatConnectionService', () => {
  let service: ChatConnectionService;
  let asideStore: AsideStore;
  let transportMock: MockTransportService;
  let timelineMock: MockTimelineStore;
  let workspaceMock: MockThinkspaceStateService;
  let flowMock: MockFlowStore;
  let cognitiveMock: MockCognitiveStore;
  let graphStore: GraphStore;
  let httpMock: HttpTestingController;
  let wsSubject: Subject<unknown>;

  beforeEach(() => {
    vi.stubGlobal('Temporal', {
      Now: { instant: () => ({ toString: () => '2026-10-23T12:00:00Z' }) },
      Instant: { from: (value: string) => ({ toString: () => value }) },
    });

    wsSubject = new Subject<unknown>();

    transportMock = {
      connect: vi.fn(() => wsSubject),
      disconnect: vi.fn(),
      send: vi.fn(),
    };

    timelineMock = {
      isLoadingHistory: signal(false),
      activeProjectionId: signal('main'),
      nextCursor: signal(''),
      hasMore: signal(false),
      coreChat: computed(() => []),
      setHistoryMetadata: vi.fn(),
      isActiveView: vi.fn(() => true),
      requestScrollToEvent: vi.fn(),
      reportViewportAnchor: vi.fn(),
    };

    workspaceMock = {
      activeSpaceId: signal('space-1'),
      activeChatId: signal('chat-1'),
      supportsChallenge: signal(true),
      defaultChallengeRetention: signal('keep_on_fix'),
      spaceSettings: signal(DEFAULT_SPACE_SETTINGS),
      loadShortcuts: vi.fn().mockResolvedValue([]),
    };

    flowMock = {
      resetTurn: vi.fn(),
      clearSession: vi.fn(),
      appendSystemLog: vi.fn(),
      processTelemetry: vi.fn(),
      manualClearLogs: vi.fn(),
    };

    const pendingReviewSig = signal<CandidateReviewRequest | null>({
      branch: 'branch-1',
      prompt: 'Pick candidate',
      candidates: [],
    });
    const activeStagePlanSig = signal<FlowStagePlanConfig | null>(null);
    const activeDigestsSig = signal<Record<string, DigestMeta>>({});
    const digestChaptersSig = computed(() =>
      Object.values(activeDigestsSig()).sort((a, b) => a.id.localeCompare(b.id))
    );

    cognitiveMock = {
      resetTurn: vi.fn(),
      clearSession: vi.fn(),
      pendingContextReview: signal(null),
      pendingStrategy: signal(false),
      pendingStrategyCanChallenge: signal(false),
      pendingReview: pendingReviewSig,
      pendingReviewBranch: computed(() => pendingReviewSig()?.branch ?? null),
      pendingScaffold: signal(null),
      pendingPhaseGate: signal(null),
      pendingPlanReview: signal(null),
      pendingEpicFinalResolution: signal(null),
      activeFlowStagePlan: activeStagePlanSig,
      activeTurnAutoChallenged: signal(false),
      setFlowStagePlan: vi.fn((plan: FlowStagePlanConfig | null) => activeStagePlanSig.set(plan)),
      activeFocus: signal(null),
      activeDigests: activeDigestsSig,
      digestChapters: digestChaptersSig,
      oldestDigestCursor: computed(() =>
        digestChaptersSig().length > 0 ? digestChaptersSig()[0].id : ''
      ),
      loadingDigestIds: signal(new Set<string>()),
      hasMoreDigests: signal(false),
      isLoadingMoreDigests: signal(false),
      pinnedTurnUiIds: signal(new Set<string>()),
      setTurnUiPin: vi.fn(),
      toggleDigestUiPin: vi.fn(() => true),
      upsertDigests: vi.fn((digests: DigestMeta[]) => {
        activeDigestsSig.update((cur) => {
          const next = { ...cur };
          for (const d of digests) next[d.id] = d;
          return next;
        });
      }),
      activeWorkbench: signal([]),
      autoApproveContext: signal(false),
    };

    vi.spyOn(LlmFacade, 'toDomain').mockImplementation((ev: unknown) => ev as AppEvent);
    vi.spyOn(LlmFacade, 'createLoadHistory').mockImplementation(
      (spaceId, chatId, cursor, limit, digestLimit = 0) =>
        ({ kind: 'load_history', spaceId, chatId, cursor, limit, digestLimit }) as never
    );
    vi.spyOn(LlmFacade, 'createLoadSubGraph').mockImplementation(
      (spaceId, chatId, graphId) => ({ kind: 'load_sub_graph', spaceId, chatId, graphId }) as never
    );
    vi.spyOn(LlmFacade, 'createStartAside').mockImplementation(
      (spaceId, chatId, options) => ({ kind: 'start_aside', spaceId, chatId, options }) as never
    );
    vi.spyOn(LlmFacade, 'createSubmitAsidePrompt').mockImplementation(
      (spaceId, chatId, asideBranch, text, options) =>
        ({ kind: 'submit_aside_prompt', spaceId, chatId, asideBranch, text, options }) as never
    );
    vi.spyOn(LlmFacade, 'createRejoinAside').mockImplementation(
      (spaceId, chatId, asideBranch, mode) =>
        ({ kind: 'rejoin_aside', spaceId, chatId, asideBranch, mode }) as never
    );
    vi.spyOn(LlmFacade, 'createCancelAsideTurn').mockImplementation(
      (spaceId, chatId, asideBranch) =>
        ({ kind: 'cancel_aside_turn', spaceId, chatId, asideBranch }) as never
    );
    vi.spyOn(LlmFacade, 'createSwitchBranch').mockImplementation((spaceId, chatId, targetBranch) =>
      ({ kind: 'switch_branch', spaceId, chatId, targetBranch }) as never
    );
    vi.spyOn(LlmFacade, 'createApproveContext').mockImplementation(
      (approved, retainedFilePaths, retainedHistoryIndices, branchInstructions) =>
        ({
          kind: 'approve_context',
          approved,
          retainedFilePaths,
          retainedHistoryIndices,
          branchInstructions: branchInstructions || {},
        }) as never
    );
    vi.spyOn(LlmFacade, 'createSelectStrategy').mockImplementation(
      (strategyId: DelegationStrategy, autoAccept?: boolean, challengeRetention?: string) =>
        ({
          kind: 'select_strategy',
          strategyId,
          autoAccept: Boolean(autoAccept),
          challengeRetention: challengeRetention || '',
        }) as never
    );
    vi.spyOn(LlmFacade, 'createReviewDecision').mockImplementation(
      (branch: string, accepted: boolean, reason?: string) =>
        ({ kind: 'review_decision', branch, accepted, reason: reason || '' }) as never
    );
    vi.spyOn(LlmFacade, 'createScaffoldDecision').mockImplementation(
      (approved: boolean) => ({ kind: 'scaffold_decision', approved }) as never
    );
    vi.spyOn(LlmFacade, 'createSubmitPrompt').mockImplementation(
      (text, spaceId, chatId, options) =>
        ({ kind: 'submit_prompt', text, spaceId, chatId, options }) as never
    );
    vi.spyOn(LlmFacade, 'createPhaseGateDecision').mockImplementation(
      (action: PhaseGateAction, guidance?: string) =>
        ({ kind: 'phase_gate_decision', action, guidance: guidance || '' }) as never
    );
    vi.spyOn(LlmFacade, 'createPausePhaseGate').mockImplementation(
      (paused: boolean) => ({ kind: 'pause_phase_gate', paused }) as never
    );
    vi.spyOn(LlmFacade, 'createPlanReviewDecision').mockImplementation(
      (approved: boolean, tunedPlan?: EpicGraphPlan, reason?: string) =>
        ({ kind: 'plan_review_decision', approved, tunedPlan, reason: reason || '' }) as never
    );

    TestBed.configureTestingModule({
      providers: [
        ChatConnectionService,
        AsideStore,
        GraphStore,
        UiSettingsService,
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: TransportService, useValue: transportMock },
        { provide: TimelineStore, useValue: timelineMock },
        { provide: ThinkspaceStateService, useValue: workspaceMock },
        { provide: FlowStore, useValue: flowMock },
        { provide: CognitiveStore, useValue: cognitiveMock },
      ],
    });

    service = TestBed.inject(ChatConnectionService);
    asideStore = TestBed.inject(AsideStore);
    graphStore = TestBed.inject(GraphStore);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('should automatically request initial loadHistory with 20 chat blocks and 10 digests when connected', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    expect(transportMock.send).toHaveBeenCalledTimes(1);
    expect(transportMock.send.mock.calls[0][0]).toEqual({
      kind: 'load_history',
      spaceId: 'space-1',
      chatId: 'chat-1',
      cursor: '',
      limit: 20,
      digestLimit: 10,
    });
  });

  it('routes concurrent main and aside chat_stream, telemetry, aside_started, and aside_rejoined without cross-projection collision', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    // 1. Start primary turn on main
    service.submitPrompt('Deep main turn');
    expect(service.isTurnRunning()).toBe(true);

    // 2. Fork an Aside concurrently
    service.startAside({ forkPoint: 'ev-1', initialPrompt: 'Quick side question' });
    expect(asideStore.isDrawerOpen()).toBe(true);
    expect(asideStore.isStartingAside()).toBe(true);
    expect(asideStore.isAsideTurnRunning()).toBe(true);
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'start_aside',
      spaceId: 'space-1',
      chatId: 'chat-1',
      options: { forkPoint: 'ev-1', initialPrompt: 'Quick side question' },
    });

    transportMock.send.mockClear();

    // 3. Server confirms aside_started -> automatically loads aside subgraph
    wsSubject.next({
      type: 'aside_started',
      spaceId: 'space-1',
      chatId: 'chat-1',
      asideBranch: 'aside-0195',
      forkPoint: 'ev-1',
    } satisfies AppEvent);

    expect(asideStore.activeAsideBranch()).toBe('aside-0195');
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'load_sub_graph',
      spaceId: 'space-1',
      chatId: 'chat-1',
      graphId: 'aside-0195',
    });

    // 4. Interleaved chat_stream chunks for main and aside-0195 land in their respective projections
    wsSubject.next({
      type: 'chat_stream',
      nodeId: 'aside-reply-1',
      text: 'Fast aside delta',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'aside-0195' },
    } satisfies AppEvent);
    wsSubject.next({
      type: 'chat_stream',
      nodeId: 'main-reply-1',
      text: 'Deep main delta',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
    } satisfies AppEvent);
    // Late chunk from another chat is safely ignored
    wsSubject.next({
      type: 'chat_stream',
      nodeId: 'other-chat-node',
      text: 'Should be dropped',
      coordinate: { spaceId: 'space-1', chatId: 'chat-other', projectionId: 'main' },
    } satisfies AppEvent);

    expect(
      graphStore
        .getProjectionItems({ spaceId: 'space-1', chatId: 'chat-1', projectionId: 'aside-0195' })
        .map((it) => it.id)
    ).toEqual(['aside-reply-1']);
    expect(
      graphStore
        .getProjectionItems({ spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' })
        .map((it) => it.id)
    ).toEqual(['main-reply-1']);
    expect(graphStore.nodes().has('other-chat-node')).toBe(false);

    // 5. Completing the Aside turn leaves primary isTurnRunning=true untouched
    wsSubject.next({
      type: 'streamed_graph_event',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'aside-0195' },
      event: {
        id: 'aside-reply-1',
        type: 'model',
        timestamp: Temporal.Instant.from('2026-10-23T12:01:00Z'),
        tags: [],
        tombstoned: false,
        metadata: {},
        edges: {},
        content: 'Fast aside delta complete',
      },
    } satisfies AppEvent);

    expect(asideStore.isAsideTurnRunning()).toBe(false);
    expect(service.isTurnRunning()).toBe(true);

    // 6. Aside error telemetry updates AsideStore without terminating primary turn
    wsSubject.next({
      type: 'telemetry_event',
      channel: 'aside',
      id: 'tel-err',
      eventType: 'error',
      timestamp: Temporal.Instant.from('2026-10-23T12:01:02Z'),
      message: 'Cannot rejoin aside while the primary turn is still running.',
      summary: '',
    } satisfies AppEvent);
    expect(asideStore.asideError()).toBe(
      'Cannot rejoin aside while the primary turn is still running.'
    );
    expect(service.isTurnRunning()).toBe(true);

    // 7. Rejoin with aside_digest upserts returned digest and closes Aside drawer
    transportMock.send.mockClear();
    service.rejoinAside('aside_digest');
    expect(asideStore.isRejoining()).toBe(true);
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'rejoin_aside',
      spaceId: 'space-1',
      chatId: 'chat-1',
      asideBranch: 'aside-0195',
      mode: 'aside_digest',
    });

    wsSubject.next({
      type: 'aside_rejoined',
      spaceId: 'space-1',
      chatId: 'chat-1',
      asideBranch: 'aside-0195',
      parentBranch: 'main',
      joinNodeId: 'join-1',
      mode: 'aside_digest',
      digests: [
        {
          id: 'd-aside-1',
          title: 'Aside Takeaways',
          summary: 'Distilled findings',
          isSticky: false,
          tags: ['aside'],
          summarizedEvents: ['aside-reply-1'],
        },
      ],
    } satisfies AppEvent);

    expect(asideStore.hasActiveAside()).toBe(false);
    expect(asideStore.isDrawerOpen()).toBe(false);
    expect(cognitiveMock.activeDigests()['d-aside-1']?.title).toBe('Aside Takeaways');
  });

  it('should route request_strategy with canChallenge and dispatch selectStrategy with challengeRetention', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    wsSubject.next({
      type: 'request_strategy',
      active: true,
      canChallenge: true,
    } satisfies AppEvent);

    expect(cognitiveMock.pendingStrategy()).toBe(true);
    expect(cognitiveMock.pendingStrategyCanChallenge()).toBe(true);

    service.selectStrategy({
      strategy: DelegationStrategy.CHALLENGE,
      autoAccept: false,
      challengeRetention: 'ephemeral',
    });

    expect(cognitiveMock.pendingStrategy()).toBe(false);
    expect(cognitiveMock.pendingStrategyCanChallenge()).toBe(false);
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'select_strategy',
      strategyId: DelegationStrategy.CHALLENGE,
      autoAccept: false,
      challengeRetention: 'ephemeral',
    });
  });

  it('should forward edited branchInstructions on worker approveContext and auto-execute pre-flight FlowStagePlanConfig presets', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    wsSubject.next({
      type: 'preview_context',
      context: {
        spaceId: 'space-1',
        chatId: 'chat-1',
        previewId: 'prev-worker',
        stage: ContextStage.WORKER,
        managerSystemPrompt: 'Worker rules',
        longTermMemory: ['Digest'],
        recentHistory: ['[agent-1] Original approach 1', '[catalyst] Original approach 2'],
        fileContexts: [{ path: 'src/auth.go', level: 'injected', tokenCount: 120 }],
        focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
      },
    } satisfies AppEvent);

    const configuredStagePlan: FlowStagePlanConfig = {
      fanInPreset: 'refine',
      autoAccept: true,
      challengePreset: 'auto',
      challengeRetention: 'ephemeral',
      retainedFilePaths: ['src/auth.go'],
      branchInstructions: {
        'agent-1': 'Overridden approach 1 with mutex',
        'agent-2': 'Original approach 2',
      },
    };

    service.submitContextApproval(true, ['src/auth.go'], [0, 1], undefined, configuredStagePlan);

    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'approve_context',
      approved: true,
      retainedFilePaths: ['src/auth.go'],
      retainedHistoryIndices: [0, 1],
      branchInstructions: {
        'agent-1': 'Overridden approach 1 with mutex',
      },
    });

    transportMock.send.mockClear();

    wsSubject.next({
      type: 'request_strategy',
      active: true,
      canChallenge: true,
    } satisfies AppEvent);

    expect(cognitiveMock.pendingStrategy()).toBe(false);
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'select_strategy',
      strategyId: DelegationStrategy.CHALLENGE,
      autoAccept: false,
      challengeRetention: 'ephemeral',
    });

    transportMock.send.mockClear();

    wsSubject.next({
      type: 'request_strategy',
      active: true,
      canChallenge: false,
    } satisfies AppEvent);

    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'select_strategy',
      strategyId: DelegationStrategy.REFINE,
      autoAccept: true,
      challengeRetention: 'ephemeral',
    });
    expect(cognitiveMock.activeFlowStagePlan()).toBeNull();
  });

  it('should route request_strategy to pendingEpicFinalResolution when an epic-* flow is running and dispatch submitEpicFinalResolution', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    const coordinate = { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' };
    wsSubject.next({
      type: 'streamed_graph_event',
      coordinate,
      event: {
        id: 'epic-node-1',
        type: 'flow_execution',
        timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
        tags: [],
        tombstoned: false,
        metadata: {},
        edges: {},
        content: 'All waves verified on candidate/epic-99-final',
        flowId: 'epic-99',
        taskId: 'chat-1',
        task: 'Modularize session layer',
        status: 'RUNNING',
        error: '',
        agents: [
          {
            agentId: 'epic',
            candidateId: 'epic-99-final',
            passed: true,
            instruction: 'feat(epic): modularize',
            rawPayload: '',
            verificationTrace: '',
            stateDelta: '',
            targetRef: 'candidate/epic-99-final',
            files: [],
          },
        ],
        epicPlan: {
          goal: 'Modularize session layer',
          invariants: 'Pure contracts',
          packages: [
            {
              id: 'wp-1',
              title: 'Gate',
              instruction: 'Extract gate',
              dependsOn: [],
              targetFiles: [],
              agentCount: 1,
              requireGate: false,
              status: 'completed',
              attempt: 1,
            },
          ],
        },
      },
    } satisfies AppEvent);

    wsSubject.next({
      type: 'request_strategy',
      active: true,
      canChallenge: true,
    } satisfies AppEvent);

    expect(cognitiveMock.pendingStrategy()).toBe(false);
    expect(cognitiveMock.pendingEpicFinalResolution()).toEqual({
      epicFlowId: 'epic-99',
      goal: 'Modularize session layer',
      branchName: 'candidate/epic-99-final',
      completedPackages: 1,
      totalPackages: 1,
      summary: 'All waves verified on candidate/epic-99-final',
      canChallenge: true,
    });

    service.submitEpicFinalResolution('assisted_review');
    expect(cognitiveMock.pendingEpicFinalResolution()).toBeNull();
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'select_strategy',
      strategyId: DelegationStrategy.REVIEW,
      autoAccept: false,
      challengeRetention: '',
    });
  });

  it('should re-trigger loadHistory when activeChatId changes', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    workspaceMock.activeChatId.set('chat-2');
    TestBed.flushEffects();

    expect(transportMock.send).toHaveBeenCalledTimes(1);
    expect(transportMock.send.mock.calls[0][0]).toEqual({
      kind: 'load_history',
      spaceId: 'space-1',
      chatId: 'chat-2',
      cursor: '',
      limit: 20,
      digestLimit: 10,
    });
  });

  it('should route initial sync_history into GraphStore resetProjection and update digests/focus', () => {
    const spyUpsert = vi.spyOn(graphStore, 'upsert');
    const spyReset = vi.spyOn(graphStore, 'resetProjection');
    cognitiveMock.activeDigests.set({
      'stale-1': {
        id: 'stale-1',
        summary: 'Old',
        isSticky: true,
        tags: [],
        summarizedEvents: [],
      },
    });

    service.connect('ws://localhost:8080/ws');

    wsSubject.next({
      type: 'sync_history',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'feature-A' },
      recentEvents: [
        {
          id: '1',
          type: 'prompt',
          timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'test',
        },
      ],
      nextCursor: 'cursor-123',
      hasMore: true,
      digests: {},
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    } satisfies AppEvent);

    expect(spyUpsert).toHaveBeenCalled();
    expect(spyReset).toHaveBeenCalledWith(
      { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'feature-A' },
      ['1'],
      true
    );
    expect(timelineMock.setHistoryMetadata).toHaveBeenCalledWith('cursor-123', true, 'feature-A');
    expect(cognitiveMock.activeDigests()).toEqual({});
  });

  it('should prepend paginated sync_history pages without wiping subsequent entries or clearing focus/digests', () => {
    service.connect('ws://localhost:8080/ws');
    const coordinate = { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' };

    const initialFocus: AttentionFocus = {
      primaryFocus: ['routing'],
      relatedContext: [],
      dormantLenses: [],
    };
    const initialDigests: Record<string, DigestMeta> = {
      'd-1': {
        id: 'd-1',
        title: 'Routing Digest',
        summary: 'Routing digest',
        isSticky: true,
        tags: ['routing'],
        summarizedEvents: ['node-0'],
      },
    };

    wsSubject.next({
      type: 'sync_history',
      coordinate,
      recentEvents: [
        {
          id: 'node-2',
          type: 'prompt',
          timestamp: Temporal.Instant.from('2026-10-23T12:01:00Z'),
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Second message',
        },
        {
          id: 'node-3',
          type: 'model',
          timestamp: Temporal.Instant.from('2026-10-23T12:02:00Z'),
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Third message',
        },
      ],
      nextCursor: 'node-1',
      hasMore: true,
      digests: initialDigests,
      focus: initialFocus,
    } satisfies AppEvent);

    timelineMock.hasMore.set(true);
    timelineMock.nextCursor.set('node-1');

    service.loadHistoryPage();

    wsSubject.next({
      type: 'sync_history',
      coordinate,
      recentEvents: [
        {
          id: 'node-1',
          type: 'prompt',
          timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'First message',
        },
      ],
      nextCursor: '',
      hasMore: false,
      digests: {},
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    } satisfies AppEvent);

    const projected = graphStore.getProjectionItems(coordinate);
    expect(projected.map((node) => node.id)).toEqual(['node-1', 'node-2', 'node-3']);
    expect(cognitiveMock.activeFocus()).toEqual(initialFocus);
    expect(cognitiveMock.activeDigests()).toEqual(initialDigests);
  });

  it('inserts a sparse island with a (...) gap divider on jumpToDigest and seals the gap via fillTimelineGap using protojson GraphEventList', async () => {
    const coord = { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' };
    graphStore.upsert([
      {
        id: 'ev-80',
        type: 'prompt',
        timestamp: Temporal.Instant.from('2026-10-23T12:10:00Z'),
        tombstoned: false,
        content: 'Recent prompt',
      },
    ]);
    graphStore.resetProjection(coord, ['ev-80'], true);

    cognitiveMock.activeDigests.set({
      'd-early': {
        id: 'd-early',
        title: 'Hittite Archives',
        summary: 'Tapikka and Sapinuwa',
        isSticky: false,
        tags: ['hittites', 'archives'],
        summarizedEvents: ['ev-10', 'ev-11'],
      },
    });

    const jumpPromise = service.jumpToDigest('d-early');
    const fetchReq = httpMock.expectOne(
      (r) =>
        r.url === '/api/spaces/space-1/chats/chat-1/events' &&
        r.params.get('ids') === 'ev-10,ev-11'
    );
    fetchReq.flush({
      events: [
        {
          id: 'ev-10',
          timestamp: '2026-10-23T12:00:00Z',
          message: { type: 'PROMPT', text: 'Where?' },
        },
        {
          id: 'ev-11',
          timestamp: '2026-10-23T12:00:05Z',
          flowExecution: {
            flowId: 'flow-archive',
            taskId: 'chat-1',
            task: 'Archive lookup',
            status: 'FLOW_STATUS_COMPLETED',
            summary: 'Sapinuwa.',
            agents: [],
          },
        },
      ],
    });

    expect(await jumpPromise).toBe(true);
    expect(graphStore.nodes().get('ev-11')?.type).toBe('flow_execution');
    expect(timelineMock.requestScrollToEvent).toHaveBeenCalledWith('ev-10', ['ev-10', 'ev-11']);

    const entries = graphStore.getProjectionStreamEntries(coord);
    const gapEntry = entries.find((e) => e.kind === 'timeline_gap');
    expect(gapEntry).toBeTruthy();

    if (gapEntry && gapEntry.kind === 'timeline_gap') {
      const fillPromise = service.fillTimelineGap(gapEntry);
      const gapReq = httpMock.expectOne(
        (r) =>
          r.url === '/api/spaces/space-1/chats/chat-1/events' &&
          r.params.get('cursor') === 'ev-80' &&
          r.params.get('after') === 'ev-11'
      );
      gapReq.flush({
        events: [
          {
            id: 'ev-40',
            timestamp: '2026-10-23T12:05:00Z',
            message: { type: 'PROMPT', text: 'Middle' },
          },
        ],
      });
      await fillPromise;
    }

    const sealed = graphStore.getProjectionStreamEntries(coord);
    expect(sealed.some((e) => e.kind === 'timeline_gap')).toBe(false);
    expect(sealed.map((e) => (e.kind === 'item' ? e.item.id : ''))).toEqual([
      'ev-10',
      'ev-11',
      'ev-40',
      'ev-80',
    ]);
  });

  it('persists turn pinContext metadata and digest sticky pins via protojson PATCH endpoints', async () => {
    graphStore.upsert([
      {
        id: 'ev-1',
        type: 'prompt',
        timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
        tombstoned: false,
        content: 'Important invariant',
      },
    ]);

    const pinTurnPromise = service.setTurnPin(['ev-1'], { pinContext: true });
    const turnReq = httpMock.expectOne('/api/spaces/space-1/chats/chat-1/events/ev-1/pin');
    expect(turnReq.request.method).toBe('PATCH');
    expect(turnReq.request.body).toEqual({ pinUi: true, pinContext: true });
    turnReq.flush(null, { status: 204, statusText: 'No Content' });
    await pinTurnPromise;

    expect(graphStore.nodes().get('ev-1')?.metadata?.['pinned_context']).toBe('true');

    const pinDigestPromise = service.setDigestPin('d-1', { pinContext: true });
    const digestReq = httpMock.expectOne('/api/spaces/space-1/chats/chat-1/digests/d-1');
    expect(digestReq.request.method).toBe('PATCH');
    expect(digestReq.request.body).toEqual({ isSticky: true });
    digestReq.flush({ id: 'd-1', summary: 'S', isSticky: true });
    await pinDigestPromise;
  });

  it('should preserve activeFocus during worker preview_context and not clear flow logs on approval', () => {
    const existingFocus: AttentionFocus = {
      primaryFocus: ['auth', 'middleware'],
      relatedContext: [],
      dormantLenses: [],
    };
    cognitiveMock.activeFocus.set(existingFocus);

    service.connect('ws://localhost:8080/ws');

    wsSubject.next({
      type: 'preview_context',
      context: {
        spaceId: 'space-1',
        chatId: 'chat-1',
        previewId: 'prev-worker',
        stage: ContextStage.WORKER,
        managerSystemPrompt: 'Worker rules',
        longTermMemory: ['Context digest'],
        recentHistory: ['[catalyst] Build auth'],
        fileContexts: [{ path: 'src/auth.go', level: 'injected', tokenCount: 120 }],
        focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
      },
    } satisfies AppEvent);

    expect(cognitiveMock.activeFocus()).toEqual(existingFocus);
    expect(cognitiveMock.pendingContextReview()?.stage).toBe(ContextStage.WORKER);

    service.submitContextApproval(true, ['src/auth.go'], [0]);
    expect(flowMock.resetTurn).not.toHaveBeenCalled();
    expect(cognitiveMock.pendingContextReview()).toBeNull();
  });

  it('should format switchBranch correctly and clear the GraphStore', () => {
    const spyGraphClear = vi.spyOn(graphStore, 'clear');

    service.switchBranch('feature-v2');

    expect(spyGraphClear).toHaveBeenCalled();
    expect(timelineMock.isLoadingHistory()).toBe(true);
    expect(transportMock.send).toHaveBeenCalled();
  });

  it('should handle request_scaffold with container metadata and dispatch submitScaffoldDecision', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    wsSubject.next({
      type: 'request_scaffold',
      targetThinkState: 'golang',
      reasoning: 'Initialize Go module',
      runtime: 'container',
      image: 'thinkspace/golang-plugin:latest',
      scaffoldDirectories: ['src'],
    } satisfies AppEvent);

    expect(cognitiveMock.pendingScaffold()).toEqual({
      targetThinkState: 'golang',
      reasoning: 'Initialize Go module',
      runtime: 'container',
      image: 'thinkspace/golang-plugin:latest',
      scaffoldDirectories: ['src'],
    });

    service.submitScaffoldDecision(true);
    expect(cognitiveMock.pendingScaffold()).toBeNull();
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'scaffold_decision',
      approved: true,
    });
  });

  it('should route sync_subgraph directly to the GraphStore using the coordinate', () => {
    const spyReset = vi.spyOn(graphStore, 'resetProjection');

    service.connect('ws://localhost:8080/ws');

    wsSubject.next({
      type: 'sync_subgraph',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'flow-xyz' },
      events: [
        {
          id: 'sub-node',
          type: 'model',
          timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'data',
        },
      ],
    } satisfies AppEvent);

    expect(spyReset).toHaveBeenCalledWith(
      { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'flow-xyz' },
      ['sub-node'],
      false
    );
  });

  it('should append streamed_graph_event to the current projection list', () => {
    const spyAppend = vi.spyOn(graphStore, 'appendToProjection');

    service.connect('ws://localhost:8080/ws');

    wsSubject.next({
      type: 'streamed_graph_event',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
      event: {
        id: 'stream-1',
        type: 'prompt',
        timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
        tags: [],
        tombstoned: false,
        metadata: {},
        edges: {},
        content: 'live',
      },
    } satisfies AppEvent);

    expect(spyAppend).toHaveBeenCalledWith(
      { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
      ['stream-1']
    );
  });

  it('should route request_review roster and send selectedBranch or empty branch on rejection in submitReview', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    wsSubject.next({
      type: 'request_review',
      branch: 'candidate/cand-synth',
      prompt: 'Choose winner',
      candidates: [
        {
          candidateId: 'cand-synth',
          branchRef: 'candidate/cand-synth',
          agentId: 'synthesis',
          passed: false,
          isSynthesis: true,
          verificationTrace: 'test failed',
          files: [],
        },
        {
          candidateId: 'cand-w2',
          branchRef: 'candidate/cand-w2',
          agentId: 'agent-2',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [],
        },
      ],
    } satisfies AppEvent);

    expect(cognitiveMock.pendingReview()?.candidates).toHaveLength(2);
    expect(cognitiveMock.pendingReviewBranch()).toBe('candidate/cand-synth');

    service.submitReview({
      selectedBranch: 'candidate/cand-w2',
      accepted: true,
      reason: 'Pick passing worker 2',
    });

    expect(cognitiveMock.pendingReview()).toBeNull();
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'review_decision',
      branch: 'candidate/cand-w2',
      accepted: true,
      reason: 'Pick passing worker 2',
    });

    transportMock.send.mockClear();
    service.submitReview({
      selectedBranch: 'candidate/cand-w2',
      accepted: false,
      reason: 'Discard all',
    });
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'review_decision',
      branch: '',
      accepted: false,
      reason: 'Discard all',
    });
  });

  it('should route request_phase_gate, pause on activity, and dispatch phase gate decisions and structured prompts including targetFlow', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    wsSubject.next({
      type: 'request_phase_gate',
      gate: {
        phaseIndex: 1,
        totalPackages: 3,
        completedPackages: 1,
        completedPackageIds: ['wp-1'],
        nextPackageIds: ['wp-2'],
        prompt: 'Phase 1 complete.',
        summaryNodeId: 'sum-1',
        autoContinueAt: Temporal.Instant.from('2026-10-23T12:05:00Z'),
        remainingSeconds: 300,
        paused: false,
      },
    } satisfies AppEvent);

    expect(cognitiveMock.pendingPhaseGate()?.phaseIndex).toBe(1);

    service.pausePhaseGateOnActivity();
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'pause_phase_gate',
      paused: true,
    });

    transportMock.send.mockClear();
    service.submitPhaseGateDecision({ action: PhaseGateAction.CONTINUE });
    expect(cognitiveMock.pendingPhaseGate()).toBeNull();
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'phase_gate_decision',
      action: PhaseGateAction.CONTINUE,
      guidance: '',
    });

    transportMock.send.mockClear();
    service.submitPrompt({
      text: 'Audit tests across session',
      roleOverride: 'manager',
      flowOverride: EscalationFlow.GUIDED_EPIC,
      additionalContext: 'Focus on turn package',
    });
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'submit_prompt',
      text: 'Audit tests across session',
      spaceId: 'space-1',
      chatId: 'chat-1',
      options: {
        roleOverride: 'manager',
        flowOverride: EscalationFlow.GUIDED_EPIC,
        additionalContext: 'Focus on turn package',
      },
    });

    transportMock.send.mockClear();
    service.submitPrompt({
      text: 'Check concurrent cache safety',
      targetFlow: 'audit_race',
    });
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'submit_prompt',
      text: 'Check concurrent cache safety',
      spaceId: 'space-1',
      chatId: 'chat-1',
      options: {
        flowOverride: undefined,
        roleOverride: undefined,
        additionalContext: undefined,
        targetFlow: 'audit_race',
      },
    });
  });

  it('should route request_plan_review and dispatch submitPlanReviewDecision with tunedPlan', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    transportMock.send.mockClear();

    const initialPlan: EpicGraphPlan = {
      goal: 'Decouple models',
      invariants: 'Pure domain',
      packages: [
        {
          id: 'wp-1',
          title: 'Core specs',
          instruction: 'Add ModelSpec',
          dependsOn: [],
          targetFiles: ['internal/thinkstate/config.go'],
          agentCount: 1,
          requireGate: true,
          status: 'pending',
          attempt: 0,
        },
      ],
    };

    wsSubject.next({
      type: 'request_plan_review',
      review: {
        plan: initialPlan,
        prompt: 'Review blueprint',
      },
    } satisfies AppEvent);

    expect(cognitiveMock.pendingPlanReview()?.plan.goal).toBe('Decouple models');

    const tunedPlan: EpicGraphPlan = {
      ...initialPlan,
      packages: [{ ...initialPlan.packages[0], agentCount: 2 }],
    };

    service.submitPlanReviewDecision({
      approved: true,
      tunedPlan,
      reason: 'Tune wp-1 to 2 agents',
    });

    expect(cognitiveMock.pendingPlanReview()).toBeNull();
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'plan_review_decision',
      approved: true,
      tunedPlan,
      reason: 'Tune wp-1 to 2 agents',
    });
  });
});