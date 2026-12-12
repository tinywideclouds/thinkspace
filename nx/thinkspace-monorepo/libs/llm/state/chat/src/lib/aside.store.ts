import { Injectable, computed, inject, linkedSignal, signal } from '@angular/core';
import {
  BranchJoinMode,
  ChatItem,
  ProjectionCoordinate,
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
   * Hydrates `branch_fork (kind === 'aside')` and `branch_join` events into `threads`.
   * When `detectHeadAside` is true (initial history load), returns the latest unjoined aside
   * branch name if and only if zero primary conversation events exist after its `forkPoint`
   * (so a freshly typed head aside reloads expanded, while historical or flow-parallel asides stay collapsed).
   */
  public hydrateTopologyEvents(
    events: ReadonlyArray<ChatItem>,
    options?: { detectHeadAside?: boolean }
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
            existing.resolution !== resMode ||
            existing.joinNodeId !== ev.id ||
            existing.digestId !== ev.digestId ||
            (ev.forkPoint && existing.forkPointId !== ev.forkPoint)
          ) {
            next.set(ev.joinedBranch, {
              asideBranch: ev.joinedBranch,
              forkPointId: ev.forkPoint || existing?.forkPointId || '',
              createdDuringMainTurn: existing?.createdDuringMainTurn ?? false,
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
          const isJoined =
            joinedSet.has(ev.forkedBranch) ||
            (existing !== undefined && existing.resolution !== 'ignored');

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
              resolution: 'ignored',
              label: ev.label || ev.content,
            });
            mutated = true;
          } else if (!isJoined && existing.forkPointId !== ev.forkPoint) {
            next.set(ev.forkedBranch, {
              ...existing,
              forkPointId: ev.forkPoint,
              label: existing.label || ev.label || ev.content,
            });
            mutated = true;
          }
        }
      }

      return mutated ? next : current;
    });

    if (!options?.detectHeadAside) {
      return null;
    }

    const latestMap = this.threads();
    for (let i = events.length - 1; i >= 0; i--) {
      const ev = events[i];
      if (ev.tombstoned) continue;

      if (ev.type === 'branch_fork' && ev.kind === 'aside' && ev.forkedBranch) {
        const rec = latestMap.get(ev.forkedBranch);
        if (!rec || rec.resolution !== 'ignored') {
          continue;
        }

        if (!ev.forkPoint) {
          const anyMainNodes = events.some(isNonTopologyConversationNode);
          if (!anyMainNodes) {
            return ev.forkedBranch;
          }
          continue;
        }

        const forkNodeIdx = events.findIndex((n) => n.id === ev.forkPoint);
        if (forkNodeIdx < 0) {
          continue;
        }
        const hasMainActivityAfterFork = events
          .slice(forkNodeIdx + 1)
          .some(isNonTopologyConversationNode);
        if (!hasMainActivityAfterFork) {
          return ev.forkedBranch;
        }
      }
    }

    return null;
  }

  public expandHeadAsideOnHydration(asideBranch: string, forkPointId?: string): void {
    const trimmed = asideBranch.trim();
    if (!trimmed) return;
    this.expandedAsideBranch.set(trimmed);
    const rec = this.threads().get(trimmed);
    const resolvedFork = forkPointId ?? rec?.forkPointId ?? null;
    if (resolvedFork) {
      this.forkPointId.set(resolvedFork);
    }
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

    // Only activate `/aside` composer mode for unjoined ('ignored') asides —
    // NEVER re-open composer mode when inspecting a historical rejoined ('aside_digest' / 'splice') pill!
    const isRejoined = rec !== undefined && rec.resolution !== 'ignored';
    if (activateComposer && !isRejoined) {
      this.activeAsideBranch.set(asideBranch);
      this.isDrawerOpen.set(true);
    } else if (isRejoined && this.activeAsideBranch() === asideBranch) {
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