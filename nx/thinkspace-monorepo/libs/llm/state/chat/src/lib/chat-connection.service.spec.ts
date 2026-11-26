import { TestBed } from '@angular/core/testing';
import { ChatConnectionService } from './chat-connection.service';
import { TransportService } from '@org/llm-core-transport';
import { GraphStore } from './graph.store';
import { TimelineStore } from './timeline.store';
import { FlowStore } from './flow.store';
import { CognitiveStore } from './cognitive.store';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { UiSettingsService } from './ui-settings.service';
import { Subject } from 'rxjs';
import {
  AppEvent,
  ContextStage,
  DelegationStrategy,
  LlmFacade,
  PreviewContext,
  AttentionFocus,
  DigestMeta,
  FileContextMetaData,
} from '@org/llm-core-facade';
import { describe, beforeEach, afterEach, it, expect, vi, Mock } from 'vitest';
import { signal, computed, Signal, WritableSignal } from '@angular/core';
import { ChatItem } from './chat.models';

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
  isActiveView: Mock<(c: unknown) => boolean>;
}

interface MockThinkspaceStateService {
  activeSpaceId: WritableSignal<string | null>;
  activeChatId: WritableSignal<string | null>;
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
  pendingReviewBranch: WritableSignal<string | null>;
  pendingTransition: WritableSignal<{ targetThinkState: string; reasoning: string } | null>;
  activeFocus: WritableSignal<AttentionFocus | null>;
  activeDigests: WritableSignal<Record<string, DigestMeta>>;
  activeWorkbench: WritableSignal<FileContextMetaData[]>;
  autoApproveContext: WritableSignal<boolean>;
}

