import {
  computeLayeredDagLayout,
  DagEdge,
  DagLayoutOptions,
  DagLayoutOutput,
  DagNodeInput,
  PositionedDagNode,
} from './dag-layout';
import { buildConnectorPath } from './edge-routing';
import { computeBounds } from './graph.math';

export interface PackedDagLayoutOptions extends DagLayoutOptions {
  componentGapX?: number;
  componentGapY?: number;
  singletonCols?: number;
  targetRowWidth?: number;
}

/**
 * Partitions disconnected subgraphs into weakly connected components, lays out each
 * multi-node component independently via `computeLayeredDagLayout`, groups 1-node
 * islands into compact lane-grouped grids, and shelf-packs all blocks into 2D space.
 */
export function computePackedDagLayout<T = unknown>(
  items: DagNodeInput<T>[],
  options: PackedDagLayoutOptions = {},
): DagLayoutOutput<T> {
  if (items.length <= 1) {
    return computeLayeredDagLayout(items, options);
  }

  const orientation = options.orientation ?? 'TB';
  const defaultW = options.nodeWidth ?? 280;
  const defaultH = options.nodeHeight ?? 116;
  const gapX = options.gapX ?? 44;
  const gapY = options.gapY ?? 56;
  const compGapX = options.componentGapX ?? 110;
  const compGapY = options.componentGapY ?? 110;
  const singletonCols = Math.max(1, options.singletonCols ?? 3);

  const byId = new Map<string, DagNodeInput<T>>(items.map((it) => [it.id, it]));
  const adj = new Map<string, Set<string>>();
  for (const it of items) {
    adj.set(it.id, new Set<string>());
  }
  for (const it of items) {
    for (const pid of it.parentIds ?? []) {
      if (byId.has(pid) && pid !== it.id) {
        adj.get(it.id)!.add(pid);
        adj.get(pid)!.add(it.id);
      }
    }
  }

  const visited = new Set<string>();
  const connectedComponents: DagNodeInput<T>[][] = [];
  const singletonsByLane = new Map<string, DagNodeInput<T>[]>();

  for (const it of items) {
    if (visited.has(it.id)) continue;
    const queue = [it.id];
    visited.add(it.id);
    const comp: DagNodeInput<T>[] = [];

    while (queue.length > 0) {
      const currId = queue.shift()!;
      const node = byId.get(currId)!;
      comp.push(node);
      for (const nb of adj.get(currId) ?? []) {
        if (!visited.has(nb)) {
          visited.add(nb);
          queue.push(nb);
        }
      }
    }

    if (comp.length === 1) {
      const lane = comp[0].laneKey || '';
      const bucket = singletonsByLane.get(lane) ?? [];
      bucket.push(comp[0]);
      singletonsByLane.set(lane, bucket);
    } else {
      connectedComponents.push(comp);
    }
  }

  connectedComponents.sort((a, b) => b.length - a.length);

  interface SubLayoutBlock {
    nodes: PositionedDagNode<T>[];
    edges: DagEdge[];
    width: number;
    height: number;
  }

  const blocks: SubLayoutBlock[] = [];

  for (const comp of connectedComponents) {
    const sub = computeLayeredDagLayout(comp, options);
    const b = computeBounds(
      sub.nodes.map((n) => ({ x: n.x, y: n.y, width: n.width, height: n.height })),
    ) ?? { x: 0, y: 0, width: defaultW, height: defaultH };

    const normNodes = sub.nodes.map((n) => ({
      ...n,
      x: n.x - b.x,
      y: n.y - b.y,
    }));
    blocks.push({
      nodes: normNodes,
      edges: sub.edges,
      width: b.width,
      height: b.height,
    });
  }

  const sortedSingletonLanes = Array.from(singletonsByLane.keys()).sort();
  for (const lane of sortedSingletonLanes) {
    const list = singletonsByLane.get(lane)!;
    const cols = Math.min(singletonCols, Math.ceil(Math.sqrt(list.length)));
    const gridNodes: PositionedDagNode<T>[] = list.map((item, idx) => {
      const col = idx % cols;
      const row = Math.floor(idx / cols);
      const w = item.width ?? defaultW;
      const h = item.height ?? defaultH;
      return {
        id: item.id,
        x: col * (defaultW + gapX),
        y: row * (defaultH + gapY),
        width: w,
        height: h,
        rank: row,
        data: item.data,
      };
    });
    const b = computeBounds(
      gridNodes.map((n) => ({ x: n.x, y: n.y, width: n.width, height: n.height })),
    ) ?? { x: 0, y: 0, width: defaultW, height: defaultH };
    blocks.push({
      nodes: gridNodes,
      edges: [],
      width: b.width,
      height: b.height,
    });
  }

  const totalArea = blocks.reduce(
    (sum, bl) => sum + (bl.width + compGapX) * (bl.height + compGapY),
    0,
  );
  const maxBlockW = Math.max(...blocks.map((bl) => bl.width));
  const targetRowWidth =
    options.targetRowWidth ??
    Math.max(maxBlockW, Math.round(Math.sqrt(totalArea) * 1.35));

  const finalNodes: PositionedDagNode<T>[] = [];
  const finalEdges: DagEdge[] = [];

  let cursorX = 0;
  let cursorY = 0;
  let rowHeight = 0;

  for (const bl of blocks) {
    if (cursorX > 0 && cursorX + bl.width > targetRowWidth) {
      cursorX = 0;
      cursorY += rowHeight + compGapY;
      rowHeight = 0;
    }

    const offsetX = cursorX;
    const offsetY = cursorY;

    const shiftedNodes = bl.nodes.map((n) => ({
      ...n,
      x: n.x + offsetX,
      y: n.y + offsetY,
    }));
    const shiftedById = new Map(shiftedNodes.map((n) => [n.id, n]));

    for (const n of shiftedNodes) {
      finalNodes.push(n);
    }
    for (const e of bl.edges) {
      const src = shiftedById.get(e.sourceId);
      const dst = shiftedById.get(e.targetId);
      finalEdges.push(
        src && dst
          ? { ...e, pathData: buildConnectorPath(src, dst, orientation) }
          : e,
      );
    }

    cursorX += bl.width + compGapX;
    if (bl.height > rowHeight) {
      rowHeight = bl.height;
    }
  }

  return { nodes: finalNodes, edges: finalEdges };
}