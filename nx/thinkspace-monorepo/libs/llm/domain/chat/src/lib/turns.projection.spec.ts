import { describe, it, expect } from 'vitest';
import { ChatItem } from './models';
import {
  buildTocDigestEntries,
  bundleSegmentItemsIntoTurns,
  resolveTurnTailNodeId,
  turnContainsEventId,
} from './turns.projection';

describe('turns.projection', () => {
  it('bundles flat items into turns, skips branch_fork topology markers without splitting in-flight turns, attaches child file_deltas, and aggregates pins', () => {
    const ts = Temporal.Now.instant();
    const items: ChatItem[] = [
      { id: 'p-1', type: 'prompt', content: 'Hello', timestamp: ts, tombstoned: false },
      {
        id: 'bf-1',
        type: 'branch_fork',
        content: 'Aside forked',
        forkedBranch: 'aside-0195',
        parentBranch: 'main',
        forkPoint: '',
        kind: 'aside',
        label: 'Aside forked',
        timestamp: ts,
        tombstoned: false,
      },
      {
        id: 'm-1',
        type: 'model',
        content: 'Hi',
        tags: ['greeting'],
        metadata: { pinned_context: 'true' },
        timestamp: ts,
        tombstoned: false,
      },
      {
        id: 'fd-1',
        type: 'file_delta',
        content: 'Added main.go',
        path: 'src/main.go',
        previewSnippet: '+package main',
        fileRef: 'ref-1',
        parentId: 'm-1',
        timestamp: ts,
        tombstoned: false,
      },
      { id: 'p-2', type: 'prompt', content: 'Next', timestamp: ts, tombstoned: false },
    ];

    const inherited = new Map<string, string[]>([['p-1', ['session']]]);
    const turns = bundleSegmentItemsIntoTurns(items, inherited, new Set());

    expect(turns).toHaveLength(2);
    expect(turns[0].leader.id).toBe('p-1');
    expect(turns[0].blocks).toHaveLength(1);
    expect(turns[0].blocks[0].id).toBe('m-1');
    expect(turns[0].tags).toEqual(['session', 'greeting']);
    expect(turns[0].pinnedContext).toBe(true);
    expect(turns[0].pinnedUI).toBe(true);
    expect(turnContainsEventId(turns[0], 'm-1')).toBe(true);
    expect(resolveTurnTailNodeId(turns[0])).toBe('m-1');
    expect(resolveTurnTailNodeId(turns[1])).toBe('p-2');
  });

  it('builds numbered TOC entries with HUD and hover tag matching', () => {
    const entries = buildTocDigestEntries({
      chapters: [
        {
          id: 'd-1',
          title: 'Provincial Archives',
          summary: 'Tapikka',
          isSticky: false,
          tags: ['hittites', 'archives'],
          summarizedEvents: ['ev-1', 'ev-2'],
        },
        {
          id: 'd-aside',
          title: 'Off-record note',
          summary: 'Unnumbered',
          isSticky: true,
          tags: ['diplomacy'],
          summarizedEvents: [],
        },
      ],
      expandedIds: new Set(['d-1']),
      loadingIds: new Set(),
      pinnedUiIds: new Set(),
      hudTags: new Set(['diplomacy']),
      hoveredTag: 'archives',
    });

    expect(entries).toHaveLength(2);
    expect(entries[0].chapterNumber).toBe(1);
    expect(entries[0].expanded).toBe(true);
    expect(entries[0].hoverMatch).toBe(true);
    expect(entries[0].matchesHud).toBe(false);
    expect(entries[1].chapterNumber).toBeNull();
    expect(entries[1].pinnedContext).toBe(true);
    expect(entries[1].pinnedUI).toBe(true);
    expect(entries[1].matchesHud).toBe(true);
  });
});