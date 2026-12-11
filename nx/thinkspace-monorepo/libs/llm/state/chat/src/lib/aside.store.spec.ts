import { TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { ChatItem } from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { AsideStore } from './aside.store';
import { GraphStore } from './graph.store';
import { UiSettingsService } from './ui-settings.service';

describe('AsideStore', () => {
  let store: AsideStore;
  let graph: GraphStore;
  let uiSettings: UiSettingsService;

  const mockTime = (iso: string) => ({ toString: () => iso } as unknown as Temporal.Instant);

  beforeEach(() => {
    try {
      localStorage.removeItem('thinkspace.asideHintDismissed');
    } catch {
      // Ignore in non-storage environments.
    }

    TestBed.configureTestingModule({
      providers: [
        AsideStore,
        GraphStore,
        UiSettingsService,
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('golang'),
            activeChatId: signal('chat-1'),
          },
        },
      ],
    });

    store = TestBed.inject(AsideStore);
    graph = TestBed.inject(GraphStore);
    uiSettings = TestBed.inject(UiSettingsService);
  });

  it('tracks Aside branch lifecycle, isolates post-fork asideChatItems, exposes protectedProjectionKeys, and dismisses onboarding hint', () => {
    expect(store.hasActiveAside()).toBe(false);
    expect(store.protectedProjectionKeys().size).toBe(0);

    const items: ChatItem[] = [
      {
        id: 'ev-1',
        type: 'prompt',
        content: 'Inherited prompt',
        timestamp: mockTime('2026-10-23T12:00:00Z'),
        tombstoned: false,
      },
      {
        id: 'ev-2',
        type: 'model',
        content: 'Fork point reply',
        timestamp: mockTime('2026-10-23T12:00:05Z'),
        tombstoned: false,
      },
      {
        id: 'aside-p1',
        type: 'prompt',
        content: 'Side question',
        timestamp: mockTime('2026-10-23T12:01:00Z'),
        tombstoned: false,
      },
      {
        id: 'aside-m1',
        type: 'model',
        content: 'Fast aside answer',
        timestamp: mockTime('2026-10-23T12:01:03Z'),
        tombstoned: false,
      },
    ];
    graph.upsert(items);
    graph.resetProjection(
      { spaceId: 'golang', chatId: 'chat-1', projectionId: 'aside-0195' },
      items.map((it) => it.id),
      false
    );

    store.onAsideStarted('aside-0195', 'ev-2');

    expect(store.hasActiveAside()).toBe(true);
    expect(store.isDrawerOpen()).toBe(true);
    expect(uiSettings.asideHintDismissed()).toBe(true);
    expect(store.protectedProjectionKeys().has('golang:chat-1:aside-0195')).toBe(true);
    expect(store.forkAnchorItem()?.id).toBe('ev-2');
    expect(store.fullTimeline().map((it) => it.id)).toEqual([
      'ev-1',
      'ev-2',
      'aside-p1',
      'aside-m1',
    ]);
    expect(store.asideChatItems().map((it) => it.id)).toEqual(['aside-p1', 'aside-m1']);

    store.completeRejoin();
    expect(store.hasActiveAside()).toBe(false);
    expect(store.isDrawerOpen()).toBe(false);
    expect(store.protectedProjectionKeys().size).toBe(0);
  });

  it('reactively syncs selectedRejoinMode with uiSettings.defaultAsideRejoinMode while allowing per-session overrides', () => {
    expect(store.selectedRejoinMode()).toBe('splice');

    uiSettings.defaultAsideRejoinMode.set('aside_digest');
    expect(store.selectedRejoinMode()).toBe('aside_digest');

    store.selectedRejoinMode.set('main_digest');
    expect(store.selectedRejoinMode()).toBe('main_digest');

    store.clearSession();
    expect(store.selectedRejoinMode()).toBe('aside_digest');
  });
});