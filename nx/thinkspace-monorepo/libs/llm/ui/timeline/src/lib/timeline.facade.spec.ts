import { TestBed } from '@angular/core/testing';
import {
  TimelineFacade,
  TIMELINE_FONT_SCALE_STORAGE_KEY,
  DEFAULT_TIMELINE_FONT_SCALE,
  MIN_TIMELINE_FONT_SCALE,
  MAX_TIMELINE_FONT_SCALE,
} from './timeline.facade';
import {
  TimelineStore,
  FlowStore,
  CognitiveStore,
  GraphStore,
  ThinkspaceStateService,
  WorkbenchService,
  ChatItem,
  FlowState,
  UiSettingsService,
  FlowExecutionChatItem,
} from '@org/llm-state-chat';
import { computed, signal, Signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { AttentionFocus, DigestMeta } from '@org/llm-core-facade';

interface MockTimelineStore {
  coreChat: WritableSignal<ChatItem[]>;
  isLoadingHistory: WritableSignal<boolean>;
}

interface MockFlowStore {
  flowStates: WritableSignal<Map<string, FlowState>>;
  inspectFlow: Mock<(item: FlowExecutionChatItem) => void>;
  inspectedGraphId: WritableSignal<string | null>;
}

interface MockCognitiveStore {
  activeDigests: WritableSignal<Record<string, DigestMeta>>;
  digestChapters: Signal<DigestMeta[]>;
  expandedDigestIds: WritableSignal<Set<string>>;
  loadingDigestIds: WritableSignal<Set<string>>;
  summarizedEventToDigestMap: Signal<Map<string, string>>;
  activeFocus: WritableSignal<AttentionFocus | null>;
}

interface MockThinkspaceStateService {
  activeSpaceId: WritableSignal<string | null>;
  activeChatId: WritableSignal<string | null>;
}

interface MockWorkbenchService {
  selectFile: Mock<(path: string, ref?: string) => Promise<string>>;
}

describe('TimelineFacade', () => {
  let facade: TimelineFacade;
  let graphStore: GraphStore;
  let mockTimeline: MockTimelineStore;
  let mockFlow: MockFlowStore;
  let mockCognitive: MockCognitiveStore;
  let mockThinkspaceState: MockThinkspaceStateService;
  let mockWorkbench: MockWorkbenchService;
  let mockUiSettings: UiSettingsService;

  beforeEach(() => {
    globalThis.localStorage?.removeItem(TIMELINE_FONT_SCALE_STORAGE_KEY);

    mockTimeline = {
      coreChat: signal([]),
      isLoadingHistory: signal(false),
    };

    mockFlow = {
      flowStates: signal(new Map()),
      inspectFlow: vi.fn(),
      inspectedGraphId: signal(null),
    };

    const activeDigestsSig = signal<Record<string, DigestMeta>>({});
    const digestChaptersSig = computed(() =>
      Object.values(activeDigestsSig()).sort((a, b) => a.id.localeCompare(b.id))
    );
    const summarizedMapSig = computed(() => {
      const m = new Map<string, string>();
      for (const d of digestChaptersSig()) {
        for (const evId of d.summarizedEvents || []) {
          m.set(evId, d.id);
        }
      }
      return m;
    });

    mockCognitive = {
      activeDigests: activeDigestsSig,
      digestChapters: digestChaptersSig,
      expandedDigestIds: signal(new Set<string>()),
      loadingDigestIds: signal(new Set<string>()),
      summarizedEventToDigestMap: summarizedMapSig,
      activeFocus: signal(null),
    };

    mockThinkspaceState = {
      activeSpaceId: signal('golang'),
      activeChatId: signal('chat-1'),
    };

    mockWorkbench = {
      selectFile: vi.fn().mockResolvedValue('Mock file content'),
    };

    TestBed.configureTestingModule({
      providers: [
        TimelineFacade,
        GraphStore,
        UiSettingsService,
        { provide: TimelineStore, useValue: mockTimeline },
        { provide: FlowStore, useValue: mockFlow },
        { provide: CognitiveStore, useValue: mockCognitive },
        { provide: ThinkspaceStateService, useValue: mockThinkspaceState },
        { provide: WorkbenchService, useValue: mockWorkbench },
      ],
    });

    facade = TestBed.inject(TimelineFacade);
    graphStore = TestBed.inject(GraphStore);
    mockUiSettings = TestBed.inject(UiSettingsService);
  });

  it('should bundle flat arrays into Turn objects', () => {
    const timestamp = Temporal.Now.instant();
    mockTimeline.coreChat.set([
      { id: '1', type: 'prompt', content: 'hello', timestamp } as ChatItem,
      { id: '2', type: 'model', content: 'hi', tags: ['greeting'], timestamp } as ChatItem,
      { id: '3', type: 'prompt', content: 'next', timestamp } as ChatItem,
    ]);

    const feed = facade.visibleFeed();
    expect(feed.length).toBe(2);
    expect(feed[0].leader.id).toBe('1');
    expect(feed[0].blocks[0].id).toBe('2');
    expect(feed[0].tags).toContain('greeting');
    expect(feed[1].leader.id).toBe('3');
  });

  it('collapses digested events out of visibleFeed and projects hydrated turns inside expanded visibleDigestChapters', () => {
    const timestamp = Temporal.Now.instant();
    const ev1 = { id: 'ev-1', type: 'prompt', content: 'Intro to Hittites', timestamp, tombstoned: false } as ChatItem;
    const ev2 = { id: 'ev-2', type: 'model', content: 'Bronze Age Anatolia', timestamp, tombstoned: false } as ChatItem;
    const ev3 = { id: 'ev-3', type: 'prompt', content: 'Recent labyrinth question', timestamp, tombstoned: false } as ChatItem;

    graphStore.upsert([ev1, ev2, ev3]);
    mockTimeline.coreChat.set([ev1, ev2, ev3]);
    mockCognitive.activeDigests.set({
      'd-1': {
        id: 'd-1',
        summary: 'Hittite introduction chapter',
        isSticky: false,
        tags: ['hittites', 'bronze-age'],
        summarizedEvents: ['ev-1', 'ev-2'],
      },
    });

    // Digested turns are collapsed out of visibleFeed while recent working-memory turns remain
    expect(facade.visibleFeed().map((t) => t.id)).toEqual(['ev-3']);
    expect(facade.visibleDigestChapters()).toHaveLength(1);
    expect(facade.visibleDigestChapters()[0].chapterNumber).toBe(1);
    expect(facade.visibleDigestChapters()[0].turns).toEqual([]);

    // Expanding chapter d-1 projects ev-1 + ev-2 as a structured Turn inside the chapter
    mockCognitive.expandedDigestIds.set(new Set(['d-1']));
    expect(facade.visibleDigestChapters()[0].expanded).toBe(true);
    expect(facade.visibleDigestChapters()[0].turns).toHaveLength(1);
    expect(facade.visibleDigestChapters()[0].turns[0].leader.id).toBe('ev-1');
    expect(facade.visibleDigestChapters()[0].turns[0].blocks[0].id).toBe('ev-2');
  });

  it('should apply visual tag filtering across both visibleDigestChapters and visibleFeed', () => {
    const timestamp = Temporal.Now.instant();
    mockTimeline.coreChat.set([
      { id: '1', type: 'prompt', content: 'auth logic', timestamp } as ChatItem,
      { id: '2', type: 'model', content: 'auth reply', tags: ['auth'], timestamp } as ChatItem,
      { id: '3', type: 'prompt', content: 'db logic', timestamp } as ChatItem,
      { id: '4', type: 'model', content: 'db reply', tags: ['database'], timestamp } as ChatItem,
    ]);
    mockCognitive.activeDigests.set({
      'd-arch': {
        id: 'd-arch',
        summary: 'Archives digest',
        isSticky: false,
        tags: ['archives'],
        summarizedEvents: ['old-1'],
      },
      'd-auth': {
        id: 'd-auth',
        summary: 'Auth digest',
        isSticky: false,
        tags: ['auth'],
        summarizedEvents: ['old-2'],
      },
    });

    mockUiSettings.tagFilterMode.set('visual');
    facade.toggleTagFilter('auth');

    const feed = facade.visibleFeed();
    expect(feed.length).toBe(1);
    expect(feed[0].tags).toContain('auth');
    expect(facade.visibleDigestChapters().map((c) => c.digest.id)).toEqual(['d-auth']);
  });

  it('should dispatch focus when toggling a tag in context mode', () => {
    mockUiSettings.tagFilterMode.set('context');
    facade.toggleTagFilter('architecture');

    expect(mockCognitive.activeFocus()?.primaryFocus).toContain('architecture');
  });

  it('should clear selected turn IDs when exiting edit mode', () => {
    facade.toggleEditMode();
    facade.toggleTurnSelection('turn-1');
    expect(facade.selectedTurnIds().size).toBe(1);

    facade.toggleEditMode();
    expect(facade.selectedTurnIds().size).toBe(0);
  });

  it('should set inspectedGraphId on viewGraph', () => {
    facade.viewGraph('flow-xyz');
    expect(mockFlow.inspectedGraphId()).toBe('flow-xyz');
  });

  it('should delegate getFileContent to WorkbenchService.selectFile', async () => {
    const content = await facade.getFileContent('src/main.go', 'ref-123.go');
    expect(content).toBe('Mock file content');
    expect(mockWorkbench.selectFile).toHaveBeenCalledWith('src/main.go', 'ref-123.go');
  });

  it('should increase, decrease, clamp, persist, and reset fontScale', () => {
    expect(facade.fontScale()).toBe(DEFAULT_TIMELINE_FONT_SCALE);

    facade.increaseFontScale();
    expect(facade.fontScale()).toBe(110);
    expect(globalThis.localStorage?.getItem(TIMELINE_FONT_SCALE_STORAGE_KEY)).toBe('110');

    for (let i = 0; i < 10; i++) {
      facade.increaseFontScale();
    }
    expect(facade.fontScale()).toBe(MAX_TIMELINE_FONT_SCALE);

    for (let i = 0; i < 15; i++) {
      facade.decreaseFontScale();
    }
    expect(facade.fontScale()).toBe(MIN_TIMELINE_FONT_SCALE);

    facade.resetFontScale();
    expect(facade.fontScale()).toBe(DEFAULT_TIMELINE_FONT_SCALE);
    expect(globalThis.localStorage?.getItem(TIMELINE_FONT_SCALE_STORAGE_KEY)).toBe('100');
  });
});