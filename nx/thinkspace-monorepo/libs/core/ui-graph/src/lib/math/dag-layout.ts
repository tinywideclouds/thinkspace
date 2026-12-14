import { buildConnectorPath, EdgeOrientation } from './edge-routing';

export interface DagNodeInput<T = unknown> {
  id: string;
  parentIds?: string[];
  laneKey?: string;
  width?: number;
  height?: number;
  dashedEdge?: boolean;
  edgeStroke?: string;
  edgeStrokeWidth?: number;
  data: T;
}

export interface PositionedDagNode<T = unknown> {
  id: string;
  x: number;
  y: number;
  width: number;
  height: number;
  rank: number;
  data: T;
}

export interface DagEdge {
  id: string;
  sourceId: string;
  targetId: string;
  pathData: string;
  dashed?: boolean;
  stroke?: string;
  strokeWidth?: number;
}

export interface DagLayoutOptions {
  orientation?: EdgeOrientation;
  nodeWidth?: number;
  nodeHeight?: number;
  gapX?: number;
  gapY?: number;
}

export interface DagLayoutOutput<T = unknown> {
  nodes: PositionedDagNode<T>[];
  edges: DagEdge[];
}

export function computeLayeredDagLayout<T = unknown>(
  items: DagNodeInput<T>[],
  options: DagLayoutOptions = {},
): DagLayoutOutput<T> {
  if (items.length === 0) {
    return { nodes: [], edges: [] };
  }

  const orientation = options.orientation ?? 'TB';
  const defaultW = options.nodeWidth ?? 280;
  const defaultH = options.nodeHeight ?? 116;
  const gapX = options.gapX ?? 50;
  const gapY = options.gapY ?? 80;

  const byId = new Map<string, DagNodeInput<T>>(items.map((n) => [n.id, n]));
  const childrenMap = new Map<string, string[]>();
  const parentsMap = new Map<string, string[]>();

  for (const item of items) {
    const validParents = (item.parentIds ?? []).filter((pid) => byId.has(pid));
    parentsMap.set(item.id, validParents);
    for (const pid of validParents) {
      const list = childrenMap.get(pid) ?? [];
      list.push(item.id);
      childrenMap.set(pid, list);
    }
  }

  const rankMap = new Map<string, number>();
  const visiting = new Set<string>();

  const computeRank = (id: string): number => {
    const cached = rankMap.get(id);
    if (cached !== undefined) return cached;
    if (visiting.has(id)) return 0;

    visiting.add(id);
    const parents = parentsMap.get(id) ?? [];
    const rank =
      parents.length > 0
        ? Math.max(...parents.map((pid) => computeRank(pid))) + 1
        : 0;
    visiting.delete(id);
    rankMap.set(id, rank);
    return rank;
  };

  for (const item of items) {
    computeRank(item.id);
  }

  const layers = new Map<number, DagNodeInput<T>[]>();
  let maxRank = 0;
  for (const item of items) {
    const r = rankMap.get(item.id) ?? 0;
    if (r > maxRank) maxRank = r;
    const group = layers.get(r) ?? [];
    group.push(item);
    layers.set(r, group);
  }

  const getCrossSize = (item: DagNodeInput<T>): number =>
    orientation === 'LR' ? (item.height ?? defaultH) : (item.width ?? defaultW);
  const getRankSize = (item: DagNodeInput<T>): number =>
    orientation === 'LR' ? (item.width ?? defaultW) : (item.height ?? defaultH);
  const crossGap = orientation === 'LR' ? gapY : gapX;
  const rankGap = orientation === 'LR' ? gapX : gapY;

  const crossPosMap = new Map<string, number>();

  for (let r = 0; r <= maxRank; r++) {
    const layerItems = layers.get(r) ?? [];
    const desired = layerItems.map((item, idx) => {
      const itemSize = getCrossSize(item);
      const parents = parentsMap.get(item.id) ?? [];
      const parentCenters = parents
        .map((pid) => {
          const pPos = crossPosMap.get(pid);
          const pItem = byId.get(pid);
          return pPos !== undefined && pItem !== undefined
            ? pPos + getCrossSize(pItem) / 2
            : undefined;
        })
        .filter((v): v is number => v !== undefined);

      const fallbackSpan = itemSize + crossGap;
      const targetPos =
        parentCenters.length > 0
          ? parentCenters.reduce((sum, v) => sum + v, 0) / parentCenters.length -
            itemSize / 2
          : idx * fallbackSpan;

      return {
        item,
        targetPos,
        lane: item.laneKey ?? '',
        idx,
      };
    });

    desired.sort((a, b) => {
      if (Math.abs(a.targetPos - b.targetPos) > 1) {
        return a.targetPos - b.targetPos;
      }
      if (a.lane !== b.lane) return a.lane.localeCompare(b.lane);
      return a.idx - b.idx;
    });

    const placed: { id: string; pos: number; size: number }[] = [];
    let minAllowed = -Infinity;

    for (const entry of desired) {
      const size = getCrossSize(entry.item);
      const pos = Math.max(entry.targetPos, minAllowed);
      placed.push({ id: entry.item.id, pos, size });
      minAllowed = pos + size + crossGap;
    }

    if (placed.length > 0) {
      const avgDesired =
        desired.reduce((s, d) => s + d.targetPos, 0) / desired.length;
      const avgActual = placed.reduce((s, p) => s + p.pos, 0) / placed.length;
      const shift = avgDesired - avgActual;
      for (const p of placed) {
        crossPosMap.set(p.id, p.pos + shift);
      }
    }
  }

  for (let r = maxRank - 1; r >= 0; r--) {
    const layerItems = layers.get(r) ?? [];
    if (layerItems.length === 1) {
      const sole = layerItems[0];
      const soleSize = getCrossSize(sole);
      const children = childrenMap.get(sole.id) ?? [];
      if (children.length > 1) {
        const childCenters = children
          .map((cid) => {
            const cPos = crossPosMap.get(cid);
            const cItem = byId.get(cid);
            return cPos !== undefined && cItem !== undefined
              ? cPos + getCrossSize(cItem) / 2
              : undefined;
          })
          .filter((v): v is number => v !== undefined);
        if (childCenters.length > 1) {
          const minCenter = Math.min(...childCenters);
          const maxCenter = Math.max(...childCenters);
          crossPosMap.set(sole.id, (minCenter + maxCenter) / 2 - soleSize / 2);
        }
      }
    }
  }

  const rankOffsetByLevel = new Map<number, number>();
  let runningRankCoord = 0;
  for (let r = 0; r <= maxRank; r++) {
    rankOffsetByLevel.set(r, runningRankCoord);
    const layerItems = layers.get(r) ?? [];
    const maxLevelExtent = layerItems.reduce(
      (maxExt, item) => Math.max(maxExt, getRankSize(item)),
      orientation === 'LR' ? defaultW : defaultH,
    );
    runningRankCoord += maxLevelExtent + rankGap;
  }

  const allCrossCoords = Array.from(crossPosMap.values());
  const minCross = allCrossCoords.length > 0 ? Math.min(...allCrossCoords) : 0;

  const positionedNodes: PositionedDagNode<T>[] = items.map((item) => {
    const r = rankMap.get(item.id) ?? 0;
    const width = item.width ?? defaultW;
    const height = item.height ?? defaultH;
    const rankCoord = rankOffsetByLevel.get(r) ?? 0;
    const crossCoord = (crossPosMap.get(item.id) ?? 0) - minCross;

    return {
      id: item.id,
      x: orientation === 'LR' ? rankCoord : crossCoord,
      y: orientation === 'LR' ? crossCoord : rankCoord,
      width,
      height,
      rank: r,
      data: item.data,
    };
  });

  const nodeBoundsById = new Map(positionedNodes.map((n) => [n.id, n]));
  const edges: DagEdge[] = [];

  for (const node of positionedNodes) {
    const inputItem = byId.get(node.id);
    const parents = parentsMap.get(node.id) ?? [];
    for (const pid of parents) {
      const parent = nodeBoundsById.get(pid);
      if (parent) {
        edges.push({
          id: `${pid}->${node.id}`,
          sourceId: pid,
          targetId: node.id,
          pathData: buildConnectorPath(parent, node, orientation),
          dashed: inputItem?.dashedEdge,
          ...(inputItem?.edgeStroke ? { stroke: inputItem.edgeStroke } : {}),
          ...(inputItem?.edgeStrokeWidth !== undefined
            ? { strokeWidth: inputItem.edgeStrokeWidth }
            : {}),
        });
      }
    }
  }

  return { nodes: positionedNodes, edges };
}