import { TestBed } from '@angular/core/testing';
import { signal, computed, Signal, WritableSignal } from '@angular/core';
import { Subject } from 'rxjs';
import { describe, beforeEach, afterEach, it, expect, vi, Mock } from 'vitest';
import {
  AppEvent,
  AttentionFocus,
  BranchTagState,
  CandidateReviewRequest,
  ChatItem,
  ContextStage,
  DelegationStrategy,
  DigestMeta,
  EpicFinalResolutionPrompt,
  EscalationFlow,
  FileContextMetaData,
  FlowRecoveryDecision,
  FlowRecoveryRequest,
  FlowStagePlanConfig,
  ModelFallbackRequest,
  PendingScaffoldRequest,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
  ScaffoldDecisionInput,
} from '@org/llm-domain-chat';
import { DEFAULT_SPACE_SETTINGS } from '@org/llm-domain-thinkspace';
import { ChatSocketService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { ChatConnectionService } from './chat-connection.service';
import { GraphStore } from './graph.store';
import { TimelineStore } from './timeline.store';
import { AsideStore } from './aside.store';
import { FlowStore } from './flow.store';
import { CognitiveStore } from './cognitive.store';
import { UiSettingsService } from './ui-settings.service';

type StringSet = Set<string>;
type ReadonlyStringSet = ReadonlySet<string>;

interface MockChatSocketService {
  connected: WritableSignal<boolean>;
  connect: Mock<(url: string) => Subject<AppEvent>>;
  disconnect: Mock<() => void>;
  submitPrompt: Mock;
  startAside: Mock;
  submitAsidePrompt: Mock;
  parkAside: Mock;
  rejoinAside: Mock;
  cancelAsideTurn: Mock;
  retryTurn: Mock;
  cancelTurn: Mock;
  loadHistory: Mock;
  loadSubGraph: Mock;
  approveContext: Mock;
  selectStrategy: Mock;
  submitReviewDecision: Mock;
  submitScaffoldDecision: Mock<(decision: ScaffoldDecisionInput) => void>;
  submitPhaseGateDecision: Mock;
  pausePhaseGate: Mock;
  submitPlanReviewDecision: Mock;
  submitModelFallbackDecision: Mock;
  submitFlowRecoveryDecision: Mock<(decision: FlowRecoveryDecision) => void>;
  forkChat: Mock;
  inlineEdit: Mock;
  switchBranch: Mock;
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
  hasChatRole: WritableSignal<boolean>;
  supportsChallenge: WritableSignal<boolean>;
  defaultChallengeRetention: WritableSignal<'ephemeral' | 'keep_on_fix' | 'keep_always' | ''>;
  spaceSettings: WritableSignal<typeof DEFAULT_SPACE_SETTINGS>;
  loadShortcuts: Mock<(options?: unknown) => Promise<unknown>>;
  loadSpaceSettings: Mock<() => Promise<unknown>>;
  prepareContainerInBackground: Mock<(thinkState: string) => Promise<unknown>>;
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
  pendingStrategyCanMerge: WritableSignal<boolean>;
  pendingReview: WritableSignal<CandidateReviewRequest | null>;
  pendingReviewBranch: Signal<string | null>;
  pendingScaffold: WritableSignal<PendingScaffoldRequest | null>;
  pendingPhaseGate: WritableSignal<PhaseGateState | null>;
  pendingPlanReview: WritableSignal<PlanReviewRequest | null>;
  pendingEpicFinalResolution: WritableSignal<EpicFinalResolutionPrompt | null>;
  pendingModelFallback: WritableSignal<ModelFallbackRequest | null>;
  pendingFlowRecovery: WritableSignal<FlowRecoveryRequest | null>;
  activeFlowStagePlan: WritableSignal<FlowStagePlanConfig | null>;
  activeTurnAutoChallenged: WritableSignal<boolean>;
  setFlowStagePlan: Mock<(plan: FlowStagePlanConfig | null) => void>;
  activeFocus: WritableSignal<AttentionFocus | null>;
  activeTagState: WritableSignal<BranchTagState | null>;
  tagWarmTurns: WritableSignal<number>;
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
  let socketMock: MockChatSocketService;
  let timelineMock: MockTimelineStore;
  let workspaceMock: MockThinkspaceStateService;
  let flowMock: MockFlowStore;
  let cognitiveMock: MockCognitiveStore;
  let graphStore: GraphStore;
  let wsSubject: Subject<AppEvent>;

  beforeEach(() => {
    wsSubject = new Subject<AppEvent>();

    socketMock = {
      connected: signal(true),
      connect: vi.fn(() => wsSubject),
      disconnect: vi.fn(),
      submitPrompt: vi.fn(),
      startAside: vi.fn(),
      submitAsidePrompt: vi.fn(),
      parkAside: vi.fn(),
      rejoinAside: vi.fn(),
      cancelAsideTurn: vi.fn(),
      retryTurn: vi.fn(),
      cancelTurn: vi.fn(),
      loadHistory: vi.fn(),
      loadSubGraph: vi.fn(),
      approveContext: vi.fn(),
      selectStrategy: vi.fn(),
      submitReviewDecision: vi.fn(),
      submitScaffoldDecision: vi.fn(),
      submitPhaseGateDecision: vi.fn(),
      pausePhaseGate: vi.fn(),
      submitPlanReviewDecision: vi.fn(),
      submitModelFallbackDecision: vi.fn(),
      submitFlowRecoveryDecision: vi.fn(),
      forkChat: vi.fn(),
      inlineEdit: vi.fn(),
      switchBranch: vi.fn(),
    };

    timelineMock = {
      isLoadingHistory: signal(false),
      activeProjectionId: signal('main'),
      nextCursor: signal(''),
      hasMore: signal(false),
      coreChat: computed(() => []),
      setHistoryMetadata: vi.fn((_cursor: string, _more: boolean, projId: string) => {
        timelineMock.activeProjectionId.set(projId);
      }),
      isActiveView: vi.fn(() => true),
      requestScrollToEvent: vi.fn(),
      reportViewportAnchor: vi.fn(),
    };

    workspaceMock = {
      activeSpaceId: signal('space-1'),
      activeChatId: signal('chat-1'),
      hasChatRole: signal(true),
      supportsChallenge: signal(true),
      defaultChallengeRetention: signal('keep_on_fix'),
      spaceSettings: signal(DEFAULT_SPACE_SETTINGS),
      loadShortcuts: vi.fn().mockResolvedValue([]),
      loadSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
      prepareContainerInBackground: vi.fn().mockResolvedValue({ ready: true }),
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
      Object.values(activeDigestsSig())
        .filter((d) => d.kind !== 'aside')
        .sort((a, b) => a.id.localeCompare(b.id))
    );

    cognitiveMock = {
      resetTurn: vi.fn(),
      clearSession: vi.fn(),
      pendingContextReview: signal(null),
      pendingStrategy: signal(false),
      pendingStrategyCanChallenge: signal(false),
      pendingStrategyCanMerge: signal(false),
      pendingReview: pendingReviewSig,
      pendingReviewBranch: computed(() => pendingReviewSig()?.branch ?? null),
      pendingScaffold: signal(null),
      pendingPhaseGate: signal(null),
      pendingPlanReview: signal(null),
      pendingEpicFinalResolution: signal(null),
      pendingModelFallback: signal(null),
      pendingFlowRecovery: signal(null),
      activeFlowStagePlan: activeStagePlanSig,
      activeTurnAutoChallenged: signal(false),
      setFlowStagePlan: vi.fn((plan: FlowStagePlanConfig | null) => activeStagePlanSig.set(plan)),
      activeFocus: signal(null),
      activeTagState: signal(null),
      tagWarmTurns: signal(0),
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

    TestBed.configureTestingModule({
      providers: [
        ChatConnectionService,
        AsideStore,
        GraphStore,
        UiSettingsService,
        { provide: ChatSocketService, useValue: socketMock },
        { provide: TimelineStore, useValue: timelineMock },
        { provide: ThinkspaceStateService, useValue: workspaceMock },
        { provide: FlowStore, useValue: flowMock },
        { provide: CognitiveStore, useValue: cognitiveMock },
      ],
    });

    service = TestBed.inject(ChatConnectionService);
    asideStore = TestBed.inject(AsideStore);
    graphStore = TestBed.inject(GraphStore);
  });

  afterEach(() => {
    vi.restoreAllMocks();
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

    expect(socketMock.loadHistory).toHaveBeenCalledTimes(1);
    expect(socketMock.loadHistory).toHaveBeenCalledWith('space-1', 'chat-1', '', 20, 10);
  });

  it('upserts live main digests on digests_upserted for the active chat and ignores other chats', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    wsSubject.next({
      type: 'digests_upserted',
      spaceId: 'space-1',
      chatId: 'other-chat',
      digests: [
        {
          id: 'd-ignore',
          kind: 'main',
          title: 'Other Chat Digest',
          summary: 'Ignored',
          isSticky: false,
          tags: [],
          summarizedEvents: [],
        },
      ],
    } satisfies AppEvent);
    expect(cognitiveMock.activeDigests()['d-ignore']).toBeUndefined();

    wsSubject.next({
      type: 'digests_upserted',
      spaceId: 'space-1',
      chatId: 'chat-1',
      digests: [
        {
          id: 'd-live-main',
          kind: 'main',
          title: 'Ur III Administration',
          summary: 'Live background digest',
          isSticky: false,
          tags: ['sumerian'],
          summarizedEvents: ['ev-1', 'ev-2'],
        },
      ],
    } satisfies AppEvent);

    expect(cognitiveMock.activeDigests()['d-live-main']?.title).toBe('Ur III Administration');
    expect(cognitiveMock.digestChapters().map((d) => d.id)).toEqual(['d-live-main']);
  });

  it('hydrates 3-speed BranchTagState on sync_history, updates activeTagState + activeFocus from live tag receipts, and syncs tagWarmTurns from chat_runtime_state', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    const ts = Temporal.Instant.from('2026-10-23T12:00:00Z');
    wsSubject.next({
      type: 'sync_history',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
      nextCursor: '',
      hasMore: false,
      digests: {},
      focus: { primaryFocus: ['film', 'noir'], relatedContext: ['bogart'], dormantLenses: [] },
      tagState: {
        pinnedTags: ['film'],
        epochTags: ['noir'],
        fastTags: [],
        warmTurnsRemaining: 3,
      },
      recentEvents: [],
    } satisfies AppEvent);

    expect(cognitiveMock.activeTagState()).toEqual({
      pinnedTags: ['film'],
      epochTags: ['noir'],
      fastTags: [],
      warmTurnsRemaining: 3,
    });
    expect(cognitiveMock.tagWarmTurns()).toBe(3);

    wsSubject.next({
      type: 'streamed_graph_event',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
      event: {
        id: 'ev-tag-switch',
        type: 'system',
        timestamp: ts,
        tags: ['sinners', 'blues'],
        tombstoned: false,
        metadata: {
          action: 'tag_switch',
          tag_mode: 'replace',
          epoch_tags: 'sinners',
          fast_tags: 'blues',
        },
        edges: {},
        content: 'Epoch tags set to: sinners · Fast tags: blues',
      },
    } satisfies AppEvent);

    expect(cognitiveMock.activeTagState()).toEqual({
      pinnedTags: ['film'],
      epochTags: ['sinners'],
      fastTags: ['blues'],
      warmTurnsRemaining: 3,
    });
    expect(cognitiveMock.activeFocus()?.primaryFocus).toEqual(['blues', 'film', 'sinners']);

    wsSubject.next({
      type: 'chat_runtime_state',
      spaceId: 'space-1',
      chatId: 'chat-1',
      mainTurnActive: false,
      mainAwaitingHumanGate: false,
      activeAsideBranches: [],
      tagWarmTurns: 2,
    } satisfies AppEvent);

    expect(cognitiveMock.tagWarmTurns()).toBe(2);
    expect(cognitiveMock.activeTagState()?.warmTurnsRemaining).toBe(2);
  });

  it('keeps isDeepTurnEscalated false on normal chat turns, activates on escalation, and reconciles server chat_runtime_state snapshots', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    service.submitPrompt('Fast chat question');
    expect(service.isTurnRunning()).toBe(true);
    expect(service.isMainTurnActive()).toBe(true);
    expect(service.isDeepTurnEscalated()).toBe(false);

    wsSubject.next({
      type: 'telemetry_event',
      channel: 'manager',
      id: 'tel-esc-1',
      eventType: 'escalation',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:05Z'),
      message: 'Escalating to Lead Architect',
      summary: '',
      payload: {
        type: 'escalation',
        objective: 'Refactor session layer',
        contextBrief: 'Split brancher',
        recommendedFlow: EscalationFlow.GUIDED_EPIC,
      },
    } satisfies AppEvent);

    expect(service.isDeepTurnEscalated()).toBe(true);

    wsSubject.next({
      type: 'streamed_graph_event',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
      event: {
        id: 'mgr-prose-1',
        type: 'model',
        timestamp: Temporal.Instant.from('2026-10-23T12:00:08Z'),
        tags: [],
        tombstoned: false,
        metadata: { context_recipe_id: 'rec-mgr-1' },
        edges: {},
        content: 'Direct Architect response without spawning sub-agents.',
      },
    } satisfies AppEvent);

    expect(service.isTurnRunning()).toBe(false);
    expect(service.isMainTurnActive()).toBe(false);
    expect(service.isDeepTurnEscalated()).toBe(false);

    wsSubject.next({
      type: 'chat_runtime_state',
      spaceId: 'space-1',
      chatId: 'chat-1',
      mainTurnActive: true,
      mainAwaitingHumanGate: true,
      activeAsideBranches: ['aside-0195'],
    } satisfies AppEvent);
    expect(service.isMainTurnActive()).toBe(true);
    expect(service.isMainAwaitingGate()).toBe(true);
    expect(service.isTurnRunning()).toBe(false);
    expect(asideStore.isBranchRunning('aside-0195')).toBe(true);

    wsSubject.next({
      type: 'chat_runtime_state',
      spaceId: 'space-1',
      chatId: 'chat-1',
      mainTurnActive: false,
      mainAwaitingHumanGate: false,
      activeAsideBranches: [],
    } satisfies AppEvent);
    expect(service.isMainTurnActive()).toBe(false);
    expect(service.isTurnRunning()).toBe(false);
    expect(asideStore.isBranchRunning('aside-0195')).toBe(false);
  });

  it('restores only graph-persisted aside_status=open asides on sync_history, keeps folded ignored tail asides collapsed, and dispatches parkAside when folding an open aside', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    socketMock.loadSubGraph.mockClear();

    const ts = Temporal.Instant.from('2026-10-23T12:00:00Z');
    wsSubject.next({
      type: 'sync_history',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main-01a2370e' },
      nextCursor: '',
      hasMore: false,
      digests: {},
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
      recentEvents: [
        {
          id: 'p-1',
          type: 'prompt',
          timestamp: ts,
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Turn 1',
        },
        {
          id: 'm-1',
          type: 'model',
          timestamp: ts,
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Reply 1',
        },
        {
          id: 'bf-open',
          type: 'branch_fork',
          timestamp: ts,
          tags: [],
          tombstoned: false,
          metadata: { aside_status: 'open' },
          edges: {},
          content: 'Aside open',
          forkedBranch: 'aside-open',
          parentBranch: 'main',
          forkPoint: 'm-1',
          kind: 'aside',
          label: 'Aside open',
        },
        {
          id: 'p-2',
          type: 'prompt',
          timestamp: ts,
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Turn 2',
        },
        {
          id: 'm-2',
          type: 'model',
          timestamp: ts,
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Reply 2',
        },
        {
          id: 'bf-parked-tail',
          type: 'branch_fork',
          timestamp: ts,
          tags: [],
          tombstoned: false,
          metadata: { aside_status: 'ignored' },
          edges: {},
          content: 'Folded tail aside',
          forkedBranch: 'aside-parked-tail',
          parentBranch: 'main-01a2370e',
          forkPoint: 'm-2',
          kind: 'aside',
          label: 'Folded tail aside',
        },
      ],
    } satisfies AppEvent);

    expect(timelineMock.activeProjectionId()).toBe('main-01a2370e');
    expect(asideStore.threads().get('aside-parked-tail')?.lifecycle).toBe('ignored');
    expect(asideStore.expandedAsideBranch()).toBe('aside-open');
    expect(asideStore.activeAsideBranch()).toBe('aside-open');
    expect(socketMock.loadSubGraph).toHaveBeenCalledTimes(1);
    expect(socketMock.loadSubGraph).toHaveBeenCalledWith('space-1', 'chat-1', 'aside-open');

    service.parkAside('aside-open');
    expect(socketMock.parkAside).toHaveBeenCalledWith('space-1', 'chat-1', 'aside-open');
    expect(asideStore.expandedAsideBranch()).toBeNull();
    expect(asideStore.threads().get('aside-open')?.lifecycle).toBe('ignored');

    service.submitAsidePrompt('Continue parked tangent', 'aside-parked-tail');
    expect(socketMock.submitAsidePrompt).toHaveBeenCalledWith(
      'space-1',
      'chat-1',
      'aside-parked-tail',
      'Continue parked tangent',
      { additionalContext: undefined, contextSources: undefined }
    );
    expect(asideStore.threads().get('aside-parked-tail')?.lifecycle).toBe('open');
  });

  it('routes concurrent main and aside chat_stream, telemetry, aside_started, and aside_rejoined without cross-projection collision', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();
    socketMock.loadHistory.mockClear();

    service.submitPrompt('Deep main turn');
    expect(service.isTurnRunning()).toBe(true);

    service.startAside({ forkPoint: 'ev-1', initialPrompt: 'Quick side question' });
    expect(asideStore.isDrawerOpen()).toBe(true);
    expect(asideStore.isStartingAside()).toBe(true);
    expect(asideStore.isAsideTurnRunning()).toBe(true);
    expect(socketMock.startAside).toHaveBeenCalledWith('space-1', 'chat-1', {
      forkPoint: 'ev-1',
      initialPrompt: 'Quick side question',
    });

    wsSubject.next({
      type: 'aside_started',
      spaceId: 'space-1',
      chatId: 'chat-1',
      asideBranch: 'aside-0195',
      forkPoint: 'ev-1',
    } satisfies AppEvent);

    expect(asideStore.activeAsideBranch()).toBe('aside-0195');
    expect(socketMock.loadSubGraph).toHaveBeenCalledWith('space-1', 'chat-1', 'aside-0195');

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

    service.rejoinAside('aside_digest');
    expect(asideStore.isRejoining()).toBe(true);
    expect(socketMock.rejoinAside).toHaveBeenCalledWith(
      'space-1',
      'chat-1',
      'aside-0195',
      'aside_digest'
    );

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
          kind: 'aside',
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
    expect(asideStore.threads().get('aside-0195')?.lifecycle).toBe('sealed');
    expect(cognitiveMock.activeDigests()['d-aside-1']?.title).toBe('Aside Takeaways');
    expect(cognitiveMock.digestChapters()).toEqual([]);
  });

  it('routes request_strategy with canChallenge & canMerge, dispatches MERGE strategy, and forwards multi-branch submitReview', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    wsSubject.next({
      type: 'request_strategy',
      active: true,
      canChallenge: true,
      canMerge: true,
    } satisfies AppEvent);

    expect(cognitiveMock.pendingStrategy()).toBe(true);
    expect(cognitiveMock.pendingStrategyCanChallenge()).toBe(true);
    expect(cognitiveMock.pendingStrategyCanMerge()).toBe(true);

    service.selectStrategy({
      strategy: DelegationStrategy.MERGE,
      autoAccept: true,
    });

    expect(cognitiveMock.pendingStrategy()).toBe(false);
    expect(cognitiveMock.pendingStrategyCanMerge()).toBe(false);
    expect(service.isTurnRunning()).toBe(true);
    expect(socketMock.selectStrategy).toHaveBeenCalledWith(
      DelegationStrategy.MERGE,
      true,
      ''
    );

    service.submitReview({
      selectedBranch: 'candidate/cand-1',
      selectedBranches: ['candidate/cand-1', 'candidate/cand-2'],
      accepted: true,
      reason: 'Merge both disjoint files',
    });

    expect(service.isTurnRunning()).toBe(true);
    expect(socketMock.submitReviewDecision).toHaveBeenCalledWith(
      'candidate/cand-1',
      true,
      'Merge both disjoint files',
      ['candidate/cand-1', 'candidate/cand-2']
    );
  });

  it('forwards edited branchInstructions on worker approveContext and auto-executes pre-flight FlowStagePlanConfig presets', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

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

    expect(socketMock.approveContext).toHaveBeenCalledWith(
      true,
      ['src/auth.go'],
      [0, 1],
      { 'agent-1': 'Overridden approach 1 with mutex' }
    );

    socketMock.selectStrategy.mockClear();

    wsSubject.next({
      type: 'request_strategy',
      active: true,
      canChallenge: true,
    } satisfies AppEvent);

    expect(cognitiveMock.pendingStrategy()).toBe(false);
    expect(socketMock.selectStrategy).toHaveBeenCalledWith(
      DelegationStrategy.CHALLENGE,
      false,
      'ephemeral'
    );

    socketMock.selectStrategy.mockClear();

    wsSubject.next({
      type: 'request_strategy',
      active: true,
      canChallenge: false,
    } satisfies AppEvent);

    expect(socketMock.selectStrategy).toHaveBeenCalledWith(
      DelegationStrategy.REFINE,
      true,
      'ephemeral'
    );
    expect(cognitiveMock.activeFlowStagePlan()).toBeNull();
  });

  it('stores enriched request_scaffold metadata and launches background container preparation when prepareContainerInBackground is requested', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    const spec = {
      spaceId: 'space-1',
      sourceRoot: 'main',
      thinkState: 'typescript',
      hasToolchain: true,
      recommendedRuntime: 'container' as const,
      recommendedLocalVerify: 'safe' as const,
      scaffoldDirectories: ['src', 'docs'],
      configTargetPath: '/space/chats/configs/typescript.yaml',
      configExistsOnDisk: false,
      configYaml: '',
      defaultConfigYaml: '',
      container: {
        supported: true,
        state: 'needs_provision' as const,
        ready: true,
        image: 'thinkspace/typescript-plugin:latest',
        supportsChallenge: true,
        requirements: [],
        activeCommands: ['npx tsc --noEmit', 'npx vitest run'],
      },
      localProfiles: [
        {
          level: 'safe' as const,
          ready: true,
          supportsChallenge: false,
          requirements: [],
          activeCommands: ['npx tsc --noEmit'],
          skippedCommands: ['npx vitest run'],
        },
      ],
    };

    wsSubject.next({
      type: 'request_scaffold',
      reasoning: 'TypeScript AST & test setup',
      spec,
    } satisfies AppEvent);

    expect(cognitiveMock.pendingScaffold()).toEqual({
      reasoning: 'TypeScript AST & test setup',
      spec,
    });

    service.submitScaffoldDecision({
      approved: true,
      selectedRuntime: 'local',
      localVerify: 'safe',
      prepareContainerInBackground: true,
    });

    expect(cognitiveMock.pendingScaffold()).toBeNull();
    expect(service.isTurnRunning()).toBe(true);
    expect(socketMock.submitScaffoldDecision).toHaveBeenCalledWith({
      approved: true,
      selectedRuntime: 'local',
      localVerify: 'safe',
      prepareContainerInBackground: true,
    });
    expect(workspaceMock.prepareContainerInBackground).toHaveBeenCalledWith(
      'typescript',
      undefined,
      'main'
    );
  });

  it('pauses at request_flow_recovery gate and resumes or cancels via submitFlowRecoveryDecision', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    wsSubject.next({
      type: 'request_flow_recovery',
      request: {
        prompt: 'Automatic retry failed: 429 RESOURCE_EXHAUSTED. Retry again or cancel?',
        failedPackages: [
          {
            id: 'agent-1',
            title: 'agent-1',
            instruction: 'Create Ur-Nammu',
            dependsOn: [],
            targetFiles: ['sumerian/ur-3/code-of-ur-nammu.md'],
            agentCount: 1,
            requireGate: false,
            status: 'failed',
            failureTrace: '429 RESOURCE_EXHAUSTED',
            attempt: 2,
          },
        ],
      },
    } satisfies AppEvent);

    expect(service.isMainAwaitingGate()).toBe(true);
    expect(service.isTurnRunning()).toBe(false);
    expect(cognitiveMock.pendingFlowRecovery()?.failedPackages).toHaveLength(1);

    service.submitFlowRecoveryDecision({
      action: 'retry',
      targetPackageIds: ['agent-1'],
      guidance: 'Budget replenished',
    });

    expect(cognitiveMock.pendingFlowRecovery()).toBeNull();
    expect(service.isTurnRunning()).toBe(true);
    expect(service.isDeepTurnEscalated()).toBe(true);
    expect(socketMock.submitFlowRecoveryDecision).toHaveBeenCalledWith({
      action: 'retry',
      targetPackageIds: ['agent-1'],
      guidance: 'Budget replenished',
    });

    wsSubject.next({
      type: 'request_flow_recovery',
      request: {
        prompt: 'Retry failed again.',
        failedPackages: [],
      },
    } satisfies AppEvent);

    service.submitFlowRecoveryDecision({ action: 'skip' });
    expect(cognitiveMock.pendingFlowRecovery()).toBeNull();
    expect(service.isMainTurnActive()).toBe(false);
    expect(service.isTurnRunning()).toBe(false);
  });

  it('merges workspace composer preset role & contextStrategy into submitPrompt and forwards retainedDigestIndices on submitContextApproval', () => {
    const activePresetSig = signal({ id: 'architect', label: 'Architect', role: 'manager' });
    const selectedStratSig = signal<'auto' | 'short' | 'medium' | 'long'>('short');
    Object.assign(workspaceMock, {
      activeModePreset: activePresetSig,
      selectedContextStrategy: selectedStratSig,
    });

    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    service.submitPrompt('Check interfaces');
    expect(service.isDeepTurnEscalated()).toBe(true);
    expect(socketMock.submitPrompt).toHaveBeenCalledWith(
      'Check interfaces',
      'space-1',
      'chat-1',
      expect.objectContaining({
        roleOverride: 'manager',
        contextStrategy: 'short',
      })
    );

    service.submitContextApproval(true, ['src/a.go'], [0, 1], undefined, undefined, [0, 2]);
    expect(socketMock.approveContext).toHaveBeenCalledWith(
      true,
      ['src/a.go'],
      [0, 1],
      {},
      [0, 2]
    );
  });

  it('tracks sessionPhase lifecycle (connecting -> hydrating -> ready), surfaces cold hydration telemetry, and preserves newer UUIDv7 live nodes across late sync_history', () => {
    expect(service.sessionPhase()).toBe('connecting');
    expect(service.isSessionReady()).toBe(false);

    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    expect(service.sessionPhase()).toBe('hydrating');
    expect(service.isSessionReady()).toBe(false);

    wsSubject.next({
      type: 'telemetry_event',
      channel: 'system',
      id: 'tel-hyd-1',
      eventType: 'session_hydrating',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      message: 'Hydrating chat history from ledger...',
      summary: '',
    } satisfies AppEvent);
    expect(service.hydrationStatusMessage()).toBe('Hydrating chat history from ledger...');

    const olderId = '01950000-0000-7000-8000-000000000010';
    const livePromptId = '01950000-0000-7000-8000-000000000099';
    wsSubject.next({
      type: 'streamed_graph_event',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
      event: {
        id: livePromptId,
        type: 'prompt',
        timestamp: Temporal.Instant.from('2026-10-23T12:00:02Z'),
        tags: [],
        tombstoned: false,
        metadata: {},
        edges: {},
        content: 'In-flight prompt',
      },
    } satisfies AppEvent);

    wsSubject.next({
      type: 'sync_history',
      coordinate: { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' },
      nextCursor: '',
      hasMore: false,
      digests: {},
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
      recentEvents: [
        {
          id: olderId,
          type: 'prompt',
          timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Older disk prompt',
        },
      ],
    } satisfies AppEvent);

    expect(service.sessionPhase()).toBe('ready');
    expect(service.isSessionReady()).toBe(true);
    expect(service.hydrationStatusMessage()).toBe('');
    expect(graphStore.projections().get('space-1:chat-1:main')).toEqual([
      olderId,
      livePromptId,
    ]);
  });
});