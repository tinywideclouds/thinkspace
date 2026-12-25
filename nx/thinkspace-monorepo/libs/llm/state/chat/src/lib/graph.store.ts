import { Injectable, signal } from '@angular/core';
import {
  ChatItem,
  FlowExecutionChatItem,
  ProjectionCoordinate,
  TimelineStreamEntry,
} from '@org/llm-domain-chat';

export type ProjectionKey = `${string}:${string}:${string}`;

export interface ProjectionSegment {
  id: string;
  nodeIds: string[];
  hasEarlierGap: boolean;
}

export interface ProjectionViewState {
  segments: ProjectionSegment[];
  hasTrailingGap: boolean;
}

type NodeMap = Map<string, ChatItem>;
type FlatProjectionMap = Map<ProjectionKey, string[]>;
type SegmentedProjectionMap = Map<ProjectionKey, ProjectionViewState>;
type FlowNodeIndexMap = Map<string, string>;
type ReadonlyStringSet = ReadonlySet<string>;

function dedupeOrdered(ids: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const id of ids) {
    if (id && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

function normalizeSegments(segments: ProjectionSegment[]): ProjectionSegment[] {
  const nonEmpty = segments
    .map((seg) => ({
      ...seg,
      nodeIds: dedupeOrdered(seg.nodeIds),
    }))
    .filter((seg) => seg.nodeIds.length > 0);

  if (nonEmpty.length <= 1) {
    return nonEmpty;
  }

  nonEmpty.sort((a, b) => a.nodeIds[0].localeCompare(b.nodeIds[0]));

  const merged: ProjectionSegment[] = [];
  for (const seg of nonEmpty) {
    if (merged.length === 0) {
      merged.push({ ...seg, nodeIds: [...seg.nodeIds] });
      continue;
    }

    const prev = merged[merged.length - 1];
    const prevSet = new Set(prev.nodeIds);
    const overlaps = seg.nodeIds.some((id) => prevSet.has(id));

    if (overlaps || !seg.hasEarlierGap) {
      const combined = dedupeOrdered([...prev.nodeIds, ...seg.nodeIds]).sort((a, b) =>
        a.localeCompare(b)
      );
      prev.nodeIds = combined;
    } else {
      merged.push({ ...seg, nodeIds: [...seg.nodeIds] });
    }
  }

  return merged;
}

function flattenSegments(segments: ProjectionSegment[]): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const seg of segments) {
    for (const id of seg.nodeIds) {
      if (!seen.has(id)) {
        seen.add(id);
        out.push(id);
      }
    }
  }
  return out;
}

@Injectable({ providedIn: 'root' })
export class GraphStore {
  public nodes = signal<NodeMap>(new Map());
  public projections = signal<FlatProjectionMap>(new Map());
  public projectionViews = signal<SegmentedProjectionMap>(new Map());
  public flowNodeIds = signal<FlowNodeIndexMap>(new Map());

  public static makeKey(c: ProjectionCoordinate): ProjectionKey {
    return `${c.spaceId}:${c.chatId}:${c.projectionId}`;
  }

  public getFlowNode(flowId: string): FlowExecutionChatItem | null {
    if (!flowId) {
      return null;
    }
    const nodeId = this.flowNodeIds().get(flowId);
    if (!nodeId) {
      return null;
    }
    const item = this.nodes().get(nodeId);
    return item && item.type === 'flow_execution' ? item : null;
  }

  private commitProjectionState(key: ProjectionKey, state: ProjectionViewState): void {
    const normalized = normalizeSegments(state.segments);
    const nextState: ProjectionViewState = {
      segments: normalized,
      hasTrailingGap: state.hasTrailingGap && normalized.length > 0,
    };

    this.projectionViews.update((map) => {
      const next: SegmentedProjectionMap = new Map(map);
      next.set(key, nextState);
      return next;
    });

    const flatIds = flattenSegments(normalized);
    this.projections.update((map) => {
      const next: FlatProjectionMap = new Map(map);
      next.set(key, flatIds);
      return next;
    });
  }

