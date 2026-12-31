import { TestBed } from '@angular/core/testing';
import { computed, signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { ChatItem, DigestMeta, GraphEvent } from '@org/llm-domain-chat';
import { ChatApiService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { AsideStore } from './aside.store';
import { ChatSessionCoordinator } from './chat-session-coordinator';
import { CognitiveStore } from './cognitive.store';
import { GraphStore } from './graph.store';
import { TimelineStore } from './timeline.store';
import { UiSettingsService } from './ui-settings.service';

describe('ChatSessionCoordinator', () => {
  let coordinator: ChatSessionCoordinator;
  let asideStore: AsideStore;
  let graphStore: GraphStore;
  let chatApiMock: {
    getDigests: Mock;
    patchDigest: Mock;
    batchUpdateEventTags: Mock;
    getEventsByIds: Mock;
    getEventsWindow: Mock;
    tombstoneEvent: Mock;
    detachEvent: Mock;
    pinEvent: Mock;
  };
  let timelineMock: {
    activeProjectionId: WritableSignal<string>;
    requestScrollToEvent: Mock;
    reportViewportAnchor: Mock;
  };
  let cognitiveMock: {
    activeDigests: WritableSignal<Record<string, DigestMeta>>;
    digestChapters: ReturnType<typeof computed<DigestMeta[]>>;
    oldestDigestCursor: ReturnType<typeof computed<string>>;
    loadingDigestIds: WritableSignal<Set<string>>;
    hasMoreDigests: WritableSignal<boolean>;
    isLoadingMoreDigests: WritableSignal<boolean>;
    pinnedTurnUiIds: WritableSignal<Set<string>>;
    setTurnUiPin: Mock;
    toggleDigestUiPin: Mock;
    upsertDigests: Mock;
  };

  beforeEach(() => {
    chatApiMock = {
      getDigests: vi.fn().mockResolvedValue([]),
      patchDigest: vi.fn().mockResolvedValue({}),
      batchUpdateEventTags: vi.fn().mockResolvedValue([]),
      getEventsByIds: vi.fn().mockResolvedValue([]),
      getEventsWindow: vi.fn().mockResolvedValue([]),
      tombstoneEvent: vi.fn().mockResolvedValue(undefined),
      detachEvent: vi.fn().mockResolvedValue(undefined),
      pinEvent: vi.fn().mockResolvedValue(undefined),
    };

    timelineMock = {
      activeProjectionId: signal('main'),
      requestScrollToEvent: vi.fn(),
      reportViewportAnchor: vi.fn(),
    };

    const activeDigestsSig = signal<Record<string, DigestMeta>>({});
    const digestChaptersSig = computed(() =>
      Object.values(activeDigestsSig())
        .filter((d) => d.kind !== 'aside')
        .sort((a, b) => a.id.localeCompare(b.id))
    );

    cognitiveMock = {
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
    };

    TestBed.configureTestingModule({
      providers: [
        ChatSessionCoordinator,
        AsideStore,
        GraphStore,
        UiSettingsService,
        { provide: ChatApiService, useValue: chatApiMock },
        { provide: TimelineStore, useValue: timelineMock },
        { provide: CognitiveStore, useValue: cognitiveMock },
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('space-1'),
            activeChatId: signal('chat-1'),
          },
        },
      ],
    });

    coordinator = TestBed.inject(ChatSessionCoordinator);
    asideStore = TestBed.inject(AsideStore);
    graphStore = TestBed.inject(GraphStore);
  });

  it('loads previous main digests using oldestDigestCursor and updates hasMoreDigests', async () => {
    cognitiveMock.activeDigests.set({
      'd-10': {
        id: 'd-10',
        kind: 'main',
        title: 'Chapter 10',
        summary: 'Latest',
        isSticky: false,
        tags: [],
        summarizedEvents: [],
      },
    });

    chatApiMock.getDigests.mockResolvedValueOnce([
      {
        id: 'd-09',
        kind: 'main',
        title: 'Chapter 9',
        summary: 'Earlier',
        isSticky: false,
        tags: ['arch'],
        summarizedEvents: ['ev-1'],
      },
    ]);

    const result = await coordinator.loadPreviousDigests();
    expect(result).toHaveLength(1);
    expect(chatApiMock.getDigests).toHaveBeenCalledWith('space-1', 'chat-1', 'd-10', 10, 'main');
    expect(cognitiveMock.activeDigests()['d-09']?.title).toBe('Chapter 9');
    expect(cognitiveMock.hasMoreDigests()).toBe(false);
    expect(cognitiveMock.isLoadingMoreDigests()).toBe(false);
  });

  it('inserts a sparse island on jumpToDigest, hydrates AsideStore topology, and seals gaps via fillTimelineGap', async () => {
    const coord = { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' };
    const ts = Temporal.Instant.from('2026-10-23T12:00:00Z');

    graphStore.upsert([
      {
        id: 'ev-80',
        type: 'prompt',
        timestamp: ts,
        tombstoned: false,
        content: 'Recent prompt',
      },
    ]);
    graphStore.resetProjection(coord, ['ev-80'], true);

    cognitiveMock.activeDigests.set({
      'd-1': {
        id: 'd-1',
        kind: 'main',
        title: 'Early',
        summary: 'Summary',
        isSticky: false,
        tags: [],
        summarizedEvents: ['ev-10', 'ev-11'],
      },
    });

    const fetchedIsland: ChatItem[] = [
      { id: 'ev-10', type: 'prompt', timestamp: ts, tombstoned: false, content: 'Old Q' },
      {
        id: 'ev-11',
        type: 'branch_fork',
        timestamp: ts,
        tombstoned: false,
        content: 'Aside fork',
        forkedBranch: 'aside-0195',
        parentBranch: 'main',
        forkPoint: 'ev-10',
        kind: 'aside',
        label: 'Aside fork',
      },
    ];
    chatApiMock.getEventsByIds.mockResolvedValueOnce(fetchedIsland);

    expect(await coordinator.jumpToDigest('d-1')).toBe(true);
    expect(asideStore.threads().has('aside-0195')).toBe(true);
    expect(timelineMock.requestScrollToEvent).toHaveBeenCalledWith('ev-10', ['ev-10', 'ev-11']);

    const gapEntry = graphStore
      .getProjectionStreamEntries(coord)
      .find((e) => e.kind === 'timeline_gap');
    expect(gapEntry).toBeTruthy();

    if (gapEntry && gapEntry.kind === 'timeline_gap') {
      chatApiMock.getEventsWindow.mockResolvedValueOnce([
        {
          id: 'ev-40',
          type: 'prompt',
          timestamp: ts,
          tombstoned: false,
          content: 'Middle',
        },
      ]);

      await coordinator.fillTimelineGap(gapEntry);

      expect(chatApiMock.getEventsWindow).toHaveBeenCalledWith(
        'space-1',
        'chat-1',
        'ev-80',
        20,
        'ev-11'
      );
      expect(
        graphStore
          .getProjectionStreamEntries(coord)
          .some((e) => e.kind === 'timeline_gap')
      ).toBe(false);
    }
  });

  it('tombstones, detaches, pins, and batch-retags turns and digests via ChatApiService', async () => {
    const ts = Temporal.Instant.from('2026-10-23T12:00:00Z');
    graphStore.upsert([
      { id: 'ev-1', type: 'prompt', timestamp: ts, tombstoned: false, content: 'One', metadata: {} },
      { id: 'ev-2', type: 'prompt', timestamp: ts, tombstoned: false, content: 'Two', metadata: {} },
    ]);

    await coordinator.setTurnPin(['ev-1'], { pinContext: true });
    expect(cognitiveMock.setTurnUiPin).toHaveBeenCalledWith(['ev-1'], true);
    expect(graphStore.nodes().get('ev-1')?.metadata?.['pinned_context']).toBe('true');
    expect(graphStore.nodes().get('ev-1')?.metadata?.['pinned_ui']).toBe('true');
    expect(chatApiMock.pinEvent).toHaveBeenCalledWith('space-1', 'chat-1', 'ev-1', {
      pinUi: true,
      pinContext: true,
    });

    const updatedEv2: GraphEvent = {
      id: 'ev-2',
      type: 'prompt',
      timestamp: ts,
      tombstoned: false,
      tags: ['sinners', 'blues'],
      metadata: {},
      edges: {},
      content: 'Two',
    };
    chatApiMock.batchUpdateEventTags.mockResolvedValueOnce([updatedEv2]);
    const retagged = await coordinator.batchUpdateTurnTags({
      eventIds: [' ev-2 '],
      addTags: ['sinners', 'blues'],
      removeTags: ['noir'],
    });
    expect(chatApiMock.batchUpdateEventTags).toHaveBeenCalledWith('space-1', 'chat-1', {
      eventIds: ['ev-2'],
      addTags: ['sinners', 'blues'],
      removeTags: ['noir'],
    });
    expect(retagged).toHaveLength(1);
    expect(graphStore.nodes().get('ev-2')?.tags).toEqual(['sinners', 'blues']);

    await coordinator.tombstoneTurns(['ev-1']);
    expect(graphStore.nodes().get('ev-1')?.tombstoned).toBe(true);
    expect(chatApiMock.tombstoneEvent).toHaveBeenCalledWith('space-1', 'chat-1', 'ev-1');

    await coordinator.detachTurns(['ev-2'], 'Noise');
    expect(graphStore.nodes().get('ev-2')?.tombstoned).toBe(true);
    expect(chatApiMock.detachEvent).toHaveBeenCalledWith('space-1', 'chat-1', 'ev-2', 'Noise');

    cognitiveMock.activeDigests.set({
      'd-1': {
        id: 'd-1',
        kind: 'main',
        title: 'Digest 1',
        summary: 'Body',
        isSticky: false,
        tags: [],
        summarizedEvents: [],
      },
    });
    chatApiMock.patchDigest.mockResolvedValueOnce({
      id: 'd-1',
      kind: 'main',
      title: 'Digest 1',
      summary: 'Body',
      isSticky: true,
      tags: [],
      summarizedEvents: [],
    });

    await coordinator.setDigestPin('d-1', { pinContext: true });
    expect(cognitiveMock.toggleDigestUiPin).toHaveBeenCalledWith('d-1', true);
    expect(chatApiMock.patchDigest).toHaveBeenCalledWith('space-1', 'chat-1', 'd-1', {
      isSticky: true,
    });
    expect(cognitiveMock.activeDigests()['d-1']?.isSticky).toBe(true);

    chatApiMock.patchDigest.mockResolvedValueOnce({
      id: 'd-1',
      kind: 'main',
      title: 'Digest 1',
      summary: 'Body',
      isSticky: true,
      tags: ['film', 'sinners'],
      summarizedEvents: [],
    });
    const retaggedDigest = await coordinator.updateDigestTags('d-1', ['film', 'sinners'], true);
    expect(chatApiMock.patchDigest).toHaveBeenCalledWith('space-1', 'chat-1', 'd-1', {
      tags: ['film', 'sinners'],
      replaceTags: true,
    });
    expect(retaggedDigest?.tags).toEqual(['film', 'sinners']);
    expect(cognitiveMock.activeDigests()['d-1']?.tags).toEqual(['film', 'sinners']);
  });
});