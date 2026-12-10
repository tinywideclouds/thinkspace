import { Injectable, computed, inject, signal } from '@angular/core';
import { BranchJoinMode, ProjectionCoordinate } from '@org/llm-core-facade';
import { ChatItem } from './chat.models';
import { GraphStore, ProjectionKey } from './graph.store';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { UiSettingsService } from './ui-settings.service';

type ReadonlyProjectionKeySet = ReadonlySet<ProjectionKey>;

export type AsideResolutionState = 'ignored' | 'aside_digest' | 'splice';

export interface AsideThreadRecord {
  asideBranch: string;
  forkPointId: string;
  /** True when created automatically while a primary main turn was running */
  createdDuringMainTurn: boolean;
  resolution: AsideResolutionState;
  joinNodeId?: string;
  digestId?: string;
}

type AsideRecordMap = Map<string, AsideThreadRecord>;

@Injectable({ providedIn: 'root' })
export class AsideStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private uiSettings = inject(UiSettingsService, { optional: true });

  /** Active `aside-<uuid>` subgraph name currently bound to `/aside` follow-ups, or null when back on `main` */
  public activeAsideBranch = signal<string | null>(null);
  /** Fork-point node ID on `main` staged for the next Aside (or active Aside) */
  public forkPointId = signal<string | null>(null);
  /** True while the user is actively in Aside composer/track mode (`isAsideMode`) */
  public isDrawerOpen = signal<boolean>(false);
  /** Which `aside-<uuid>` track is currently expanded on the single timeline (null = closed / viewing `main` track) */
  public expandedAsideBranch = signal<string | null>(null);
  /** Registry of all Aside branches forked in this chat session (active, ignored/closed, or rejoined) */
  public threads = signal<AsideRecordMap>(new Map());

  /** True while waiting for `aside_started` handshake from the server */
  public isStartingAside = signal<boolean>(false);
  /** True while an LLM turn is actively streaming/executing on an Aside branch */
  public isAsideTurnRunning = signal<boolean>(false);
  /** True while a `rejoin_aside` merge or digest compaction is running */
  public isRejoining = signal<boolean>(false);
  /** Live telemetry status ticker scoped exclusively to the `"aside"` channel */
  public asideActivityMessage = signal<string>('');
  /** Latest error message surfaced on the `"aside"` channel */
  public asideError = signal<string | null>(null);
  /** Preferred promotion mode when the user explicitly promotes an Aside (`aside_digest` or `splice`) */
  public selectedRejoinMode = signal<BranchJoinMode>(
    this.uiSettings?.defaultAsideRejoinMode() ?? 'aside_digest'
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

  /**
   * Projection keys protected from GraphStore 2-layer DOM/Heap GC while an Aside is actively open or expanded.
   * Once folded or rejoined, protection releases so GraphStore can GC distant nodes and lazy-reload on demand.
   */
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

  /** Full inherited + post-fork timeline projected on the active/expanded Aside subgraph */
  public fullTimeline = computed<ChatItem[]>(() => {
    const coord = this.activeCoordinate();
    if (!coord) {
      return [];
    }
    return this.graph.getProjectionItems(coord);
  });

  /** Only the post-fork turns authored inside the active/expanded Aside lane */
  public asideChatItems = computed<ChatItem[]>(() => {
    const coord = this.activeCoordinate();
    if (!coord) {
      return [];
    }
    return this.getAsideItemsForBranch(coord.projectionId, this.forkPointId() ?? undefined);
  });

  /** The fork-point anchor ChatItem from the parent timeline (when resident in GraphStore) */
  public forkAnchorItem = computed<ChatItem | null>(() => {
    const forkId = this.forkPointId();
    if (!forkId) {
      return null;
    }
    return this.graph.nodes().get(forkId) ?? null;
  });

  public hasActiveAside = computed<boolean>(() => Boolean(this.activeAsideBranch()));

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
      explicitForkPoint ||
      this.threads().get(asideBranch)?.forkPointId ||
      (this.activeAsideBranch() === asideBranch ? this.forkPointId() : null);

    if (!forkId) {
      return items;
    }
    const forkIdx = items.findIndex((item) => item.id === forkId);
    return forkIdx >= 0 ? items.slice(forkIdx + 1) : items;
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
    this.uiSettings?.dismissAsideHint();
  }

  /**
   * Switches the user out of `/aside` mode back onto the `main` timeline track,
   * folding any active un-rejoined Aside into its default closed ("ignored") state (0 main tokens).
   */
  public closeDrawer(): void {
    this.isDrawerOpen.set(false);
    this.expandedAsideBranch.set(null);
    this.activeAsideBranch.set(null);
    this.forkPointId.set(null);
  }

  /**
   * Toggles or selects an Aside branch on the timeline track switch.
   * Expanding an ignored Aside also re-activates `/aside` follow-up mode for that branch.
   */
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
    const resolvedFork = forkPointId || rec?.forkPointId || null;
    if (resolvedFork) {
      this.forkPointId.set(resolvedFork);
    }

    if (activateComposer && (!rec || rec.resolution === 'ignored')) {
      this.activeAsideBranch.set(asideBranch);
      this.isDrawerOpen.set(true);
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
        });
        return next;
      });
    }

    this.uiSettings?.dismissAsideHint();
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
    this.selectedRejoinMode.set(this.uiSettings?.defaultAsideRejoinMode() ?? 'aside_digest');
  }
}