  public getProjectionItems(coordinate: ProjectionCoordinate): ChatItem[] {
    const key = GraphStore.makeKey(coordinate);
    const pointers = this.projections().get(key) || [];
    const cache = this.nodes();
    return pointers
      .map((id) => cache.get(id))
      .filter((node): node is ChatItem => node !== undefined && !node.tombstoned);
  }

  public getProjectionStreamEntries(coordinate: ProjectionCoordinate): TimelineStreamEntry[] {
    const key = GraphStore.makeKey(coordinate);
    const view = this.projectionViews().get(key);
    const cache = this.nodes();

    if (!view) {
      const flat = this.projections().get(key) || [];
      return flat
        .map((id) => cache.get(id))
        .filter((node): node is ChatItem => node !== undefined && !node.tombstoned)
        .map((item) => ({ kind: 'item' as const, item }));
    }

    const out: TimelineStreamEntry[] = [];
    let prevLastVisibleId = '';

    for (let sIdx = 0; sIdx < view.segments.length; sIdx++) {
      const seg = view.segments[sIdx];
      const visibleItems = seg.nodeIds
        .map((id) => cache.get(id))
        .filter((node): node is ChatItem => node !== undefined && !node.tombstoned);

      if (visibleItems.length === 0) {
        continue;
      }

      if (sIdx > 0 && seg.hasEarlierGap && prevLastVisibleId) {
        const firstId = visibleItems[0].id;
        out.push({
          kind: 'timeline_gap',
          id: `gap:${prevLastVisibleId}:${firstId}`,
          afterEventId: prevLastVisibleId,
          beforeEventId: firstId,
        });
      }

      for (const item of visibleItems) {
        out.push({ kind: 'item', item });
      }
      prevLastVisibleId = visibleItems[visibleItems.length - 1].id;
    }

    if (view.hasTrailingGap && prevLastVisibleId) {
      out.push({
        kind: 'timeline_gap',
        id: `gap:${prevLastVisibleId}:tail`,
        afterEventId: prevLastVisibleId,
        beforeEventId: '',
        isTrailing: true,
      });
    }

    return out;
  }

  public upsert(events: ChatItem[]): void {
    if (events.length === 0) {
      return;
    }

    const flowUpdates: Array<[string, string]> = [];
    this.nodes.update((map) => {
      const next: NodeMap = new Map(map);
      for (const ev of events) {
        next.set(ev.id, ev);
        if (ev.type === 'flow_execution' && ev.flowId) {
          flowUpdates.push([ev.flowId, ev.id]);
        }
      }
      return next;
    });

    if (flowUpdates.length > 0) {
      this.flowNodeIds.update((index) => {
        let mutated = false;
        const next: FlowNodeIndexMap = new Map(index);
        for (const [flowId, nodeId] of flowUpdates) {
          if (next.get(flowId) !== nodeId) {
            next.set(flowId, nodeId);
            mutated = true;
          }
        }
        return mutated ? next : index;
      });
    }
  }

  public patchNodeMetadata(nodeId: string, patch: Record<string, string>): void {
    this.nodes.update((map) => {
      const existing = map.get(nodeId);
      if (!existing) return map;
      const next: NodeMap = new Map(map);
      const mergedMeta: Record<string, string> = { ...(existing.metadata || {}) };
      for (const [k, v] of Object.entries(patch)) {
        if (v === '') {
          delete mergedMeta[k];
        } else {
          mergedMeta[k] = v;
        }
      }
      next.set(nodeId, { ...existing, metadata: mergedMeta });
      return next;
    });
  }

  public resetProjection(
    coordinate: ProjectionCoordinate,
    nodeIds: string[],
    hasEarlierGap = false
  ): void {
    const key = GraphStore.makeKey(coordinate);
    const clean = dedupeOrdered(nodeIds);
    const segments: ProjectionSegment[] =
      clean.length > 0
        ? [{ id: `seg-${clean[0]}`, nodeIds: clean, hasEarlierGap }]
        : [];
    this.commitProjectionState(key, { segments, hasTrailingGap: false });
  }

