import { Injectable, computed, inject, signal } from '@angular/core';
import { BranchJoinMode, ProjectionCoordinate } from '@org/llm-core-facade';
import { ChatItem } from './chat.models';
import { GraphStore, ProjectionKey } from './graph.store';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { UiSettingsService } from './ui-settings.service';

type ReadonlyProjectionKeySet = ReadonlySet<ProjectionKey>;

@Injectable({ providedIn: 'root' })
export class AsideStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private uiSettings = inject(UiSettingsService, { optional: true });

  /** Active `aside-<uuid>` subgraph name currently open for the active chat, or null */
  public activeAsideBranch = signal<string | null>(null);
  /** Fork-point node ID on the parent branch where this Aside diverged */
  public forkPointId = signal<string | null>(null);
  /** Whether the Aside drawer UI is open (may open immediately before `aside_started` returns) */
  public isDrawerOpen = signal<boolean>(false);
  /** True while waiting for `aside_started` handshake from the server */
  public isStartingAside = signal<boolean>(false);
  /** True while an LLM turn is actively streaming/executing on the Aside branch */
  public isAsideTurnRunning = signal<boolean>(false);
  /** True while a `rejoin_aside` merge or digest compaction is running */
  public isRejoining = signal<boolean>(false);
  /** Live telemetry status ticker scoped exclusively to the `"aside"` channel */
  public asideActivityMessage = signal<string>('');
  /** Latest error message surfaced on the `"aside"` channel */
  public asideError = signal<string | null>(null);
  /** Currently selected rejoin mode in the Aside drawer footer */
  public selectedRejoinMode = signal<BranchJoinMode>(
    this.uiSettings?.defaultAsideRejoinMode() ?? 'splice'
  );

  public activeCoordinate = computed<ProjectionCoordinate | null>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeAsideBranch();
    if (!spaceId || !chatId || !projectionId) {
      return null;
    }
    return { spaceId, chatId, projectionId };
  });

  /**
   * Projection keys protected from GraphStore 2-layer DOM/Heap GC while an Aside branch is active.
   */
  public protectedProjectionKeys = computed<ReadonlyProjectionKeySet>(() => {
    const coord = this.activeCoordinate();
    if (!coord) {
      return new Set<ProjectionKey>();
    }
    return new Set<ProjectionKey>([GraphStore.makeKey(coord)]);
  });

  /** Full inherited + post-fork timeline projected on the active Aside subgraph */
  public fullTimeline = computed<ChatItem[]>(() => {
    const coord = this.activeCoordinate();
    if (!coord) {
      return [];
    }
    return this.graph.getProjectionItems(coord);
  });

  /** Only the post-fork turns authored inside the Aside lane (excluding inherited parent history) */
  public asideChatItems = computed<ChatItem[]>(() => {
    const items = this.fullTimeline();
    const forkId = this.forkPointId();
    if (!forkId) {
      return items;
    }
    const forkIdx = items.findIndex((item) => item.id === forkId);
    return forkIdx >= 0 ? items.slice(forkIdx + 1) : items;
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

  public openDrawer(forkPoint?: string): void {
    if (forkPoint !== undefined) {
      this.forkPointId.set(forkPoint || null);
    }
    this.asideError.set(null);
    this.isDrawerOpen.set(true);
    this.uiSettings?.dismissAsideHint();
  }

  public closeDrawer(): void {
    this.isDrawerOpen.set(false);
  }

  public onAsideStarted(asideBranch: string, forkPoint: string): void {
    this.activeAsideBranch.set(asideBranch || null);
    this.forkPointId.set(forkPoint || null);
    this.isStartingAside.set(false);
    this.asideError.set(null);
    this.isDrawerOpen.set(true);
    this.uiSettings?.dismissAsideHint();
  }

  public markAsideIdle(): void {
    this.isStartingAside.set(false);
    this.isAsideTurnRunning.set(false);
    this.isRejoining.set(false);
    this.asideActivityMessage.set('');
  }

  public completeRejoin(): void {
    this.markAsideIdle();
    this.asideError.set(null);
    this.activeAsideBranch.set(null);
    this.forkPointId.set(null);
    this.isDrawerOpen.set(false);
  }

  public clearSession(): void {
    this.markAsideIdle();
    this.asideError.set(null);
    this.activeAsideBranch.set(null);
    this.forkPointId.set(null);
    this.isDrawerOpen.set(false);
    this.selectedRejoinMode.set(this.uiSettings?.defaultAsideRejoinMode() ?? 'splice');
  }
}