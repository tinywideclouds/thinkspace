import { Injectable, computed, inject, signal } from '@angular/core';
import {
  ChatItem,
  ProjectionCoordinate,
  TimelineStreamEntry,
} from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { GraphStore, ProjectionKey } from './graph.store';
import { UiSettingsService } from './ui-settings.service';

export interface ScrollToEventRequest {
  eventId: string;
  highlightIds: string[];
  nonce: number;
}

@Injectable({ providedIn: 'root' })
export class TimelineStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private uiSettings = inject(UiSettingsService);

  public isLoadingHistory = signal<boolean>(false);
  public activeProjectionId = signal<string>('main');

  public nextCursor = signal<string>('');
  public hasMore = signal<boolean>(false);

  public scrollTargetRequest = signal<ScrollToEventRequest | null>(null);
  private lastEvictionAnchorIndex = -1;
  private scrollNonce = 0;

  public compactedNodeIds = computed<ReadonlySet<string>>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeProjectionId();
    if (!spaceId || !chatId || !projectionId) {
      return new Set<string>();
    }

    const key = GraphStore.makeKey({ spaceId, chatId, projectionId });
    const pointers = this.graph.projections().get(key) || [];
    const cache = this.graph.nodes();
    const compacted = new Set<string>();

    for (const id of pointers) {
      const node = cache.get(id);
      if (node && !node.tombstoned && node.type === 'branch_join') {
        for (const targetId of node.compactedNodeIds || []) {
          if (targetId) {
            compacted.add(targetId);
          }
        }
      }
    }
    return compacted;
  });

  public coreChat = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeProjectionId();

    if (!spaceId || !chatId || !projectionId) return [];

    const key = GraphStore.makeKey({ spaceId, chatId, projectionId });
    const pointers = this.graph.projections().get(key) || [];
    const cache = this.graph.nodes();
    const compacted = this.compactedNodeIds();

    return pointers
      .map((id) => cache.get(id))
      .filter(
        (node): node is ChatItem =>
          node !== undefined && !node.tombstoned && !compacted.has(node.id)
      );
  });

  public timelineEntries = computed<TimelineStreamEntry[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.activeProjectionId();

    if (!spaceId || !chatId || !projectionId) return [];

    const compacted = this.compactedNodeIds();
    const rawEntries = this.graph.getProjectionStreamEntries({
      spaceId,
      chatId,
      projectionId,
    });
    if (compacted.size === 0) {
      return rawEntries;
    }
    return rawEntries.filter(
      (entry) => entry.kind !== 'item' || !compacted.has(entry.item.id)
    );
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

  public reportViewportAnchor(
    anchorEventId: string,
    pinnedUiIds?: ReadonlySet<string>,
    force = false,
    protectedProjectionKeys?: ReadonlySet<ProjectionKey>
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

    const evictionCfg = this.uiSettings.eviction();
    const deltaBlocks = Math.abs(currentIdx - this.lastEvictionAnchorIndex);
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
      protectedProjectionKeys,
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