  /**
   * Replaces a projection's base history window with `snapshotNodeIds` while preserving any
   * live-streamed nodes already present on `coordinate` that are causally newer than the
   * snapshot's tail UUIDv7 (preventing late `sync_history` frames from erasing in-flight turns).
   */
  public hydrateProjection(
    coordinate: ProjectionCoordinate,
    snapshotNodeIds: string[],
    hasEarlierGap = false
  ): void {
    const key = GraphStore.makeKey(coordinate);
    const cleanSnapshot = dedupeOrdered(snapshotNodeIds);
    const existingIds = this.projections().get(key) || [];

    if (existingIds.length === 0) {
      this.resetProjection(coordinate, cleanSnapshot, hasEarlierGap);
      return;
    }

    if (cleanSnapshot.length === 0) {
      this.resetProjection(coordinate, existingIds, false);
      return;
    }

    const snapshotSet = new Set(cleanSnapshot);
    let maxSnapshotUuidV7 = '';
    const uuidV7Pattern =
      /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

    for (const id of cleanSnapshot) {
      if (uuidV7Pattern.test(id) && id.toLowerCase() > maxSnapshotUuidV7) {
        maxSnapshotUuidV7 = id.toLowerCase();
      }
    }

    const newerTailIds = existingIds.filter((existingId) => {
      if (!existingId || snapshotSet.has(existingId)) {
        return false;
      }
      if (!maxSnapshotUuidV7) {
        return true;
      }
      if (uuidV7Pattern.test(existingId)) {
        return existingId.toLowerCase() > maxSnapshotUuidV7;
      }
      return false;
    });

    this.resetProjection(
      coordinate,
      newerTailIds.length > 0 ? [...cleanSnapshot, ...newerTailIds] : cleanSnapshot,
      hasEarlierGap
    );
  }

  public prependToProjection(
    coordinate: ProjectionCoordinate,
    olderNodeIds: string[],
    hasMoreBefore = false
  ): void {
    const key = GraphStore.makeKey(coordinate);
    const currentView = this.projectionViews().get(key);
    const cleanOlder = dedupeOrdered(olderNodeIds);

    if (!currentView || currentView.segments.length === 0) {
      this.resetProjection(coordinate, cleanOlder, hasMoreBefore);
      return;
    }

    const nextSegments = currentView.segments.map((seg, idx) => {
      if (idx !== 0) return seg;
      const currentSet = new Set(seg.nodeIds);
      const uniqueOlder = cleanOlder.filter((id) => !currentSet.has(id));
      return {
        ...seg,
        nodeIds: [...uniqueOlder, ...seg.nodeIds],
        hasEarlierGap: hasMoreBefore,
      };
    });

    this.commitProjectionState(key, {
      segments: nextSegments,
      hasTrailingGap: currentView.hasTrailingGap,
    });
  }

  public appendToProjection(coordinate: ProjectionCoordinate, nodeIds: string[]): void {
    const key = GraphStore.makeKey(coordinate);
    const currentView = this.projectionViews().get(key);
    const cleanNew = dedupeOrdered(nodeIds);
    if (cleanNew.length === 0) return;

    if (!currentView || currentView.segments.length === 0) {
      this.resetProjection(coordinate, cleanNew, false);
      return;
    }

    if (currentView.hasTrailingGap) {
      this.commitProjectionState(key, {
        segments: [
          ...currentView.segments,
          { id: `seg-tail-${cleanNew[0]}`, nodeIds: cleanNew, hasEarlierGap: true },
        ],
        hasTrailingGap: false,
      });
      return;
    }

    const lastIdx = currentView.segments.length - 1;
    const nextSegments = currentView.segments.map((seg, idx) =>
      idx === lastIdx
        ? { ...seg, nodeIds: dedupeOrdered([...seg.nodeIds, ...cleanNew]) }
        : seg
    );

    this.commitProjectionState(key, {
      segments: nextSegments,
      hasTrailingGap: false,
    });
  }

  public upsertIslandSegment(
    coordinate: ProjectionCoordinate,
    islandNodeIds: string[],
    hasEarlierGap = true
  ): void {
    const clean = dedupeOrdered(islandNodeIds).sort((a, b) => a.localeCompare(b));
    if (clean.length === 0) return;

    const key = GraphStore.makeKey(coordinate);
    const currentView = this.projectionViews().get(key) ?? {
      segments: [],
      hasTrailingGap: false,
    };

    const nextSegments: ProjectionSegment[] = [
      ...currentView.segments,
      {
        id: `seg-island-${clean[0]}`,
        nodeIds: clean,
        hasEarlierGap,
      },
    ];

    this.commitProjectionState(key, {
      segments: nextSegments,
      hasTrailingGap: currentView.hasTrailingGap,
    });
  }

