import { TestBed } from '@angular/core/testing';
import { GraphStore } from './graph.store';
import { ChatItem } from './chat.models';
import { ProjectionCoordinate } from '@org/llm-core-facade';
import { describe, beforeEach, it, expect } from 'vitest';

describe('GraphStore', () => {
  let store: GraphStore;

  const mockTimestamp = { toString: () => '2026-10-23T12:00:00Z' } as unknown as Temporal.Instant;
  const makePrompt = (id: string, metadata: Record<string, string> = {}): ChatItem => ({
    id,
    type: 'prompt',
    content: `Msg ${id}`,
    timestamp: mockTimestamp,
    tombstoned: false,
    metadata,
  });

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [GraphStore],
    });
    store = TestBed.inject(GraphStore);
  });

  it('initializes with empty maps and upserts nodes', () => {
    expect(store.nodes().size).toBe(0);
    expect(store.projections().size).toBe(0);

    const nodeA = makePrompt('01');
    const nodeB = makePrompt('02');
    store.upsert([nodeA, nodeB]);

    expect(store.nodes().size).toBe(2);
    expect(store.nodes().get('01')).toEqual(nodeA);
  });

  it('manages sparse island segments, emits timeline_gap dividers, and fuses islands when gap is sealed', () => {
    const coord: ProjectionCoordinate = { spaceId: 's1', chatId: 'c1', projectionId: 'main' };
    const items = ['01', '02', '05', '06', '03', '04'].map((id) => makePrompt(id));
    store.upsert(items);

    // Initial tail load [05, 06] with earlier history available
    store.resetProjection(coord, ['05', '06'], true);
    // TOC jump inserts sparse island [01, 02]
    store.upsertIslandSegment(coord, ['01', '02'], false);

    const streamWithGap = store.getProjectionStreamEntries(coord);
    expect(streamWithGap.map((e) => (e.kind === 'item' ? e.item.id : e.kind))).toEqual([
      '01',
      '02',
      'timeline_gap',
      '05',
      '06',
    ]);

    // Filling the gap [03, 04] with sealed=true fuses both islands and removes the gap divider
    store.resolveGapBefore(coord, '05', ['03', '04'], true);
    const sealedStream = store.getProjectionStreamEntries(coord);
    expect(sealedStream.map((e) => (e.kind === 'item' ? e.item.id : e.kind))).toEqual([
      '01',
      '02',
      '03',
      '04',
      '05',
      '06',
    ]);
  });

  it('enforces 2-layer hysteresis eviction while protecting pinned UI/Context turns and GCing unreferenced nodes', () => {
    const coord: ProjectionCoordinate = { spaceId: 's1', chatId: 'c1', projectionId: 'main' };
    const allIds = Array.from({ length: 20 }, (_, i) => `n-${String(i + 1).padStart(2, '0')}`);
    const nodes = allIds.map((id) =>
      makePrompt(id, id === 'n-03' ? { pinned_context: 'true' } : {})
    );
    store.upsert(nodes);
    store.resetProjection(coord, allIds, false);

    // Within resident (10) + buffer (10) = 20 -> does NOT evict
    expect(
      store.evictDistantBlocks({
        coordinate: coord,
        anchorEventId: 'n-20',
        residentBlocks: 10,
        bufferBlocks: 10,
      })
    ).toBe(false);

    // Exceeds resident (8) + buffer (4) = 12 when anchored at bottom ('n-20') -> evicts old blocks except pinned 'n-03'
    expect(
      store.evictDistantBlocks({
        coordinate: coord,
        anchorEventId: 'n-20',
        residentBlocks: 8,
        bufferBlocks: 4,
        pinnedUiIds: new Set(['n-01']),
      })
    ).toBe(true);

    const remainingIds = store.projections().get('s1:c1:main') || [];
    expect(remainingIds).toContain('n-01'); // Protected by pinnedUiIds
    expect(remainingIds).toContain('n-03'); // Protected by metadata.pinned_context
    expect(remainingIds).toContain('n-20'); // Protected by active resident window
    expect(remainingIds).not.toContain('n-06'); // Evicted from DOM
    expect(store.nodes().has('n-06')).toBe(false); // Evicted from JS heap
  });
});