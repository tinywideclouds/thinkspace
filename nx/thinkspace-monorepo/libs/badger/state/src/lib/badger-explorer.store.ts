import {
  DestroyRef,
  Injectable,
  computed,
  inject,
  signal,
} from '@angular/core';
import { Subscription, forkJoin } from 'rxjs';
import { BadgerClientService } from './badger-client.service';
import {
  BadgerBreadcrumbSegment,
  BadgerEdgeRef,
  BadgerEntryRecord,
  BadgerGraphNode,
  BadgerGraphOrientation,
  BadgerGraphSnapshot,
  BadgerPrefixBucket,
  BadgerStoreSummary,
} from './badger.models';

export function buildPrefixBreadcrumbs(
  prefix: string,
  delimiter = ':',
): BadgerBreadcrumbSegment[] {
  const cleanDelim = delimiter || ':';
  if (!prefix) {
    return [];
  }
  const trimmed = prefix.endsWith(cleanDelim)
    ? prefix.slice(0, -cleanDelim.length)
    : prefix;
  if (!trimmed) {
    return [];
  }

  const parts = trimmed.split(cleanDelim);
  const crumbs: BadgerBreadcrumbSegment[] = [];
  let running = '';
  for (const part of parts) {
    running = running ? `${running}${cleanDelim}${part}` : part;
    crumbs.push({
      label: part,
      prefix: `${running}${cleanDelim}`,
    });
  }
  return crumbs;
}

export function mergeGraphSnapshots(
  base: BadgerGraphSnapshot,
  addition: BadgerGraphSnapshot,
): BadgerGraphSnapshot {
  const nodeMap = new Map<string, BadgerGraphNode>();
  for (const n of base.nodes) {
    nodeMap.set(n.key, n);
  }
  for (const n of addition.nodes) {
    nodeMap.set(n.key, n);
  }

  const edgeMap = new Map<string, BadgerEdgeRef>();
  for (const e of base.edges) {
    edgeMap.set(e.id, e);
  }
  for (const e of addition.edges) {
    edgeMap.set(e.id, e);
  }

  return {
    store: addition.store || base.store,
    prefix: base.prefix,
    seedKey: addition.seedKey || base.seedKey,
    truncated: Boolean(base.truncated || addition.truncated),
    nodes: Array.from(nodeMap.values()),
    edges: Array.from(edgeMap.values()),
  };
}

@Injectable()
export class BadgerExplorerStore {
  private client = inject(BadgerClientService);
  private destroyRef = inject(DestroyRef);

  private activeNavSub: Subscription | null = null;
  private activeEntrySub: Subscription | null = null;
  private activeEntriesMoreSub: Subscription | null = null;
  private activeGraphSub: Subscription | null = null;
  private filterDebounceTimer: ReturnType<typeof setTimeout> | null = null;

  public readonly stores = signal<BadgerStoreSummary[]>([]);
  public readonly activeStoreName = signal<string>('');
  public readonly activePrefix = signal<string>('');
  public readonly scopeFilter = signal<string>('');

  public readonly buckets = signal<BadgerPrefixBucket[]>([]);
  public readonly totalTreeKeys = signal<number>(0);
  public readonly treeTruncated = signal<boolean>(false);

  public readonly entries = signal<BadgerEntryRecord[]>([]);
  public readonly entriesNextCursor = signal<string>('');
  public readonly entriesHasMore = signal<boolean>(false);

  public readonly selectedKey = signal<string | null>(null);
  public readonly selectedEntry = signal<BadgerEntryRecord | null>(null);

  public readonly graphSnapshot = signal<BadgerGraphSnapshot>({
    store: '',
    nodes: [],
    edges: [],
  });
  public readonly orientation = signal<BadgerGraphOrientation>('TB');
  public readonly hops = signal<number>(1);
  public readonly graphLimit = signal<number>(120);
  public readonly includeIndexes = signal<boolean>(false);

  public readonly isLoadingStores = signal<boolean>(false);
  public readonly isLoadingBrowse = signal<boolean>(false);
  public readonly isLoadingMoreEntries = signal<boolean>(false);
  public readonly isLoadingEntry = signal<boolean>(false);
  public readonly isLoadingGraph = signal<boolean>(false);
  public readonly errorMessage = signal<string | null>(null);

  public readonly activeStore = computed<BadgerStoreSummary | null>(() => {
    const target = this.activeStoreName();
    return this.stores().find((s) => s.name === target) ?? null;
  });

  public readonly delimiter = computed<string>(
    () => this.activeStore()?.delimiter || ':',
  );

  public readonly breadcrumbs = computed<BadgerBreadcrumbSegment[]>(() =>
    buildPrefixBreadcrumbs(this.activePrefix(), this.delimiter()),
  );

  public readonly filteredEntries = computed<BadgerEntryRecord[]>(() => {
    const filter = this.scopeFilter().trim().toLowerCase();
    const list = this.entries();
    if (!filter) {
      return list;
    }
    return list.filter((e) => e.key.toLowerCase().includes(filter));
  });