  public resolveGapBefore(
    coordinate: ProjectionCoordinate,
    beforeEventId: string,
    fetchedNodeIds: string[],
    sealed: boolean
  ): void {
    const key = GraphStore.makeKey(coordinate);
    const currentView = this.projectionViews().get(key);
    if (!currentView || currentView.segments.length === 0) return;

    const cleanFetched = dedupeOrdered(fetchedNodeIds).sort((a, b) => a.localeCompare(b));
    const nextSegments = currentView.segments.map((seg) => {
      if (seg.nodeIds[0] !== beforeEventId) {
        return seg;
      }
      const existingSet = new Set(seg.nodeIds);
      const prependIds = cleanFetched.filter((id) => !existingSet.has(id));
      return {
        ...seg,
        nodeIds: [...prependIds, ...seg.nodeIds],
        hasEarlierGap: !sealed,
      };
    });

    this.commitProjectionState(key, {
      segments: nextSegments,
      hasTrailingGap: currentView.hasTrailingGap,
    });
  }

  public evictDistantBlocks(params: {
    coordinate: ProjectionCoordinate;
    anchorEventId: string | null;
    residentBlocks: number;
    bufferBlocks: number;
    pinnedUiIds?: ReadonlyStringSet;
    protectedProjectionKeys?: ReadonlyStringSet;
  }): boolean {
    const {
      coordinate,
      anchorEventId,
      residentBlocks,
      bufferBlocks,
      pinnedUiIds,
      protectedProjectionKeys,
    } = params;

    const key = GraphStore.makeKey(coordinate);
    const currentView = this.projectionViews().get(key);
    if (!currentView || currentView.segments.length === 0) {
      return false;
    }

    const flatIds = flattenSegments(currentView.segments);
    const maxBeforeEvict = Math.max(10, residentBlocks + bufferBlocks);
    if (flatIds.length <= maxBeforeEvict) {
      return false;
    }

    const cache = this.nodes();
    const anchorIdx = anchorEventId ? flatIds.indexOf(anchorEventId) : flatIds.length - 1;
    const resolvedAnchor = anchorIdx >= 0 ? anchorIdx : flatIds.length - 1;

    const halfWindow = Math.floor(residentBlocks / 2);
    let winStart = Math.max(0, resolvedAnchor - halfWindow);
    let winEnd = winStart + residentBlocks;
    if (winEnd > flatIds.length) {
      winEnd = flatIds.length;
      winStart = Math.max(0, winEnd - residentBlocks);
    }

    if (winStart > 0 && cache.get(flatIds[winStart])?.type === 'model') {
      winStart--;
    }
    if (winEnd < flatIds.length && cache.get(flatIds[winEnd - 1])?.type === 'prompt') {
      winEnd++;
    }

    const retainedIds = new Set<string>(flatIds.slice(winStart, winEnd));

    for (let i = 0; i < flatIds.length; i++) {
      const id = flatIds[i];
      const item = cache.get(id);
      const isPinned =
        Boolean(pinnedUiIds?.has(id)) ||
        item?.metadata?.['pinned_ui'] === 'true' ||
        item?.metadata?.['pinned_context'] === 'true';

      if (isPinned) {
        retainedIds.add(id);
        if (item?.type === 'prompt' && i + 1 < flatIds.length) {
          const nextItem = cache.get(flatIds[i + 1]);
          if (nextItem && nextItem.type !== 'prompt') {
            retainedIds.add(flatIds[i + 1]);
          }
        } else if (item && item.type !== 'prompt' && i > 0) {
          const prevItem = cache.get(flatIds[i - 1]);
          if (prevItem?.type === 'prompt') {
            retainedIds.add(flatIds[i - 1]);
          }
        }
      }
    }

    if (retainedIds.size === flatIds.length) {
      return false;
    }

    const rebuiltSegments: ProjectionSegment[] = [];
    let currentRun: string[] = [];
    let runHadEarlierGap = currentView.segments[0]?.hasEarlierGap ?? false;
    let droppedSinceLastRun = false;

    const segStartGapMap = new Map<string, boolean>();
    for (const seg of currentView.segments) {
      if (seg.nodeIds.length > 0) {
        segStartGapMap.set(seg.nodeIds[0], seg.hasEarlierGap);
      }
    }

    for (let i = 0; i < flatIds.length; i++) {
      const id = flatIds[i];
      const hadExistingBoundaryGap = i > 0 && segStartGapMap.get(id) === true;

      if (retainedIds.has(id)) {
        if (currentRun.length > 0 && hadExistingBoundaryGap) {
          rebuiltSegments.push({
            id: `seg-${currentRun[0]}`,
            nodeIds: currentRun,
            hasEarlierGap: runHadEarlierGap,
          });
          currentRun = [id];
          runHadEarlierGap = true;
          droppedSinceLastRun = false;
        } else {
          if (currentRun.length === 0) {
            runHadEarlierGap =
              (i === 0 ? (segStartGapMap.get(id) ?? false) : false) ||
              droppedSinceLastRun ||
              hadExistingBoundaryGap;
          }
          currentRun.push(id);
          droppedSinceLastRun = false;
        }
      } else {
        if (currentRun.length > 0) {
          rebuiltSegments.push({
            id: `seg-${currentRun[0]}`,
            nodeIds: currentRun,
            hasEarlierGap: runHadEarlierGap,
          });
          currentRun = [];
        }
        droppedSinceLastRun = true;
      }
    }

    if (currentRun.length > 0) {
      rebuiltSegments.push({
        id: `seg-${currentRun[0]}`,
        nodeIds: currentRun,
        hasEarlierGap: runHadEarlierGap,
      });
    }

    const tailWasTrimmed = !retainedIds.has(flatIds[flatIds.length - 1]);
    this.commitProjectionState(key, {
      segments: rebuiltSegments,
      hasTrailingGap: currentView.hasTrailingGap || tailWasTrimmed,
    });

    this.gcUnreferencedNodes(pinnedUiIds, protectedProjectionKeys);
    return true;
  }

