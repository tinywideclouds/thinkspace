import { Injectable, computed, inject, linkedSignal, signal } from '@angular/core';
import {
  AsideStatus,
  BranchJoinMode,
  ChatItem,
  ProjectionCoordinate,
  parseAsideStatusMetadata,
} from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { GraphStore, ProjectionKey } from './graph.store';
import { UiSettingsService } from './ui-settings.service';

type ReadonlyProjectionKeySet = ReadonlySet<ProjectionKey>;
type StringSet = Set<string>;

export type AsideResolutionState = 'ignored' | 'aside_digest' | 'splice';

export interface AsideThreadRecord {
  asideBranch: string;
  forkPointId: string;
  createdDuringMainTurn: boolean;
  lifecycle: AsideStatus;
  resolution: AsideResolutionState;
  joinNodeId?: string;
  digestId?: string;
  label?: string;
}

type AsideRecordMap = Map<string, AsideThreadRecord>;

function isNonTopologyConversationNode(item: ChatItem): boolean {
  if (item.tombstoned) {
    return false;
  }
  return item.type !== 'branch_fork' && item.type !== 'branch_join';
}

@Injectable({ providedIn: 'root' })
export class AsideStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private uiSettings = inject(UiSettingsService);

  public activeAsideBranch = signal<string | null>(null);
  public forkPointId = signal<string | null>(null);
  public isDrawerOpen = signal<boolean>(false);
  public expandedAsideBranch = signal<string | null>(null);
  public threads = signal<AsideRecordMap>(new Map());
  public loadingSubGraphBranches = signal<StringSet>(new Set());
  public hydratedSubGraphBranches = signal<StringSet>(new Set());
  public activeRuntimeBranches = signal<StringSet>(new Set());

  public isStartingAside = signal<boolean>(false);
  public isAsideTurnRunning = signal<boolean>(false);
  public isRejoining = signal<boolean>(false);
  public asideActivityMessage = signal<string>('');
  public asideError = signal<string | null>(null);
  public selectedRejoinMode = linkedSignal<BranchJoinMode>(() =>
    this.uiSettings.defaultAsideRejoinMode()
  );

  private pendingCreatedDuringMainTurn = false;

  public activeCoordinate = computed<ProjectionCoordinate | null>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeAsideBranch() || this.expandedAsideBranch();
    if (!spaceId || !chatId || !projectionId) {
      return null;
    }
    return { spaceId, chatId, projectionId };
  });

  public protectedProjectionKeys = computed<ReadonlyProjectionKeySet>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const set = new Set<ProjectionKey>();
    if (!spaceId || !chatId) {
      return set;
    }
    const active = this.activeAsideBranch();
    if (active) {
      set.add(GraphStore.makeKey({ spaceId, chatId, projectionId: active }));
    }
    const expanded = this.expandedAsideBranch();
    if (expanded) {
      set.add(GraphStore.makeKey({ spaceId, chatId, projectionId: expanded }));
    }
    return set;
  });

  public fullTimeline = computed<ChatItem[]>(() => {
    const coord = this.activeCoordinate();
    if (!coord) {
      return [];
    }
    return this.graph.getProjectionItems(coord);
  });

  public asideChatItems = computed<ChatItem[]>(() => {
    const coord = this.activeCoordinate();
    if (!coord) {
      return [];
    }
    return this.getAsideItemsForBranch(coord.projectionId, this.forkPointId() ?? undefined);
  });

  public forkAnchorItem = computed<ChatItem | null>(() => {
    const forkId = this.forkPointId();
    if (!forkId) {
      return null;
    }
    return this.graph.nodes().get(forkId) ?? null;
  });

  public hasActiveAside = computed<boolean>(() => Boolean(this.activeAsideBranch()));

  public isBranchRunning(asideBranch: string): boolean {
    const trimmed = (asideBranch || '').trim();
    if (!trimmed) {
      return false;
    }
    if (this.activeRuntimeBranches().has(trimmed)) {
      return true;
    }
    return this.activeAsideBranch() === trimmed && this.isAsideTurnRunning();
  }

  public syncActiveAsideBranches(branches: ReadonlyArray<string>): void {
    const nextSet = new Set(branches.map((b) => b.trim()).filter(Boolean));
    this.activeRuntimeBranches.set(nextSet);

    const active = this.activeAsideBranch();
    if (active && nextSet.has(active)) {
      this.isAsideTurnRunning.set(true);
      if (!this.asideActivityMessage()) {
        this.asideActivityMessage.set('Thinking...');
      }
    } else if (nextSet.size === 0 && !this.isStartingAside()) {
      this.isAsideTurnRunning.set(false);
      this.isRejoining.set(false);
      this.asideActivityMessage.set('');
    }
  }

  public isBranchSubGraphLoading(asideBranch: string): boolean {
    return this.loadingSubGraphBranches().has(asideBranch);
  }

  public isBranchSubGraphHydrated(asideBranch: string): boolean {
    return this.hydratedSubGraphBranches().has(asideBranch);
  }

  public markSubGraphLoading(asideBranch: string): void {
    const trimmed = asideBranch.trim();
    if (!trimmed) return;
    this.loadingSubGraphBranches.update((cur) => {
      if (cur.has(trimmed)) return cur;
      const next = new Set(cur);
      next.add(trimmed);
      return next;
    });
  }

  public markSubGraphLoaded(asideBranch: string): void {
    const trimmed = asideBranch.trim();
    if (!trimmed) return;
    this.loadingSubGraphBranches.update((cur) => {
      if (!cur.has(trimmed)) return cur;
      const next = new Set(cur);
      next.delete(trimmed);
      return next;
    });
    this.hydratedSubGraphBranches.update((cur) => {
      if (cur.has(trimmed)) return cur;
      const next = new Set(cur);
      next.add(trimmed);
      return next;
    });
  }

  public getAsideItemsForBranch(asideBranch: string, explicitForkPoint?: string): ChatItem[] {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId || !asideBranch) {
      return [];
    }
    const items = this.graph.getProjectionItems({
      spaceId,
      chatId,
      projectionId: asideBranch,
    });
    const forkId =
      explicitForkPoint !== undefined
        ? explicitForkPoint
        : this.threads().get(asideBranch)?.forkPointId ??
          (this.activeAsideBranch() === asideBranch ? this.forkPointId() ?? '' : '');

    if (!forkId) {
      return items;
    }
    const forkIdx = items.findIndex((item) => item.id === forkId);
    return forkIdx >= 0 ? items.slice(forkIdx + 1) : items;
  }

  /**
   * Hydrates `branch_fork (kind === 'aside')` and `branch_join` topology events into `threads`.
   * Returns the latest aside branch whose graph-persisted `aside_status` is `'open'` (and not sealed
   * by a `branch_join`), without guessing from tail node counts.
   */
  public hydrateTopologyEvents(
    events: ReadonlyArray<ChatItem>,
    options?: { restoreOpenAside?: boolean }
  ): string | null {
    if (events.length === 0) {
      return null;
    }

    const joinedSet = new Set<string>();
    this.threads.update((current) => {
      let mutated = false;
      const next: AsideRecordMap = new Map(current);

      for (const ev of events) {
        if (ev.tombstoned) continue;

        if (ev.type === 'branch_join' && ev.joinedBranch) {
          joinedSet.add(ev.joinedBranch);
          const resMode: AsideResolutionState =
            ev.mode === 'splice' ? 'splice' : 'aside_digest';
          const existing = next.get(ev.joinedBranch);
          if (
            !existing ||
            existing.lifecycle !== 'sealed' ||
            existing.resolution !== resMode ||
            existing.joinNodeId !== ev.id ||
            existing.digestId !== ev.digestId ||
            (ev.forkPoint && existing.forkPointId !== ev.forkPoint)
          ) {
            next.set(ev.joinedBranch, {
              asideBranch: ev.joinedBranch,
              forkPointId: ev.forkPoint || existing?.forkPointId || '',
              createdDuringMainTurn: existing?.createdDuringMainTurn ?? false,
              lifecycle: 'sealed',
              resolution: resMode,
              joinNodeId: ev.id,
              digestId: ev.digestId,
              label: ev.content || existing?.label,
            });
            mutated = true;
          }
        }
      }

      for (const ev of events) {
        if (ev.tombstoned) continue;

        if (ev.type === 'branch_fork' && ev.kind === 'aside' && ev.forkedBranch) {
          const existing = next.get(ev.forkedBranch);
          const forkMetaStatus = parseAsideStatusMetadata(ev.metadata);
          const isSealed =
            joinedSet.has(ev.forkedBranch) ||
            forkMetaStatus === 'sealed' ||
            (existing !== undefined &&
              (existing.lifecycle === 'sealed' || existing.resolution !== 'ignored'));

          const nextLifecycle: AsideStatus = isSealed ? 'sealed' : forkMetaStatus;

          const forkIdxInSlice = ev.forkPoint
            ? events.findIndex((candidate) => candidate.id === ev.forkPoint)
            : -1;
          const hasSubsequentMainEvent =
            ev.forkPoint === ''
              ? events.some(isNonTopologyConversationNode)
              : forkIdxInSlice >= 0 &&
                events
                  .slice(forkIdxInSlice + 1)
                  .some(isNonTopologyConversationNode);

          if (!existing) {
            next.set(ev.forkedBranch, {
              asideBranch: ev.forkedBranch,
              forkPointId: ev.forkPoint,
              createdDuringMainTurn: hasSubsequentMainEvent,
              lifecycle: nextLifecycle,
              resolution: 'ignored',
              label: ev.label || ev.content,
            });
            mutated = true;
          } else if (
            existing.lifecycle !== nextLifecycle ||
            (!isSealed && existing.forkPointId !== ev.forkPoint)
          ) {
            next.set(ev.forkedBranch, {
              ...existing,
              forkPointId: !isSealed ? ev.forkPoint || existing.forkPointId : existing.forkPointId,
              lifecycle: nextLifecycle,
              label: existing.label || ev.label || ev.content,
            });
            mutated = true;
          }
        }
      }

      return mutated ? next : current;
    });

    if (!options?.restoreOpenAside) {
      return null;
    }

    const latestMap = this.threads();
    for (let i = events.length - 1; i >= 0; i--) {
      const ev = events[i];
      if (ev.tombstoned) continue;

      if (ev.type === 'branch_fork' && ev.kind === 'aside' && ev.forkedBranch) {
        const rec = latestMap.get(ev.forkedBranch);
        if (rec && rec.lifecycle === 'open' && rec.resolution === 'ignored') {
          return ev.forkedBranch;
        }
      }
    }

    return null;
  }

  public restoreOpenAsideOnHydration(asideBranch: string, forkPointId?: string): void {
    const trimmed = asideBranch.trim();
    if (!trimmed) return;
    const rec = this.threads().get(trimmed);
    const resolvedFork = forkPointId ?? rec?.forkPointId ?? null;
    this.activeAsideBranch.set(trimmed);
    this.expandedAsideBranch.set(trimmed);
    this.forkPointId.set(resolvedFork || null);
    this.isDrawerOpen.set(true);
  }

  public openDrawer(forkPoint?: string, duringMainTurn = false): void {
    this.pendingCreatedDuringMainTurn = duringMainTurn;
    if (forkPoint !== undefined) {
      this.forkPointId.set(forkPoint || null);
    }
    this.asideError.set(null);
    this.isDrawerOpen.set(true);
    const active = this.activeAsideBranch();
    if (active) {
      this.expandedAsideBranch.set(active);
    }
    this.uiSettings.dismissAsideHint();
  }

  public closeDrawer(): void {
    this.isDrawerOpen.set(false);
    this.expandedAsideBranch.set(null);
    this.activeAsideBranch.set(null);
    this.forkPointId.set(null);
  }

  /**
   * Transitions an unsealed aside thread to `'ignored'` locally and closes the drawer.
   * Returns `true` when the thread was `'open'` and therefore needs a backend `park_aside` write.
   */
  public parkAsideLocally(asideBranch?: string): {
    branchToPark: string | null;
    wasOpen: boolean;
  } {
    const target = (
      asideBranch ||
      this.activeAsideBranch() ||
      this.expandedAsideBranch() ||
      ''
    ).trim();

    let wasOpen = false;
    if (target) {
      const existing = this.threads().get(target);
      if (existing && existing.lifecycle !== 'sealed') {
        wasOpen = existing.lifecycle === 'open';
        if (wasOpen) {
          this.threads.update((map) => {
            const cur = map.get(target);
            if (!cur || cur.lifecycle === 'sealed') return map;
            const next: AsideRecordMap = new Map(map);
            next.set(target, { ...cur, lifecycle: 'ignored' });
            return next;
          });
        }
      }
    }

    this.closeDrawer();
    return { branchToPark: target || null, wasOpen };
  }

  public markAsideActiveOpen(asideBranch: string): void {
    const trimmed = asideBranch.trim();
    if (!trimmed) return;
    this.threads.update((map) => {
      const cur = map.get(trimmed);
      if (!cur || cur.lifecycle === 'sealed' || cur.lifecycle === 'open') {
        return map;
      }
      const next: AsideRecordMap = new Map(map);
      next.set(trimmed, { ...cur, lifecycle: 'open' });
      return next;
    });
  }

  public toggleTrackView(
    asideBranch: string,
    forkPointId?: string,
    activateComposer = true
  ): boolean {
    const currentlyExpanded = this.expandedAsideBranch() === asideBranch;
    if (currentlyExpanded) {
      this.expandedAsideBranch.set(null);
      if (this.activeAsideBranch() === asideBranch) {
        this.isDrawerOpen.set(false);
        this.activeAsideBranch.set(null);
      }
      return false;
    }

    this.expandedAsideBranch.set(asideBranch);
    const rec = this.threads().get(asideBranch);
    const resolvedFork = forkPointId ?? rec?.forkPointId ?? null;
    this.forkPointId.set(resolvedFork || null);

    // Activate `/aside` composer mode for any unsealed ('open' or 'ignored') aside so parked
    // asides can continue advancing their head, while sealed ('aside_digest' / 'splice') asides
    // open strictly read-only!
    const isSealed =
      rec !== undefined && (rec.lifecycle === 'sealed' || rec.resolution !== 'ignored');
    if (activateComposer && !isSealed) {
      this.activeAsideBranch.set(asideBranch);
      this.isDrawerOpen.set(true);
    } else if (isSealed && this.activeAsideBranch() === asideBranch) {
      this.activeAsideBranch.set(null);
      this.isDrawerOpen.set(false);
    }
    return true;
  }

  public onAsideStarted(asideBranch: string, forkPoint: string, duringMainTurn?: boolean): void {
    const createdDuringMain = duringMainTurn ?? this.pendingCreatedDuringMainTurn;
    this.pendingCreatedDuringMainTurn = false;

    this.activeAsideBranch.set(asideBranch || null);
    this.forkPointId.set(forkPoint || null);
    this.expandedAsideBranch.set(asideBranch || null);
    this.isStartingAside.set(false);
    this.asideError.set(null);
    this.isDrawerOpen.set(true);

    if (asideBranch) {
      this.threads.update((map) => {
        const next: AsideRecordMap = new Map(map);
        const existing = next.get(asideBranch);
        next.set(asideBranch, {
          asideBranch,
          forkPointId: forkPoint || existing?.forkPointId || '',
          createdDuringMainTurn: existing?.createdDuringMainTurn ?? createdDuringMain,
          lifecycle: existing?.lifecycle === 'sealed' ? 'sealed' : 'open',
          resolution: existing?.resolution ?? 'ignored',
          label: existing?.label,
        });
        return next;
      });
    }

    this.uiSettings.dismissAsideHint();
  }

  public markAsideIdle(): void {
    this.isStartingAside.set(false);
    this.isAsideTurnRunning.set(false);
    this.isRejoining.set(false);
    this.asideActivityMessage.set('');
    this.activeRuntimeBranches.set(new Set());
  }

  public completeRejoin(params?: {
    asideBranch?: string;
    mode?: BranchJoinMode;
    joinNodeId?: string;
    digestId?: string;
  }): void {
    const targetBranch = params?.asideBranch || this.activeAsideBranch() || '';
    if (targetBranch) {
      this.threads.update((map) => {
        const existing = map.get(targetBranch);
        if (!existing && !params?.mode) {
          return map;
        }
        const next: AsideRecordMap = new Map(map);
        const resMode: AsideResolutionState =
          params?.mode === 'splice' ? 'splice' : 'aside_digest';
        next.set(targetBranch, {
          asideBranch: targetBranch,
          forkPointId: existing?.forkPointId || this.forkPointId() || '',
          createdDuringMainTurn: existing?.createdDuringMainTurn ?? false,
          lifecycle: 'sealed',
          resolution: resMode,
          joinNodeId: params?.joinNodeId,
          digestId: params?.digestId,
          label: existing?.label,
        });
        return next;
      });
    }

    this.markAsideIdle();
    this.asideError.set(null);
    this.activeAsideBranch.set(null);
    this.expandedAsideBranch.set(null);
    this.forkPointId.set(null);
    this.isDrawerOpen.set(false);
  }

  public clearSession(): void {
    this.pendingCreatedDuringMainTurn = false;
    this.markAsideIdle();
    this.asideError.set(null);
    this.activeAsideBranch.set(null);
    this.expandedAsideBranch.set(null);
    this.forkPointId.set(null);
    this.isDrawerOpen.set(false);
    this.threads.set(new Map());
    this.loadingSubGraphBranches.set(new Set());
    this.hydratedSubGraphBranches.set(new Set());
    this.selectedRejoinMode.set(this.uiSettings.defaultAsideRejoinMode());
  }
}