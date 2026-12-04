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
  DigestTagsByEventMap,
  ThinkspaceStateService,
  TimelineStreamEntry,
  WorkbenchService,
  ChatItem,
  FlowState,
  UiSettingsService,
  FlowExecutionChatItem,
} from '@org/llm-state-chat';
import { computed, signal, Signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { AttentionFocus, DigestMeta } from '@org/llm-core-facade';

type StringSet = Set<string>;

interface MockTimelineStore {
  coreChat: WritableSignal<ChatItem[]>;
  timelineEntries: Signal<TimelineStreamEntry[]>;
  isLoadingHistory: WritableSignal<boolean>;
  scrollTargetRequest: WritableSignal<null>;
}

interface MockFlowStore {
  flowStates: WritableSignal<Map<string, FlowState>>;
  inspectFlow: Mock<(item: FlowExecutionChatItem) => void>;
  inspectedGraphId: WritableSignal<string | null>;
}

interface MockCognitiveStore {
  activeDigests: WritableSignal<Record<string, DigestMeta>>;
  digestChapters: Signal<DigestMeta[]>;
  expandedDigestIds: WritableSignal<StringSet>;
  loadingDigestIds: WritableSignal<StringSet>;
  pinnedDigestUiIds: WritableSignal<StringSet>;
  pinnedTurnUiIds: WritableSignal<StringSet>;
  eventInheritedTags: Signal<DigestTagsByEventMap>;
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
  let mockTimeline: MockTimelineStore;
  let mockFlow: MockFlowStore;
  let mockCognitive: MockCognitiveStore;
  let mockThinkspaceState: MockThinkspaceStateService;
  let mockWorkbench: MockWorkbenchService;
  let mockUiSettings: UiSettingsService;
  let customStreamSignal: WritableSignal<TimelineStreamEntry[] | null>;

  beforeEach(() => {
    globalThis.localStorage?.removeItem(TIMELINE_FONT_SCALE_STORAGE_KEY);

    const coreChatSig = signal<ChatItem[]>([]);
    customStreamSignal = signal<TimelineStreamEntry[] | null>(null);

    mockTimeline = {
      coreChat: coreChatSig,
      timelineEntries: computed(
        () =>
          customStreamSignal() ??
          coreChatSig().map((item) => ({ kind: 'item' as const, item }))
      ),
      isLoadingHistory: signal(false),
      scrollTargetRequest: signal(null),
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
    const inheritedTagsSig = computed(() => {
      const m: DigestTagsByEventMap = new Map();
      for (const d of digestChaptersSig()) {
        for (const evId of d.summarizedEvents || []) {
          const cur = m.get(evId) || [];
          m.set(evId, Array.from(new Set([...cur, ...(d.tags || [])])));
        }
      }
      return m;
    });

    mockCognitive = {
      activeDigests: activeDigestsSig,
      digestChapters: digestChaptersSig,
      expandedDigestIds: signal(new Set<string>()),
      loadingDigestIds: signal(new Set<string>()),
      pinnedDigestUiIds: signal(new Set<string>()),
      pinnedTurnUiIds: signal(new Set<string>()),
      eventInheritedTags: inheritedTagsSig,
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
        UiSettingsService,
        { provide: TimelineStore, useValue: mockTimeline },
        { provide: FlowStore, useValue: mockFlow },
        { provide: CognitiveStore, useValue: mockCognitive },
        { provide: ThinkspaceStateService, useValue: mockThinkspaceState },
        { provide: WorkbenchService, useValue: mockWorkbench },
      ],
    });

    facade = TestBed.inject(TimelineFacade);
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

  it('keeps pure chat turns in visibleFeed, enriches turns with inherited digest tags, and preserves (...) gap blocks in visibleEntries', () => {
    const timestamp = Temporal.Now.instant();
    const ev1 = { id: 'ev-1', type: 'prompt', content: 'Where were tablets found?', timestamp, tombstoned: false } as ChatItem;
    const ev2 = { id: 'ev-2', type: 'model', content: 'Tapikka and Sapinuwa.', timestamp, tombstoned: false } as ChatItem;
    const ev9 = { id: 'ev-9', type: 'prompt', content: 'Latest turn', timestamp, tombstoned: false } as ChatItem;

    mockCognitive.activeDigests.set({
      'd-1': {
        id: 'd-1',
        title: 'Provincial Archives',
        summary: 'Tapikka and Sapinuwa archives.',
        isSticky: false,
        tags: ['hittites', 'archives'],
        summarizedEvents: ['ev-1', 'ev-2'],
      },
      'd-2': {
        id: 'd-2',
        title: 'Kadesh Diplomacy',
        summary: 'Treaty of Kadesh.',
        isSticky: false,
        tags: ['diplomacy'],
        summarizedEvents: ['ev-5'],
      },
    });

    customStreamSignal.set([
      { kind: 'item', item: ev1 },
      { kind: 'item', item: ev2 },
      {
        kind: 'timeline_gap',
        id: 'gap:ev-2:ev-9',
        afterEventId: 'ev-2',
        beforeEventId: 'ev-9',
      },
      { kind: 'item', item: ev9 },
    ]);

    expect(facade.visibleEntries().map((b) => b.kind)).toEqual(['turn', 'gap', 'turn']);
    expect(facade.visibleFeed()[0].tags).toEqual(['hittites', 'archives']);

    // Follow HUD groups HUD-relevant chapters ahead of other chapters without re-sorting on hover
    mockCognitive.activeFocus.set({
      primaryFocus: ['diplomacy'],
      relatedContext: [],
      dormantLenses: [],
    });
    mockUiSettings.tocFollowHud.set(true);
    facade.setHoveredTag('archives');

    expect(facade.hudRelevantTocEntries().map((e) => e.digest.id)).toEqual(['d-2']);
    expect(facade.otherTocEntries().map((e) => e.digest.id)).toEqual(['d-1']);
    expect(facade.otherTocEntries()[0].hoverMatch).toBe(true);

    // Turning Follow HUD off restores pure chronological list
    facade.toggleTocFollowHud();
    expect(facade.hudRelevantTocEntries().map((e) => e.digest.id)).toEqual(['d-1', 'd-2']);
    expect(facade.otherTocEntries()).toEqual([]);
  });

  it('should apply visual tag filtering correctly', () => {
    const timestamp = Temporal.Now.instant();
    mockTimeline.coreChat.set([
      { id: '1', type: 'prompt', content: 'auth logic', timestamp } as ChatItem,
      { id: '2', type: 'model', content: 'auth reply', tags: ['auth'], timestamp } as ChatItem,
      { id: '3', type: 'prompt', content: 'db logic', timestamp } as ChatItem,
      { id: '4', type: 'model', content: 'db reply', tags: ['database'], timestamp } as ChatItem,
    ]);

    mockUiSettings.tagFilterMode.set('visual');
    facade.toggleTagFilter('auth');

    const feed = facade.visibleFeed();
    expect(feed.length).toBe(1);
    expect(feed[0].tags).toContain('auth');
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

  it('detects an unanswered tail user prompt after chat reload and clears once answered', () => {
    const timestamp = Temporal.Now.instant();
    mockTimeline.coreChat.set([
      { id: 'p-1', type: 'prompt', content: 'Earlier question', timestamp } as ChatItem,
      { id: 'm-1', type: 'model', content: 'Earlier answer', timestamp } as ChatItem,
      { id: 'p-tail', type: 'prompt', content: 'Output Song of Release tales', timestamp } as ChatItem,
    ]);

    expect(facade.unansweredTailPromptId()).toBe('p-tail');
    expect(facade.isPromptUnanswered('p-tail')).toBe(true);
    expect(facade.isPromptUnanswered('p-1')).toBe(false);

    mockTimeline.coreChat.update((items) => [
      ...items,
      { id: 'm-tail', type: 'model', content: 'Here are the tales...', timestamp } as ChatItem,
    ]);
    expect(facade.unansweredTailPromptId()).toBeNull();
  });
});