import { TestBed } from '@angular/core/testing';
import { of } from 'rxjs';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BadgerClientService } from './badger-client.service';
import {
  BadgerExplorerStore,
  buildPrefixBreadcrumbs,
  mergeGraphSnapshots,
} from './badger-explorer.store';

describe('BadgerExplorerStore', () => {
  let store: BadgerExplorerStore;

  const listStoresSpy = vi.fn(() =>
    of([
      {
        name: 'thinkgraph',
        delimiter: ':',
        namespaces: [{ prefix: 'node:event', label: 'Graph Events' }],
      },
    ]),
  );

  const getTreeSpy = vi.fn(() =>
    of({
      store: 'thinkgraph',
      prefix: 'node:event:',
      delimiter: ':',
      totalKeys: 2,
      buckets: [
        {
          prefix: 'node:event:epic-nodes:',
          segment: 'epic-nodes',
          keyCount: 2,
          hasChildren: true,
        },
      ],
    }),
  );

  const listEntriesSpy = vi.fn(() =>
    of({
      store: 'thinkgraph',
      prefix: 'node:event:',
      entries: [
        {
          key: 'node:event:epic-nodes:c1:e1',
          sizeBytes: 64,
          version: 1,
          encoding: 'deferred',
        },
        {
          key: 'node:event:other-space:c2:e9',
          sizeBytes: 48,
          version: 1,
          encoding: 'deferred',
        },
      ],
      nextCursor: 'node:event:z',
      hasMore: true,
    }),
  );

  const getEntrySpy = vi.fn((_s: string, key: string) =>
    of({
      key,
      namespace: 'node:event',
      sizeBytes: 64,
      version: 1,
      encoding: 'json',
      valuePreview: '{\n  "type": "prompt"\n}',
      extractedEdges: [
        {
          id: 'e2->e1',
          sourceKey: key,
          targetKey: 'node:event:epic-nodes:c1:e0',
          label: 'parent_id',
        },
      ],
    }),
  );

  const getGraphSpy = vi.fn(() =>
    of({
      store: 'thinkgraph',
      prefix: 'node:event:',
      nodes: [
        {
          id: 'node:event:epic-nodes:c1:e1',
          key: 'node:event:epic-nodes:c1:e1',
          kind: 'prompt',
          title: 'Ur-Nammu prompt',
          sizeBytes: 64,
        },
      ],
      edges: [],
    }),
  );

  beforeEach(() => {
    vi.clearAllMocks();
    TestBed.configureTestingModule({
      providers: [
        BadgerExplorerStore,
        {
          provide: BadgerClientService,
          useValue: {
            listStores: listStoresSpy,
            getTree: getTreeSpy,
            listEntries: listEntriesSpy,
            getEntry: getEntrySpy,
            getGraph: getGraphSpy,
          },
        },
      ],
    });

    store = TestBed.inject(BadgerExplorerStore);
  });

  it('builds colon-delimited prefix breadcrumbs and merges incremental hop snapshots cleanly', () => {
    expect(buildPrefixBreadcrumbs('node:event:epic-nodes:', ':')).toEqual([
      { label: 'node', prefix: 'node:' },
      { label: 'event', prefix: 'node:event:' },
      { label: 'epic-nodes', prefix: 'node:event:epic-nodes:' },
    ]);

    const merged = mergeGraphSnapshots(
      {
        store: 'thinkgraph',
        nodes: [{ id: 'k1', key: 'k1', kind: 'prompt', title: 'K1', sizeBytes: 10 }],
        edges: [],
      },
      {
        store: 'thinkgraph',
        nodes: [
          { id: 'k1', key: 'k1', kind: 'prompt', title: 'K1', sizeBytes: 10 },
          { id: 'k2', key: 'k2', kind: 'model', title: 'K2', sizeBytes: 20 },
        ],
        edges: [{ id: 'k2->k1', sourceKey: 'k2', targetKey: 'k1', label: 'parent_id' }],
      },
    );
    expect(merged.nodes).toHaveLength(2);
    expect(merged.edges).toHaveLength(1);
  });

  it('initializes stores, navigates prefix, filters by scopeFilter, paginates entries, and inspects keys without mutating the graph', () => {
    store.initialize({
      initialPrefix: 'node:event:',
      initialScopeFilter: 'epic-nodes',
    });

    expect(store.activeStoreName()).toBe('thinkgraph');
    expect(store.activePrefix()).toBe('node:event:');
    expect(store.buckets()).toHaveLength(1);
    expect(store.filteredEntries().map((e) => e.key)).toEqual([
      'node:event:epic-nodes:c1:e1',
    ]);
    expect(getGraphSpy).toHaveBeenCalledTimes(1);

    // Inspecting a key not present on the graph canvas should only open the inspector, never mutate the graph
    store.inspectKey('node:event:epic-nodes:c1:e-off-canvas');
    expect(getEntrySpy).toHaveBeenCalledWith(
      'thinkgraph',
      'node:event:epic-nodes:c1:e-off-canvas',
    );
    expect(store.selectedEntry()?.encoding).toBe('json');
    expect(getGraphSpy).toHaveBeenCalledTimes(1);

    // Explicit focusGraphSeed triggers a seeded graph fetch respecting includeIndexes
    store.inspectKey('node:event:epic-nodes:c1:e1', { focusGraphSeed: true });
    expect(getGraphSpy).toHaveBeenCalledTimes(2);
    expect(getGraphSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        seed: 'node:event:epic-nodes:c1:e1',
        includeIndexes: false,
      }),
    );

    store.loadMoreEntries();
    expect(listEntriesSpy).toHaveBeenCalledTimes(2);
    expect(store.entries()).toHaveLength(4);

    store.clearSelection();
    expect(store.selectedKey()).toBeNull();
    expect(store.selectedEntry()).toBeNull();
  });
});