  public gcUnreferencedNodes(
    pinnedUiIds?: ReadonlyStringSet,
    protectedProjectionKeys?: ReadonlyStringSet
  ): void {
    const referenced = new Set<string>();
    for (const [projKey, ids] of this.projections().entries()) {
      if (protectedProjectionKeys?.has(projKey) || ids.length > 0) {
        for (const id of ids) {
          referenced.add(id);
          const node = this.nodes().get(id);
          const parentId = node?.edges?.['parent_id'];
          if (parentId) {
            referenced.add(parentId);
          }
        }
      }
    }
    if (pinnedUiIds) {
      for (const id of pinnedUiIds) {
        referenced.add(id);
      }
    }

    let survivingNodeIds: Set<string> | null = null;
    this.nodes.update((map) => {
      let mutated = false;
      const next: NodeMap = new Map();
      for (const [id, item] of map.entries()) {
        if (
          referenced.has(id) ||
          item.metadata?.['pinned_ui'] === 'true' ||
          item.metadata?.['pinned_context'] === 'true'
        ) {
          next.set(id, item);
        } else {
          mutated = true;
        }
      }
      if (mutated) {
        survivingNodeIds = new Set(next.keys());
        return next;
      }
      return map;
    });

    if (survivingNodeIds !== null) {
      const retainedSet = survivingNodeIds as Set<string>;
      this.flowNodeIds.update((index) => {
        let mutated = false;
        const next: FlowNodeIndexMap = new Map();
        for (const [flowId, nodeId] of index.entries()) {
          if (retainedSet.has(nodeId)) {
            next.set(flowId, nodeId);
          } else {
            mutated = true;
          }
        }
        return mutated ? next : index;
      });
    }
  }

  public clear(): void {
    this.nodes.set(new Map());
    this.projections.set(new Map());
    this.projectionViews.set(new Map());
    this.flowNodeIds.set(new Map());
  }
}