  public readonly visibleGraph = computed<BadgerGraphSnapshot>(() => {
    const snap = this.graphSnapshot();
    const filter = this.scopeFilter().trim().toLowerCase();
    if (!filter || snap.seedKey) {
      return snap;
    }
    const keptNodes = snap.nodes.filter(
      (n) =>
        n.key.toLowerCase().includes(filter) ||
        n.title.toLowerCase().includes(filter),
    );
    const keptKeys = new Set(keptNodes.map((n) => n.key));
    const keptEdges = snap.edges.filter(
      (e) => keptKeys.has(e.sourceKey) && keptKeys.has(e.targetKey),
    );
    return {
      ...snap,
      nodes: keptNodes,
      edges: keptEdges,
    };
  });

  public readonly inboundEdgesForSelected = computed<BadgerEdgeRef[]>(() => {
    const key = this.selectedKey();
    if (!key) {
      return [];
    }
    return this.graphSnapshot().edges.filter((e) => e.targetKey === key);
  });

  constructor() {
    this.destroyRef.onDestroy(() => {
      this.cancelAllSubscriptions();
    });
  }

  private cancelAllSubscriptions(): void {
    if (this.filterDebounceTimer !== null) {
      clearTimeout(this.filterDebounceTimer);
      this.filterDebounceTimer = null;
    }
    this.activeNavSub?.unsubscribe();
    this.activeEntrySub?.unsubscribe();
    this.activeEntriesMoreSub?.unsubscribe();
    this.activeGraphSub?.unsubscribe();
  }

  public initialize(options?: {
    preferredStore?: string;
    initialPrefix?: string;
    initialScopeFilter?: string;
  }): void {
    this.cancelAllSubscriptions();
    this.isLoadingStores.set(true);
    this.errorMessage.set(null);

    if (options?.initialScopeFilter !== undefined) {
      this.scopeFilter.set(options.initialScopeFilter.trim());
    }

    this.activeNavSub = this.client.listStores().subscribe({
      next: (stores) => {
        this.isLoadingStores.set(false);
        this.stores.set(stores);
        if (stores.length === 0) {
          this.activeStoreName.set('');
          return;
        }
        const preferred = options?.preferredStore?.trim();
        const chosen =
          (preferred && stores.find((s) => s.name === preferred)?.name) ||
          stores[0].name;
        this.activeStoreName.set(chosen);
        this.navigateToPrefix(options?.initialPrefix ?? '');
      },
      error: () => {
        this.isLoadingStores.set(false);
        this.errorMessage.set('Failed to load mounted BadgerDB stores.');
      },
    });
  }

  public selectStore(storeName: string): void {
    if (!storeName || storeName === this.activeStoreName()) {
      return;
    }
    this.activeStoreName.set(storeName);
    this.selectedKey.set(null);
    this.selectedEntry.set(null);
    this.navigateToPrefix('');
  }

  public setScopeFilter(filter: string): void {
    this.scopeFilter.set(filter);
    if (this.filterDebounceTimer !== null) {
      clearTimeout(this.filterDebounceTimer);
    }
    this.filterDebounceTimer = setTimeout(() => {
      this.filterDebounceTimer = null;
      if (this.activeStoreName()) {
        this.navigateToPrefix(this.activePrefix());
      }
    }, 200);
  }

  public setOrientation(next: BadgerGraphOrientation): void {
    this.orientation.set(next);
  }

  public setHops(hops: number): void {
    const clamped = Math.max(1, Math.min(4, Math.round(hops)));
    if (clamped === this.hops()) {
      return;
    }
    this.hops.set(clamped);
    this.reloadGraph();
  }

  public toggleIncludeIndexes(): void {
    this.includeIndexes.update((v) => !v);
    this.reloadGraph();
  }

  public navigateToPrefix(prefix: string): void {
    const store = this.activeStoreName();
    if (!store) {
      return;
    }

    this.activeNavSub?.unsubscribe();
    this.activeEntriesMoreSub?.unsubscribe();
    this.activePrefix.set(prefix);
    this.isLoadingBrowse.set(true);
    this.isLoadingGraph.set(true);
    this.errorMessage.set(null);

    const activeFilter = this.scopeFilter().trim();

    this.activeNavSub = forkJoin({
      tree: this.client.getTree(store, prefix, this.delimiter()),
      entries: this.client.listEntries({
        store,
        prefix,
        filter: activeFilter,
        limit: 80,
        includeValues: false,
      }),
      graph: this.client.getGraph({
        store,
        prefix,
        filter: activeFilter,
        hops: this.hops(),
        limit: this.graphLimit(),
        includeIndexes: this.includeIndexes(),
      }),
    }).subscribe({
      next: ({ tree, entries, graph }) => {
        this.isLoadingBrowse.set(false);
        this.isLoadingGraph.set(false);
        this.buckets.set(tree.buckets ?? []);
        this.totalTreeKeys.set(tree.totalKeys ?? 0);
        this.treeTruncated.set(Boolean(tree.truncated));

        this.entries.set(entries.entries ?? []);
        this.entriesNextCursor.set(entries.nextCursor ?? '');
        this.entriesHasMore.set(Boolean(entries.hasMore));

        this.graphSnapshot.set(graph);
      },
      error: () => {
        this.isLoadingBrowse.set(false);
        this.isLoadingGraph.set(false);
        this.errorMessage.set(
          `Failed to browse prefix "${prefix || '(root)'}" in ${store}.`,
        );
      },
    });
  }