describe('ChatConnectionService', () => {
  let service: ChatConnectionService;
  let transportMock: MockTransportService;
  let timelineMock: MockTimelineStore;
  let workspaceMock: MockThinkspaceStateService;
  let flowMock: MockFlowStore;
  let cognitiveMock: MockCognitiveStore;
  let graphStore: GraphStore;
  let wsSubject: Subject<unknown>;

  beforeEach(() => {
    vi.stubGlobal('Temporal', {
      Now: { instant: () => ({ toString: () => '2026-10-23T12:00:00Z' }) },
      Instant: { from: (s: string) => ({ toString: () => s }) },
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
    };

    workspaceMock = {
      activeSpaceId: signal('space-1'),
      activeChatId: signal('chat-1'),
    };

    flowMock = {
      resetTurn: vi.fn(),
      clearSession: vi.fn(),
      appendSystemLog: vi.fn(),
      processTelemetry: vi.fn(),
      manualClearLogs: vi.fn(),
    };

    cognitiveMock = {
      resetTurn: vi.fn(),
      clearSession: vi.fn(),
      pendingContextReview: signal(null),
      pendingStrategy: signal(false),
      pendingReviewBranch: signal('branch-1'),
      pendingTransition: signal(null),
      activeFocus: signal(null),
      activeDigests: signal({}),
      activeWorkbench: signal([]),
      autoApproveContext: signal(false),
    };

    vi.spyOn(LlmFacade, 'toDomain').mockImplementation((ev: unknown) => ev as AppEvent);
    vi.spyOn(LlmFacade, 'createLoadHistory').mockImplementation((spaceId, chatId, cursor, limit) =>
      ({ kind: 'load_history', spaceId, chatId, cursor, limit }) as never
    );
    vi.spyOn(LlmFacade, 'createSwitchBranch').mockImplementation((spaceId, chatId, targetBranch) =>
      ({ kind: 'switch_branch', spaceId, chatId, targetBranch }) as never
    );
    vi.spyOn(LlmFacade, 'createApproveContext').mockImplementation((approved, retainedFilePaths, retainedHistoryIndices) =>
      ({ kind: 'approve_context', approved, retainedFilePaths, retainedHistoryIndices }) as never
    );
    vi.spyOn(LlmFacade, 'createSelectStrategy').mockImplementation(
      (strategyId: DelegationStrategy, autoAccept?: boolean) =>
        ({ kind: 'select_strategy', strategyId, autoAccept: Boolean(autoAccept) }) as never
    );

    TestBed.configureTestingModule({
      providers: [
        ChatConnectionService,
        GraphStore,
        { provide: TransportService, useValue: transportMock },
        { provide: TimelineStore, useValue: timelineMock },
        { provide: ThinkspaceStateService, useValue: workspaceMock },
        { provide: FlowStore, useValue: flowMock },
        { provide: CognitiveStore, useValue: cognitiveMock },
        { provide: UiSettingsService, useValue: { pagination: signal({ size: 50 }) } },
      ],
    });

    service = TestBed.inject(ChatConnectionService);
    graphStore = TestBed.inject(GraphStore);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('should automatically request initial loadHistory when connected with an active space and chat', () => {
    service.connect('ws://localhost:8080/ws');
    TestBed.flushEffects();

    expect(transportMock.send).toHaveBeenCalledTimes(1);
    expect(transportMock.send.mock.calls[0][0]).toEqual({
      kind: 'load_history',
      spaceId: 'space-1',
      chatId: 'chat-1',
      cursor: '',
      limit: 50,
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
      limit: 50,
    });
  });

  it('should route initial sync_history into GraphStore resetProjection and update digests/focus', () => {
    const spyUpsert = vi.spyOn(graphStore, 'upsert');
    const spyReset = vi.spyOn(graphStore, 'resetProjection');
    cognitiveMock.activeDigests.set({ 'stale-1': { id: 'stale-1', summary: 'Old', isSticky: true } });

    service.connect('ws://localhost:8080/ws');

    const event: AppEvent = {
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
    };

    wsSubject.next(event);

    expect(spyUpsert).toHaveBeenCalled();
    expect(spyReset).toHaveBeenCalledWith({ spaceId: 'space-1', chatId: 'chat-1', projectionId: 'feature-A' }, ['1']);
    expect(timelineMock.setHistoryMetadata).toHaveBeenCalledWith('cursor-123', true, 'feature-A');
    expect(cognitiveMock.activeDigests()).toEqual({});
  });

  it('should prepend paginated sync_history pages without wiping subsequent entries or clearing focus/digests', () => {
    service.connect('ws://localhost:8080/ws');
    const coord = { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' };

    // 1. Hydrate initial tail page (nodes 2 and 3)
    const initialFocus: AttentionFocus = {
      primaryFocus: ['routing'],
      relatedContext: [],
      dormantLenses: [],
    };
    const initialDigests: Record<string, DigestMeta> = {
      'd-1': { id: 'd-1', summary: 'Routing digest', isSticky: true },
    };

    wsSubject.next({
      type: 'sync_history',
      coordinate: coord,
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

    // 2. Scroll to top triggers loadHistoryPage()
    service.loadHistoryPage();

    // 3. Server responds with older page (node-1) and empty digests/focus
    wsSubject.next({
      type: 'sync_history',
      coordinate: coord,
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

    // Projection must retain all 3 entries in chronological order AND preserve focus/digests
    const projected = graphStore.getProjectionItems(coord);
    expect(projected.map((n) => n.id)).toEqual(['node-1', 'node-2', 'node-3']);
    expect(cognitiveMock.activeFocus()).toEqual(initialFocus);
    expect(cognitiveMock.activeDigests()).toEqual(initialDigests);
  });

  it('should preserve activeFocus during worker preview_context and not clear flow logs on approval', () => {
    const existingFocus: AttentionFocus = {
      primaryFocus: ['auth', 'middleware'],
      relatedContext: [],
      dormantLenses: [],
    };
    cognitiveMock.activeFocus.set(existingFocus);

    service.connect('ws://localhost:8080/ws');

    const workerPreview: AppEvent = {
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
    };

    wsSubject.next(workerPreview);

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

  it('should handle request_transition mapping to targetThinkState', () => {
    service.connect('ws://localhost:8080/ws');

    const event: AppEvent = {
      type: 'request_transition',
      targetThinkState: 'golang',
      reasoning: 'test',
    };

    wsSubject.next(event);

    expect(cognitiveMock.pendingTransition()).toEqual({ targetThinkState: 'golang', reasoning: 'test' });
  });

  it('should route sync_subgraph directly to the GraphStore using the coordinate', () => {
    const spyReset = vi.spyOn(graphStore, 'resetProjection');

    service.connect('ws://localhost:8080/ws');

    const event: AppEvent = {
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
    };

    wsSubject.next(event);

    expect(spyReset).toHaveBeenCalledWith({ spaceId: 'space-1', chatId: 'chat-1', projectionId: 'flow-xyz' }, ['sub-node']);
  });

  it('should append streamed_graph_event to the current projection list', () => {
    const spyAppend = vi.spyOn(graphStore, 'appendToProjection');

    service.connect('ws://localhost:8080/ws');

    const event: AppEvent = {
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
    };

    wsSubject.next(event);

    expect(spyAppend).toHaveBeenCalledWith({ spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' }, ['stream-1']);
  });
});