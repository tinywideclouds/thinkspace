import {
  ChatItem,
  DigestMeta,
  TimelineGapItem,
  deriveDigestHeading,
} from './models';

export type AsideTrackResolution = 'ignored' | 'aside_digest' | 'splice';

export interface Turn {
  id: string;
  leader: ChatItem;
  blocks: ChatItem[];
  tags: string[];
  pinnedUI?: boolean;
  pinnedContext?: boolean;
}

export interface AsideTrackViewModel {
  id: string;
  asideBranch: string;
  forkPointId: string;
  asideTurns: Turn[];
  parallelMainTurns: Turn[];
  isMainRunningHere: boolean;
  mainActivityLabel: string | null;
  isAsideRunning: boolean;
  asideActivityLabel: string | null;
  asideError: string | null;
  isRejoining: boolean;
  isLoadingSubGraph?: boolean;
  expanded: boolean;
  resolution: AsideTrackResolution;
  createdDuringMainTurn: boolean;
  summaryText: string;
  digestId?: string;
}

export interface TrackForkViewModel {
  id: string;
  direction: 'outbound' | 'origin';
  targetTrack: string;
  currentTrack: string;
  forkPointId: string;
  label: string;
}

export type VisibleTimelineBlock =
  | { kind: 'turn'; turn: Turn }
  | { kind: 'gap'; gap: TimelineGapItem }
  | { kind: 'aside_track'; track: AsideTrackViewModel }
  | { kind: 'track_fork'; fork: TrackForkViewModel };

export interface TocDigestEntry {
  digest: DigestMeta;
  heading: string;
  chapterNumber: number | null;
  expanded: boolean;
  loading: boolean;
  pinnedUI: boolean;
  pinnedContext: boolean;
  matchesHud: boolean;
  hoverMatch: boolean;
  turnCount: number;
}

export type EnrichedChatItem = ChatItem & { attachments: ChatItem[] };

export function mergeUniqueStrings(
  a: string[] | undefined,
  b: string[] | undefined
): string[] {
  if (!a?.length && !b?.length) return [];
  return Array.from(new Set([...(a || []), ...(b || [])]));
}

export function resolveInheritedTagsForItem(
  item: ChatItem,
  inheritedTagsMap: ReadonlyMap<string, string[]>
): string[] {
  const direct = inheritedTagsMap.get(item.id);
  const parentId = item.edges?.['parent_id'];
  const fromParent = parentId ? inheritedTagsMap.get(parentId) : undefined;
  return mergeUniqueStrings(direct, fromParent);
}

export function enrichSegmentItems(
  items: ChatItem[],
  inheritedTagsMap: ReadonlyMap<string, string[]>
): EnrichedChatItem[] {
  const modelIds = new Set<string>();
  for (const item of items) {
    if (item.type === 'model') {
      modelIds.add(item.id);
    }
  }

  const attachmentMap = new Map<string, ChatItem[]>();
  const getModelAttachmentParentId = (item: ChatItem): string | undefined => {
    if (item.type !== 'file_delta') {
      return undefined;
    }
    const pid = item.parentId || item.edges?.['parent_id'];
    return pid && modelIds.has(pid) ? pid : undefined;
  };

  for (const item of items) {
    const parentId = getModelAttachmentParentId(item);
    if (parentId) {
      let bucket = attachmentMap.get(parentId);
      if (!bucket) {
        bucket = [];
        attachmentMap.set(parentId, bucket);
      }
      bucket.push(item);
    }
  }

  const enriched: EnrichedChatItem[] = [];
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (
      getModelAttachmentParentId(item) ||
      item.type === 'branch_join' ||
      item.type === 'branch_fork'
    ) {
      continue;
    }

    const mergedItemTags = mergeUniqueStrings(
      item.tags,
      resolveInheritedTagsForItem(item, inheritedTagsMap)
    );

    const enrichedItem: EnrichedChatItem = {
      ...item,
      tags: mergedItemTags,
      attachments: attachmentMap.get(item.id) || [],
    };

    if (enrichedItem.type === 'prompt') {
      for (let k = i + 1; k < items.length; k++) {
        const candidateNext = items[k];
        if (
          candidateNext.type === 'branch_fork' ||
          candidateNext.type === 'branch_join' ||
          getModelAttachmentParentId(candidateNext)
        ) {
          continue;
        }
        if (
          candidateNext.type === 'model' ||
          candidateNext.type === 'system' ||
          candidateNext.type === 'file_delta'
        ) {
          const nextCombined = mergeUniqueStrings(
            candidateNext.tags,
            resolveInheritedTagsForItem(candidateNext, inheritedTagsMap)
          );
          if (nextCombined.length > 0) {
            enrichedItem.tags = mergeUniqueStrings(enrichedItem.tags, nextCombined);
          }
        }
        break;
      }
    }

    enriched.push(enrichedItem);
  }

  return enriched;
}

