import { TestBed } from '@angular/core/testing';
import { signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { ChatItem } from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { TimelineStore } from './timeline.store';
import { GraphStore } from './graph.store';
import { UiSettingsService } from './ui-settings.service';

describe('TimelineStore', () => {
  let store: TimelineStore;
  let graph: GraphStore;

  let workspaceMock: {
    activeSpaceId: WritableSignal<string>;
    activeChatId: WritableSignal<string>;
  };

  const mockTime = (timeStr: string) =>
    ({ toString: () => timeStr } as unknown as Temporal.Instant);

  beforeEach(() => {
    workspaceMock = {
      activeSpaceId: signal('space-1'),
      activeChatId: signal('chat-1'),
    };

    TestBed.configureTestingModule({
      providers: [
        TimelineStore,
        GraphStore,
        UiSettingsService,
        { provide: ThinkspaceStateService, useValue: workspaceMock },
      ],
    });
    store = TestBed.inject(TimelineStore);
    graph = TestBed.inject(GraphStore);
  });

  it('projects nodes via pointer lookup and surfaces sparse gap entries in timelineEntries', () => {
    store.activeProjectionId.set('main');

    graph.upsert([
      {
        id: '01',
        type: 'prompt',
        content: 'A',
        timestamp: mockTime('2026-10-23T10:00:00Z'),
        tombstoned: false,
      } as ChatItem,
      {
        id: '02',
        type: 'prompt',
        content: 'B',
        timestamp: mockTime('2026-10-23T11:00:00Z'),
        tombstoned: false,
      } as ChatItem,
      {
        id: '09',
        type: 'prompt',
        content: 'C',
        timestamp: mockTime('2026-10-23T12:00:00Z'),
        tombstoned: false,
      } as ChatItem,
    ]);

    const coord = { spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' };
    graph.resetProjection(coord, ['09'], true);
    graph.upsertIslandSegment(coord, ['01', '02'], false);

    const projected = store.coreChat();
    expect(projected.map((n) => n.id)).toEqual(['01', '02', '09']);

    const entries = store.timelineEntries();
    expect(entries.map((e) => (e.kind === 'item' ? e.item.id : e.kind))).toEqual([
      '01',
      '02',
      'timeline_gap',
      '09',
    ]);
  });

  it('filters out tombstoned nodes and nodes compacted by a branch_join (main_digest / aside_digest)', () => {
    store.activeProjectionId.set('main');

    graph.upsert([
      {
        id: '1',
        type: 'prompt',
        content: 'Catalyst',
        timestamp: mockTime('2026-10-23T10:00:00Z'),
        tombstoned: false,
      },
      {
        id: '2',
        type: 'prompt',
        content: 'Tombstoned',
        timestamp: mockTime('2026-10-23T11:00:00Z'),
        tombstoned: true,
      },
      {
        id: '3',
        type: 'model',
        content: 'Long superseded deep output',
        timestamp: mockTime('2026-10-23T11:30:00Z'),
        tombstoned: false,
      },
      {
        id: '4',
        type: 'branch_join',
        content: 'Primary deep output distilled into digest · Aside thread spliced',
        joinedBranch: 'aside-0195',
        forkPoint: '1',
        tipNodeId: 'aside-tip',
        mode: 'main_digest',
        digestId: 'd-1',
        compactedNodeIds: ['3'],
        timestamp: mockTime('2026-10-23T12:00:00Z'),
        tombstoned: false,
      },
    ]);

    graph.resetProjection({ spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' }, [
      '1',
      '2',
      '3',
      '4',
    ]);

    expect(store.coreChat().map((n) => n.id)).toEqual(['1', '4']);
    expect(store.timelineEntries().map((e) => (e.kind === 'item' ? e.item.id : e.kind))).toEqual([
      '1',
      '4',
    ]);
    expect(store.isActiveView({ spaceId: 'space-1', chatId: 'chat-1', projectionId: 'main' })).toBe(
      true
    );
    expect(store.isActiveView({ spaceId: 'space-2', chatId: 'chat-1', projectionId: 'main' })).toBe(
      false
    );
  });
});