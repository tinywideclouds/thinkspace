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
    expect(store.threads().get('aside-0195')?.lifecycle).toBe('open');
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

    store.completeRejoin({ asideBranch: 'aside-0195', mode: 'aside_digest', joinNodeId: 'j-1' });
    expect(store.threads().get('aside-0195')?.lifecycle).toBe('sealed');
    expect(store.hasActiveAside()).toBe(false);
    expect(store.isDrawerOpen()).toBe(false);
    expect(store.protectedProjectionKeys().size).toBe(0);
  });

  it('restores only graph-persisted aside_status=open asides on reload, keeps parked ignored tail asides folded, and keeps rejoined asides sealed read-only', () => {
    const ts = mockTime('2026-10-23T12:00:00Z');
    const historyWithFoldedTailAside: ChatItem[] = [
      { id: 'p-1', type: 'prompt', content: 'Turn 1', timestamp: ts, tombstoned: false },
      { id: 'm-1', type: 'model', content: 'Reply 1', timestamp: ts, tombstoned: false },
      {
        id: 'bf-open',
        type: 'branch_fork',
        content: 'Open aside',
        forkedBranch: 'aside-open',
        parentBranch: 'main',
        forkPoint: 'm-1',
        kind: 'aside',
        label: 'Open aside',
        metadata: { aside_status: 'open' },
        timestamp: ts,
        tombstoned: false,
      },
      {
        id: 'bj-rejoined',
        type: 'branch_join',
        content: 'Distilled note',
        joinedBranch: 'aside-rejoined',
        forkPoint: 'm-1',
        tipNodeId: 'tip-1',
        mode: 'aside_digest',
        digestId: 'd-1',
        compactedNodeIds: [],
        timestamp: ts,
        tombstoned: false,
      },
      { id: 'p-2', type: 'prompt', content: 'Turn 2', timestamp: ts, tombstoned: false },
      { id: 'm-2', type: 'model', content: 'Reply 2', timestamp: ts, tombstoned: false },
      {
        id: 'bf-parked-tail',
        type: 'branch_fork',
        content: 'Folded tail aside',
        forkedBranch: 'aside-parked-tail',
        parentBranch: 'main',
        forkPoint: 'm-2',
        kind: 'aside',
        label: 'Folded tail aside',
        metadata: { aside_status: 'ignored' },
        timestamp: ts,
        tombstoned: false,
      },
    ];

    const restoredOpen = store.hydrateTopologyEvents(historyWithFoldedTailAside, {
      restoreOpenAside: true,
    });
    expect(restoredOpen).toBe('aside-open');
    expect(store.threads().get('aside-parked-tail')?.lifecycle).toBe('ignored');
    expect(store.threads().get('aside-rejoined')?.lifecycle).toBe('sealed');

    // Expanding a sealed rejoined aside opens read-only view WITHOUT activating /aside composer mode
    expect(store.toggleTrackView('aside-rejoined', undefined, true)).toBe(true);
    expect(store.expandedAsideBranch()).toBe('aside-rejoined');
    expect(store.activeAsideBranch()).toBeNull();
    expect(store.isDrawerOpen()).toBe(false);

    // Expanding a parked ('ignored') aside activates composer mode so the user can continue chatting on it
    expect(store.toggleTrackView('aside-parked-tail', undefined, true)).toBe(true);
    expect(store.expandedAsideBranch()).toBe('aside-parked-tail');
    expect(store.activeAsideBranch()).toBe('aside-parked-tail');
    expect(store.isDrawerOpen()).toBe(true);

    // Parking an already-'ignored' aside closes locally with wasOpen=false, whereas parking an 'open' aside returns wasOpen=true
    expect(store.parkAsideLocally('aside-parked-tail')).toEqual({
      branchToPark: 'aside-parked-tail',
      wasOpen: false,
    });
    expect(store.parkAsideLocally('aside-open')).toEqual({
      branchToPark: 'aside-open',
      wasOpen: true,
    });
    expect(store.threads().get('aside-open')?.lifecycle).toBe('ignored');
  });

  it('tracks loadingSubGraphBranches and hydratedSubGraphBranches cleanly', () => {
    expect(store.isBranchSubGraphLoading('aside-0195')).toBe(false);
    expect(store.isBranchSubGraphHydrated('aside-0195')).toBe(false);

    store.markSubGraphLoading('aside-0195');
    expect(store.isBranchSubGraphLoading('aside-0195')).toBe(true);

    store.markSubGraphLoaded('aside-0195');
    expect(store.isBranchSubGraphLoading('aside-0195')).toBe(false);
    expect(store.isBranchSubGraphHydrated('aside-0195')).toBe(true);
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