export function bundleSegmentItemsIntoTurns(
  items: ChatItem[],
  inheritedTagsMap: ReadonlyMap<string, string[]>,
  pinnedUiSet: ReadonlySet<string>
): Turn[] {
  const enriched = enrichSegmentItems(items, inheritedTagsMap);
  const turns: Turn[] = [];
  let currentTurn: Turn | null = null;

  const isNodePinnedContext = (it: ChatItem): boolean =>
    it.metadata?.['pinned_context'] === 'true';
  const isNodePinnedUI = (it: ChatItem): boolean =>
    isNodePinnedContext(it) ||
    it.metadata?.['pinned_ui'] === 'true' ||
    pinnedUiSet.has(it.id);

  for (const item of enriched) {
    if (item.type === 'prompt' || !currentTurn) {
      if (currentTurn) turns.push(currentTurn);
      currentTurn = {
        id: item.id,
        leader: item,
        blocks: [],
        tags: item.tags || [],
        pinnedUI: isNodePinnedUI(item),
        pinnedContext: isNodePinnedContext(item),
      };
    } else {
      currentTurn.blocks.push(item);
      if (item.tags && item.tags.length > 0) {
        currentTurn.tags = mergeUniqueStrings(currentTurn.tags, item.tags);
      }
      if (isNodePinnedUI(item)) currentTurn.pinnedUI = true;
      if (isNodePinnedContext(item)) {
        currentTurn.pinnedContext = true;
        currentTurn.pinnedUI = true;
      }
    }
  }
  if (currentTurn) turns.push(currentTurn);

  for (const turn of turns) {
    if (turn.tags.length === 0) continue;
    turn.leader = {
      ...turn.leader,
      tags: mergeUniqueStrings(turn.leader.tags, turn.tags),
    };
    turn.blocks = turn.blocks.map((block) =>
      block.type === 'model'
        ? { ...block, tags: mergeUniqueStrings(block.tags, turn.tags) }
        : block
    );
  }

  return turns;
}

export function turnContainsEventId(turn: Turn, eventId: string): boolean {
  if (!eventId) return false;
  return (
    turn.id === eventId ||
    turn.leader.id === eventId ||
    turn.blocks.some((b) => b.id === eventId)
  );
}

export function resolveTurnTailNodeId(turn: Turn): string {
  if (turn.blocks.length > 0) {
    return turn.blocks[turn.blocks.length - 1].id;
  }
  return turn.leader.id;
}

export function buildTocDigestEntries(params: {
  chapters: DigestMeta[];
  expandedIds: ReadonlySet<string>;
  loadingIds: ReadonlySet<string>;
  pinnedUiIds: ReadonlySet<string>;
  hudTags: ReadonlySet<string>;
  hoveredTag: string | null;
  hasMoreDigests?: boolean;
}): TocDigestEntry[] {
  if (params.chapters.length === 0) {
    return [];
  }

  const mainChapters = params.chapters.filter((d) => d.kind !== 'aside');
  const assignChapterNumbers = !params.hasMoreDigests;
  let chapterCounter = 0;

  return mainChapters.map((digest) => {
    const turnCount = Math.max(
      0,
      Math.ceil((digest.summarizedEvents?.length ?? 0) / 2)
    );
    const isNumbered =
      assignChapterNumbers && (digest.summarizedEvents?.length ?? 0) > 0;
    const chapterNumber = isNumbered ? ++chapterCounter : null;
    const pinnedContext = Boolean(digest.isSticky);
    const pinnedUI = pinnedContext || params.pinnedUiIds.has(digest.id);
    const tags = digest.tags || [];
    const matchesHud =
      params.hudTags.size > 0 && tags.some((t) => params.hudTags.has(t));
    const hoverMatch = Boolean(params.hoveredTag && tags.includes(params.hoveredTag));

    return {
      digest,
      heading: deriveDigestHeading(digest),
      chapterNumber,
      expanded: params.expandedIds.has(digest.id),
      loading: params.loadingIds.has(digest.id),
      pinnedUI,
      pinnedContext,
      matchesHud,
      hoverMatch,
      turnCount: turnCount || (digest.summarizedEvents?.length ? 1 : 0),
    };
  });
}