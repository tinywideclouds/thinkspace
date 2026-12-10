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

  it('tears down prior WebSocket subscription on repeated connect() calls and resets FlowStore.clearSession()', () => {
    service.connect('ws://localhost:8080/ws');
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    expect(flowMock.clearSession).toHaveBeenCalledTimes(1);

    wsSubject.next({
      type: 'chat_stream',
      nodeId: 'reply-dedup',
      text: 'once',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
    } satisfies AppEvent);

    const node = graphStore.nodes().get('reply-dedup');
    expect(node && 'content' in node ? node.content : '').toBe('once');
  });

  it('automatically requests initial loadHistory with 20 chat blocks and 10 digests when connected', () => {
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

    service.submitPrompt('Deep main turn');
    expect(service.isTurnRunning()).toBe(true);

    service.startAside({ forkPoint: 'ev-1', initialPrompt: 'Quick side question' });
    expect(asideStore.isDrawerOpen()).toBe(true);
    expect(asideStore.isStartingAside()).toBe(true);
    expect(asideStore.isAsideTurnRunning()).toBe(true);

    transportMock.send.mockClear();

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

    transportMock.send.mockClear();
    service.rejoinAside('aside_digest');
    expect(asideStore.isRejoining()).toBe(true);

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

  it('routes request_strategy with canChallenge and dispatches selectStrategy with challengeRetention', () => {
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
    expect(transportMock.send).toHaveBeenCalledWith({
      kind: 'select_strategy',
      strategyId: DelegationStrategy.CHALLENGE,
      autoAccept: false,
      challengeRetention: 'ephemeral',
    });
  });

  it('forwards edited branchInstructions on worker approveContext and auto-executes pre-flight FlowStagePlanConfig presets', () => {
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

  it('inserts a sparse island with a (...) gap divider on jumpToDigest and seals the gap via fillTimelineGap', async () => {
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
});