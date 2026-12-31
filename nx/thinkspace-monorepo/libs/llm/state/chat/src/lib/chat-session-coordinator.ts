import { Injectable, inject } from '@angular/core';
import {
  BatchUpdateEventTagsInput,
  DigestMeta,
  GraphEvent,
  TimelineGapItem,
} from '@org/llm-domain-chat';
import { ChatApiService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { AsideStore } from './aside.store';
import { CognitiveStore } from './cognitive.store';
import { GraphStore } from './graph.store';
import { TimelineStore } from './timeline.store';
import { UiSettingsService } from './ui-settings.service';

@Injectable({ providedIn: 'root' })
export class ChatSessionCoordinator {
  private chatApi = inject(ChatApiService);
  private workspace = inject(ThinkspaceStateService);
  private timeline = inject(TimelineStore);
  private aside = inject(AsideStore);
  private cognitive = inject(CognitiveStore);
  private graphStore = inject(GraphStore);
  private uiSettings = inject(UiSettingsService);

  public async loadPreviousDigests(): Promise<DigestMeta[]> {
    if (this.cognitive.isLoadingMoreDigests()) {
      return [];
    }
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const cursor = this.cognitive.oldestDigestCursor();
    if (!spaceId || !chatId || !cursor) {
      return [];
    }

    const limit = this.uiSettings.digestLimit();
    this.cognitive.isLoadingMoreDigests.set(true);
    try {
      const mapped = await this.chatApi.getDigests(spaceId, chatId, cursor, limit, 'main');
      this.cognitive.upsertDigests(mapped);
      this.cognitive.hasMoreDigests.set(mapped.length >= limit);
      return mapped;
    } catch (error) {
      console.error('[ChatSessionCoordinator] Failed loading previous digests', error);
      return [];
    } finally {
      this.cognitive.isLoadingMoreDigests.set(false);
    }
  }

  public async jumpToDigest(digestId: string): Promise<boolean> {
    const digest = this.cognitive.activeDigests()[digestId];
    const eventIds = digest?.summarizedEvents ?? [];
    if (eventIds.length === 0) {
      return false;
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.timeline.activeProjectionId() || 'main';
    if (!spaceId || !chatId) {
      return false;
    }

    const coordinate = { spaceId, chatId, projectionId };
    const key = GraphStore.makeKey(coordinate);
    const mountedSet = new Set(this.graphStore.projections().get(key) || []);
    const firstId = eventIds[0];

    if (mountedSet.has(firstId)) {
      this.timeline.requestScrollToEvent(firstId, eventIds);
      this.timeline.reportViewportAnchor(
        firstId,
        this.cognitive.pinnedTurnUiIds(),
        true,
        this.aside.protectedProjectionKeys()
      );
      return true;
    }

    if (!this.uiSettings.digestClickLoadsBlocks()) {
      return false;
    }

    this.cognitive.loadingDigestIds.update((set) => new Set(set).add(digestId));
    try {
      const cache = this.graphStore.nodes();
      const missingIds = eventIds.filter((id) => id && !cache.has(id));

      if (missingIds.length > 0) {
        const mappedItems = await this.chatApi.getEventsByIds(spaceId, chatId, missingIds);
        if (mappedItems.length > 0) {
          this.graphStore.upsert(mappedItems);
          this.aside.hydrateTopologyEvents(mappedItems);
        }
      }

      const chapters = this.cognitive.digestChapters();
      const isVeryFirstDigest =
        chapters.length > 0 &&
        chapters[0].id === digestId &&
        !this.cognitive.hasMoreDigests();

      this.graphStore.upsertIslandSegment(coordinate, eventIds, !isVeryFirstDigest);
      this.timeline.reportViewportAnchor(
        firstId,
        this.cognitive.pinnedTurnUiIds(),
        true,
        this.aside.protectedProjectionKeys()
      );
      this.timeline.requestScrollToEvent(firstId, eventIds);
      return true;
    } catch (error) {
      console.error(`[ChatSessionCoordinator] Failed jumping to digest ${digestId}`, error);
      return false;
    } finally {
      this.cognitive.loadingDigestIds.update((set) => {
        const next = new Set(set);
        next.delete(digestId);
        return next;
      });
    }
  }

  public async fillTimelineGap(gap: TimelineGapItem): Promise<void> {
    if (gap.isTrailing || !gap.beforeEventId) {
      return;
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const projectionId = this.timeline.activeProjectionId() || 'main';
    if (!spaceId || !chatId) return;

    const pageSize = this.uiSettings.pagination().size || 20;

    try {
      const mapped = await this.chatApi.getEventsWindow(
        spaceId,
        chatId,
        gap.beforeEventId,
        pageSize,
        gap.afterEventId || undefined
      );

      if (mapped.length > 0) {
        this.graphStore.upsert(mapped);
        this.aside.hydrateTopologyEvents(mapped);
      }

      const sealed = mapped.length < pageSize;
      this.graphStore.resolveGapBefore(
        { spaceId, chatId, projectionId },
        gap.beforeEventId,
        mapped.map((m) => m.id),
        sealed
      );
    } catch (error) {
      console.error('[ChatSessionCoordinator] Failed filling timeline gap', error);
    }
  }

  public async tombstoneTurns(eventIds: string[]): Promise<void> {
    const cleanIds = eventIds.filter(Boolean);
    if (cleanIds.length === 0) return;

    this.markNodesHiddenLocally(cleanIds);

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    await Promise.all(
      cleanIds.map((id) =>
        this.chatApi
          .tombstoneEvent(spaceId, chatId, id)
          .catch((err) =>
            console.error(`[ChatSessionCoordinator] Failed tombstoning event ${id}`, err)
          )
      )
    );
  }

  public async detachTurns(eventIds: string[], reason = 'Detached from timeline'): Promise<void> {
    const cleanIds = eventIds.filter(Boolean);
    if (cleanIds.length === 0) return;

    this.markNodesHiddenLocally(cleanIds);

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    await Promise.all(
      cleanIds.map((id) =>
        this.chatApi
          .detachEvent(spaceId, chatId, id, reason)
          .catch((err) =>
            console.error(`[ChatSessionCoordinator] Failed detaching event ${id}`, err)
          )
      )
    );
  }

  private markNodesHiddenLocally(eventIds: string[]): void {
    const idSet = new Set(eventIds);
    this.graphStore.nodes.update((map) => {
      const next = new Map(map);
      for (const id of idSet) {
        const existing = next.get(id);
        if (existing) {
          next.set(id, { ...existing, tombstoned: true });
        }
      }
      return next;
    });
  }

  public async setTurnPin(
    eventIds: string[],
    options: { pinUI?: boolean; pinContext?: boolean }
  ): Promise<void> {
    const cleanIds = eventIds.filter(Boolean);
    if (cleanIds.length === 0) return;

    const effectivePinUI = options.pinContext === true ? true : options.pinUI;

    if (effectivePinUI !== undefined) {
      this.cognitive.setTurnUiPin(cleanIds, effectivePinUI);
    }

    const metaPatch: Record<string, string> = {};
    if (effectivePinUI !== undefined) {
      metaPatch['pinned_ui'] = effectivePinUI ? 'true' : '';
    }
    if (options.pinContext !== undefined) {
      metaPatch['pinned_context'] = options.pinContext ? 'true' : '';
    }

    for (const id of cleanIds) {
      this.graphStore.patchNodeMetadata(id, metaPatch);
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    await Promise.all(
      cleanIds.map((id) =>
        this.chatApi
          .pinEvent(spaceId, chatId, id, {
            pinUi: effectivePinUI,
            pinContext: options.pinContext,
          })
          .catch((err) => console.error(`[ChatSessionCoordinator] Failed pinning event ${id}`, err))
      )
    );
  }

  public async setDigestPin(
    digestId: string,
    options: { pinUI?: boolean; pinContext?: boolean }
  ): Promise<void> {
    if (!digestId) return;

    if (options.pinUI !== undefined) {
      this.cognitive.toggleDigestUiPin(digestId, options.pinUI);
    } else if (options.pinContext === true) {
      this.cognitive.toggleDigestUiPin(digestId, true);
    }

    if (options.pinContext === undefined) {
      return;
    }

    const existing = this.cognitive.activeDigests()[digestId];
    if (existing) {
      this.cognitive.upsertDigests([{ ...existing, isSticky: options.pinContext }]);
    }

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId) return;

    try {
      const updated = await this.chatApi.patchDigest(spaceId, chatId, digestId, {
        isSticky: options.pinContext,
      });
      if (updated.id) {
        this.cognitive.upsertDigests([updated]);
      }
    } catch (error) {
      console.error(`[ChatSessionCoordinator] Failed updating sticky digest ${digestId}`, error);
    }
  }

  public async updateDigestTags(
    digestId: string,
    tags: string[],
    replaceTags = true
  ): Promise<DigestMeta | null> {
    if (!digestId) return null;
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId || typeof this.chatApi.patchDigest !== 'function') {
      return null;
    }

    try {
      const updated = await this.chatApi.patchDigest(spaceId, chatId, digestId, {
        tags,
        replaceTags,
      });
      if (updated.id) {
        this.cognitive.upsertDigests([updated]);
      }
      return updated;
    } catch (error) {
      console.error(`[ChatSessionCoordinator] Failed updating tags on digest ${digestId}`, error);
      return null;
    }
  }

  public async batchUpdateTurnTags(
    input: BatchUpdateEventTagsInput
  ): Promise<GraphEvent[]> {
    const cleanIds = (input.eventIds || []).map((id) => id.trim()).filter(Boolean);
    if (cleanIds.length === 0) return [];

    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    if (!spaceId || !chatId || typeof this.chatApi.batchUpdateEventTags !== 'function') {
      return [];
    }

    try {
      const updatedEvents = await this.chatApi.batchUpdateEventTags(spaceId, chatId, {
        ...input,
        eventIds: cleanIds,
      });
      if (updatedEvents.length > 0) {
        this.graphStore.upsert(updatedEvents);
      }
      return updatedEvents;
    } catch (error) {
      console.error('[ChatSessionCoordinator] Failed batch updating event tags', error);
      return [];
    }
  }
}