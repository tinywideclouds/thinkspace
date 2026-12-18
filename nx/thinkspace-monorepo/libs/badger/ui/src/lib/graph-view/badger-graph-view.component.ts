import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  input,
  output,
  untracked,
  viewChild,
} from '@angular/core';
import {
  DagEdge,
  DagEdgesComponent,
  DagNodeInput,
  EdgeOrientation,
  GraphCanvasComponent,
  GraphNodeAccent,
  GraphNodeCardComponent,
  GraphNodeDirective,
  PositionedDagNode,
  buildConnectorPath,
  computeBounds,
  computePackedDagLayout,
} from '@org/core-ui-graph';
import {
  BADGER_NODE_HEIGHT,
  BADGER_NODE_WIDTH,
  BadgerGraphLayoutResult,
  BadgerUiGraphNode,
  BadgerUiGraphSnapshot,
  formatBytesCompact,
  resolveBadgerNodeAccent,
} from '../badger-ui.models';

function deriveLaneGroupingKey(node: BadgerUiGraphNode): string {
  const parts = node.key.split(':');
  if (parts.length >= 4) {
    return parts.slice(0, 4).join(':');
  }
  return node.namespace || node.kind;
}

export function buildBadgerGraphLayout(
  snapshot: BadgerUiGraphSnapshot,
  orientation: EdgeOrientation = 'TB',
  selectedKey: string | null = null,
): BadgerGraphLayoutResult {
  const nodes = snapshot?.nodes ?? [];
  if (nodes.length === 0) {
    return { nodes: [], edges: [], bounds: null, orientation };
  }

  const nodeKeys = new Set(nodes.map((n) => n.key));
  const parentsByKey = new Map<string, string[]>();
  const referenceEdges: { sourceKey: string; targetKey: string; id: string }[] =
    [];

  for (const edge of snapshot.edges ?? []) {
    if (!nodeKeys.has(edge.sourceKey) || !nodeKeys.has(edge.targetKey)) {
      continue;
    }
    // Keep dashed reference/summary edges out of DAG ranking & component merging
    // so they don't collapse separate timelines into a spiderweb.
    if (edge.dashed) {
      referenceEdges.push({
        id: edge.id,
        sourceKey: edge.sourceKey,
        targetKey: edge.targetKey,
      });
      continue;
    }
    const list = parentsByKey.get(edge.sourceKey) ?? [];
    if (!list.includes(edge.targetKey)) {
      list.push(edge.targetKey);
    }
    parentsByKey.set(edge.sourceKey, list);
  }

  const dagInputs: DagNodeInput<BadgerUiGraphNode>[] = nodes.map((n) => ({
    id: n.key,
    parentIds: parentsByKey.get(n.key) ?? [],
    laneKey: deriveLaneGroupingKey(n),
    width: BADGER_NODE_WIDTH,
    height: BADGER_NODE_HEIGHT,
    data: n,
  }));

  const dag = computePackedDagLayout(dagInputs, {
    orientation,
    nodeWidth: BADGER_NODE_WIDTH,
    nodeHeight: BADGER_NODE_HEIGHT,
    gapX: orientation === 'LR' ? 68 : 44,
    gapY: orientation === 'LR' ? 32 : 68,
    componentGapX: 120,
    componentGapY: 110,
    singletonCols: 3,
  });

  // Render dashed reference edges only for the currently selected node so they
  // can be inspected on demand without cluttering the full canvas.
  const overlayEdges: DagEdge[] = [];
  if (selectedKey && referenceEdges.length > 0) {
    const positionedById = new Map(dag.nodes.map((n) => [n.id, n]));
    for (const ref of referenceEdges) {
      if (ref.sourceKey !== selectedKey && ref.targetKey !== selectedKey) {
        continue;
      }
      const src = positionedById.get(ref.targetKey);
      const dst = positionedById.get(ref.sourceKey);
      if (src && dst) {
        overlayEdges.push({
          id: `ref:${ref.id}`,
          sourceId: src.id,
          targetId: dst.id,
          pathData: buildConnectorPath(src, dst, orientation),
          dashed: true,
        });
      }
    }
  }

  const bounds = computeBounds(
    dag.nodes.map((n) => ({
      x: n.x,
      y: n.y,
      width: n.width,
      height: n.height,
    })),
  );

  return {
    nodes: dag.nodes,
    edges: [...dag.edges, ...overlayEdges],
    bounds,
    orientation,
  };
}

@Component({
  selector: 'badger-graph-view',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    GraphCanvasComponent,
    DagEdgesComponent,
    GraphNodeCardComponent,
    GraphNodeDirective,
  ],
  host: { class: 'block w-full h-full' },
  templateUrl: './badger-graph-view.component.html',
})
export class BadgerGraphViewComponent {
  public readonly canvasRef = viewChild(GraphCanvasComponent);

  public readonly snapshot = input.required<BadgerUiGraphSnapshot>();
  public readonly selectedKey = input<string | null>(null);
  public readonly orientation = input<EdgeOrientation>('TB');

  public readonly nodeSelected = output<BadgerUiGraphNode>();
  public readonly nodeZoomRequested = output<PositionedDagNode<BadgerUiGraphNode>>();
  public readonly backgroundClicked = output<void>();
  public readonly layoutChanged = output<BadgerGraphLayoutResult>();

  public readonly layout = computed<BadgerGraphLayoutResult>(() =>
    buildBadgerGraphLayout(
      this.snapshot(),
      this.orientation(),
      this.selectedKey(),
    ),
  );

  constructor() {
    effect(() => {
      const current = this.layout();
      untracked(() => {
        this.layoutChanged.emit(current);
      });
    });
  }

  public getAccent(node: BadgerUiGraphNode): GraphNodeAccent {
    return resolveBadgerNodeAccent(node.accent, node.isIndex);
  }

  public getShortId(key: string): string {
    const tail = key.split(':').pop() || key;
    return tail.length > 10 ? tail.slice(0, 8) : tail;
  }

  public formatNodeBadge(node: BadgerUiGraphNode): string {
    return node.isIndex ? 'INDEX' : formatBytesCompact(node.sizeBytes);
  }

  public onNodeZoom(positioned: PositionedDagNode<BadgerUiGraphNode>): void {
    this.nodeSelected.emit(positioned.data);
    this.nodeZoomRequested.emit(positioned);
  }
}