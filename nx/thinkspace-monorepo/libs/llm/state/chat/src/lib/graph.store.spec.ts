import { TestBed } from '@angular/core/testing';
import { describe, beforeEach, it, expect } from 'vitest';
import {
  ChatItem,
  FlowExecutionChatItem,
  ProjectionCoordinate,
} from '@org/llm-domain-chat';
import { GraphStore } from './graph.store';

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

  it('initializes with empty maps, upserts nodes, and indexes flow_execution nodes in O(1)', () => {
    expect(store.nodes().size).toBe(0);
    expect(store.projections().size).toBe(0);

    const nodeA = makePrompt('01');
    const flowNode: FlowExecutionChatItem = {
      id: 'flow-node-1',
      type: 'flow_execution',
      content: 'Running',
      flowId: 'flow-77',
      taskId: 't-1',
      task: 'Refactor',
      status: 'RUNNING',
      error: '',
      agents: [],
      timestamp: mockTimestamp,
      tombstoned: false,
    };
    store.upsert([nodeA, flowNode]);

    expect(store.nodes().size).toBe(2);
    expect(store.nodes().get('01')).toEqual(nodeA);
    expect(store.getFlowNode('flow-77')).toEqual(flowNode);

    store.clear();
    expect(store.getFlowNode('flow-77')).toBeNull();
  });

  it('manages sparse island segments, emits timeline_gap dividers, and fuses islands when gap is sealed', () => {
    const coord: ProjectionCoordinate = { spaceId: 's1', chatId: 'c1', projectionId: 'main' };
    const items = ['01', '02', '05', '06', '03', '04'].map((id) => makePrompt(id));
    store.upsert(items);

    store.resetProjection(coord, ['05', '06'], true);
    store.upsertIslandSegment(coord, ['01', '02'], false);

    const streamWithGap = store.getProjectionStreamEntries(coord);
    expect(streamWithGap.map((e) => (e.kind === 'item' ? e.item.id : e.kind))).toEqual([
      '01',
      '02',
      'timeline_gap',
      '05',
      '06',
    ]);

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

    expect(
      store.evictDistantBlocks({
        coordinate: coord,
        anchorEventId: 'n-20',
        residentBlocks: 10,
        bufferBlocks: 10,
      })
    ).toBe(false);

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
    expect(remainingIds).toContain('n-01');
    expect(remainingIds).toContain('n-03');
    expect(remainingIds).toContain('n-20');
    expect(remainingIds).not.toContain('n-06');
    expect(store.nodes().has('n-06')).toBe(false);
  });

  it('hydrates projection snapshots while preserving causally newer UUIDv7 live-streamed tail nodes and dropping stale pre-snapshot nodes', () => {
    const coord: ProjectionCoordinate = { spaceId: 's1', chatId: 'c1', projectionId: 'main' };
    const staleOldId = '01950000-0000-7000-8000-000000000001';
    const snapId1 = '01950000-0000-7000-8000-000000000010';
    const snapId2 = '01950000-0000-7000-8000-000000000020';
    const inFlightPromptId = '01950000-0000-7000-8000-000000000030';
    const inFlightStreamId = '01950000-0000-7000-8000-000000000031';

    store.upsert(
      [staleOldId, snapId1, snapId2, inFlightPromptId, inFlightStreamId].map((id) =>
        makePrompt(id)
      )
    );

    // Simulate an older cached node plus two newly streamed in-flight turn nodes before sync_history lands
    store.resetProjection(coord, [staleOldId, inFlightPromptId, inFlightStreamId], false);

    // Late sync_history arrives containing [snapId1, snapId2] with hasMore=true
    store.hydrateProjection(coord, [snapId1, snapId2], true);

    expect(store.projections().get('s1:c1:main')).toEqual([
      snapId1,
      snapId2,
      inFlightPromptId,
      inFlightStreamId,
    ]);
    expect(store.projectionViews().get('s1:c1:main')?.segments[0]?.hasEarlierGap).toBe(true);
  });
});