  public refreshCurrentView(): void {
    this.navigateToPrefix(this.activePrefix());
    const key = this.selectedKey();
    if (key) {
      this.inspectKey(key, { focusGraphSeed: false });
    }
  }

  public loadMoreEntries(): void {
    const store = this.activeStoreName();
    const cursor = this.entriesNextCursor();
    if (!store || !this.entriesHasMore() || !cursor || this.isLoadingMoreEntries()) {
      return;
    }

    this.activeEntriesMoreSub?.unsubscribe();
    this.isLoadingMoreEntries.set(true);

    this.activeEntriesMoreSub = this.client
      .listEntries({
        store,
        prefix: this.activePrefix(),
        filter: this.scopeFilter().trim(),
        cursor,
        limit: 80,
        includeValues: false,
      })
      .subscribe({
        next: (page) => {
          this.isLoadingMoreEntries.set(false);
          this.entries.update((prev) => [...prev, ...(page.entries ?? [])]);
          this.entriesNextCursor.set(page.nextCursor ?? '');
          this.entriesHasMore.set(Boolean(page.hasMore));
        },
        error: () => {
          this.isLoadingMoreEntries.set(false);
        },
      });
  }

  public inspectKey(
    key: string,
    options?: { focusGraphSeed?: boolean },
  ): void {
    const store = this.activeStoreName();
    const cleanKey = (key || '').trim();
    if (!store || !cleanKey) {
      return;
    }

    this.selectedKey.set(cleanKey);
    this.activeEntrySub?.unsubscribe();
    this.isLoadingEntry.set(true);

    this.activeEntrySub = this.client.getEntry(store, cleanKey).subscribe({
      next: (entry) => {
        this.isLoadingEntry.set(false);
        this.selectedEntry.set(entry);
      },
      error: () => {
        this.isLoadingEntry.set(false);
        this.selectedEntry.set(null);
      },
    });

    if (options?.focusGraphSeed) {
      this.focusSeedGraph(cleanKey);
    }
  }

  public clearSelection(): void {
    this.activeEntrySub?.unsubscribe();
    this.selectedKey.set(null);
    this.selectedEntry.set(null);
    this.isLoadingEntry.set(false);
  }

  public focusSeedGraph(seedKey: string): void {
    const store = this.activeStoreName();
    const cleanSeed = (seedKey || '').trim();
    if (!store || !cleanSeed) {
      return;
    }

    this.activeGraphSub?.unsubscribe();
    this.isLoadingGraph.set(true);

    this.activeGraphSub = this.client
      .getGraph({
        store,
        seed: cleanSeed,
        hops: Math.max(2, this.hops()),
        limit: this.graphLimit(),
        includeIndexes: this.includeIndexes(),
      })
      .subscribe({
        next: (snap) => {
          this.isLoadingGraph.set(false);
          this.graphSnapshot.set(snap);
        },
        error: () => {
          this.isLoadingGraph.set(false);
        },
      });
  }

  public expandNeighborhood(seedKey: string): void {
    const store = this.activeStoreName();
    const cleanSeed = (seedKey || '').trim();
    if (!store || !cleanSeed) {
      return;
    }

    this.activeGraphSub?.unsubscribe();
    this.isLoadingGraph.set(true);

    this.activeGraphSub = this.client
      .getGraph({
        store,
        seed: cleanSeed,
        hops: 1,
        limit: this.graphLimit(),
        includeIndexes: this.includeIndexes(),
      })
      .subscribe({
        next: (addition) => {
          this.isLoadingGraph.set(false);
          this.graphSnapshot.update((cur) => mergeGraphSnapshots(cur, addition));
        },
        error: () => {
          this.isLoadingGraph.set(false);
        },
      });
  }

  public reloadGraph(): void {
    const store = this.activeStoreName();
    if (!store) {
      return;
    }

    this.activeGraphSub?.unsubscribe();
    this.isLoadingGraph.set(true);

    const currentSeed = this.graphSnapshot().seedKey;
    this.activeGraphSub = this.client
      .getGraph({
        store,
        prefix: currentSeed ? undefined : this.activePrefix(),
        filter: currentSeed ? undefined : this.scopeFilter().trim(),
        seed: currentSeed,
        hops: this.hops(),
        limit: this.graphLimit(),
        includeIndexes: this.includeIndexes(),
      })
      .subscribe({
        next: (snap) => {
          this.isLoadingGraph.set(false);
          this.graphSnapshot.set(snap);
        },
        error: () => {
          this.isLoadingGraph.set(false);
        },
      });
  }
}