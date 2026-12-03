import { Injectable, computed, inject, signal } from '@angular/core';
import { GraphStore } from './graph.store';
import { ChatItem, TimelineStreamEntry } from './chat.models';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { UiSettingsService } from './ui-settings.service';
import { ProjectionCoordinate } from '@org/llm-core-facade';

export interface ScrollToEventRequest {
  eventId: string;
  highlightIds: string[];
  nonce: number;
}

@Injectable({ providedIn: 'root' })
export class TimelineStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private uiSettings = inject(UiSettingsService, { optional: true });

  public isLoadingHistory = signal<boolean>(false);
  public activeProjectionId = signal<string>('main');

  public nextCursor = signal<string>('');
  public hasMore = signal<boolean>(false);

  public scrollTargetRequest = signal<ScrollToEventRequest | null>(null);
  private lastEvictionAnchorIndex = -1;
  private scrollNonce = 0;

  public coreChat = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeProjectionId();

    if (!spaceId || !chatId || !projectionId) return [];

    const key = GraphStore.makeKey({ spaceId, chatId, projectionId });
    const pointers = this.graph.projections().get(key) || [];
    const cache = this.graph.nodes();

    return pointers
      .map((id) => cache.get(id))
      .filter((node): node is ChatItem => node !== undefined && !node.tombstoned);
  });

  public timelineEntries = computed<TimelineStreamEntry[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeProjectionId();

    if (!spaceId || !chatId || !projectionId) return [];

    return this.graph.getProjectionStreamEntries({ spaceId, chatId, projectionId });
  });

  public requestScrollToEvent(eventId: string, highlightIds: string[] = [eventId]): void {
    if (!eventId) return;
    this.scrollNonce++;
    this.scrollTargetRequest.set({
      eventId,
      highlightIds,
      nonce: this.scrollNonce,
    });
  }

  /**
   * Tracks viewport movement in turn/block units and only triggers 2-layer DOM eviction
   * after the user has scrolled at least `recheckTurns` away from the last check.
   */
  public reportViewportAnchor(
    anchorEventId: string,
    pinnedUiIds?: ReadonlySet<string>,
    force = false
  ): void {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeProjectionId();
    if (!spaceId || !chatId || !projectionId || !anchorEventId) return;

    const coordinate: ProjectionCoordinate = { spaceId, chatId, projectionId };
    const key = GraphStore.makeKey(coordinate);
    const flatIds = this.graph.projections().get(key) || [];
    const currentIdx = flatIds.indexOf(anchorEventId);
    if (currentIdx < 0) return;

    const evictionCfg = this.uiSettings?.eviction() ?? {
      residentBlocks: 40,
      bufferBlocks: 20,
      recheckTurns: 10,
    };

    const deltaBlocks = Math.abs(currentIdx - this.lastEvictionAnchorIndex);
    // 1 turn ≈ 2 blocks (prompt + model)
    const thresholdBlocks = Math.max(2, evictionCfg.recheckTurns * 2);
    if (!force && this.lastEvictionAnchorIndex >= 0 && deltaBlocks < thresholdBlocks) {
      return;
    }

    this.lastEvictionAnchorIndex = currentIdx;
    const didEvict = this.graph.evictDistantBlocks({
      coordinate,
      anchorEventId,
      residentBlocks: evictionCfg.residentBlocks,
      bufferBlocks: evictionCfg.bufferBlocks,
      pinnedUiIds,
    });

    if (didEvict) {
      const updatedIds = this.graph.projections().get(key) || [];
      this.lastEvictionAnchorIndex = updatedIds.indexOf(anchorEventId);
    }
  }

  public isActiveView(coordinate: ProjectionCoordinate): boolean {
    return (
      this.workspace.activeSpaceId() === coordinate.spaceId &&
      this.workspace.activeChatId() === coordinate.chatId &&
      this.activeProjectionId() === coordinate.projectionId
    );
  }

  public setHistoryMetadata(cursor: string, more: boolean, projectionId: string): void {
    this.nextCursor.set(cursor);
    this.hasMore.set(more);
    this.activeProjectionId.set(projectionId);
    this.lastEvictionAnchorIndex = -1;
  }
}