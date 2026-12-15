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

  it('excludes aside digests from TOC, omits unstable chapter numbers while hasMoreDigests is true, and numbers chapters once full horizon is loaded', () => {
    const partialEntries = buildTocDigestEntries({
      chapters: [
        {
          id: 'd-10',
          kind: 'main',
          title: 'Latest Horizon Digest',
          summary: 'Tapikka',
          isSticky: false,
          tags: ['hittites', 'archives'],
          summarizedEvents: ['ev-10', 'ev-11'],
        },
        {
          id: 'd-aside',
          kind: 'aside',
          title: 'Aside Tangent',
          summary: 'Should not appear in TOC',
          isSticky: false,
          tags: ['aside'],
          summarizedEvents: ['aside-1'],
        },
      ],
      expandedIds: new Set(['d-10']),
      loadingIds: new Set(),
      pinnedUiIds: new Set(),
      hudTags: new Set(),
      hoveredTag: 'archives',
      hasMoreDigests: true,
    });

    expect(partialEntries).toHaveLength(1);
    expect(partialEntries[0].chapterNumber).toBeNull();
    expect(partialEntries[0].hoverMatch).toBe(true);

    const completeEntries = buildTocDigestEntries({
      chapters: [
        {
          id: 'd-1',
          kind: 'main',
          title: 'Provincial Archives',
          summary: 'Tapikka',
          isSticky: false,
          tags: ['hittites', 'archives'],
          summarizedEvents: ['ev-1', 'ev-2'],
        },
        {
          id: 'd-note',
          kind: 'main',
          title: 'Sticky Rule',
          summary: 'Unnumbered sticky note',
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
      hasMoreDigests: false,
    });

    expect(completeEntries).toHaveLength(2);
    expect(completeEntries[0].chapterNumber).toBe(1);
    expect(completeEntries[0].expanded).toBe(true);
    expect(completeEntries[0].matchesHud).toBe(false);
    expect(completeEntries[1].chapterNumber).toBeNull();
    expect(completeEntries[1].pinnedContext).toBe(true);
    expect(completeEntries[1].pinnedUI).toBe(true);
    expect(completeEntries[1].matchesHud).toBe(true);
  });
});