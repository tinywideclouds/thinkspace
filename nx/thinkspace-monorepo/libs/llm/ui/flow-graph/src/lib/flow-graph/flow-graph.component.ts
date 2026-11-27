import { Component, input, output, computed, inject, effect, viewChild } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  GraphStore,
  ChatConnectionService,
  ThinkspaceStateService,
  ChatItem,
  CandidateResolutionChatItem,
} from '@org/llm-state-chat';
import { GraphCanvasComponent } from '@org/llm-ui-graph';

export interface LayoutNode {
  id: string;
  x: number;
  y: number;
  data: ChatItem;
}

export interface LayoutEdge {
  id: string;
  pathData: string;
}

export interface GraphLayoutResult {
  nodes: LayoutNode[];
  edges: LayoutEdge[];
}

export interface CandidateNodeBadgeView {
  verificationLabel: string;
  verificationClass: string;
  resolutionLabel: string;
  resolutionClass: string;
  fileCount: number;
  additions: number;
  deletions: number;
}

export type NodeIdSet = ReadonlySet<string>;

export const FLOW_NODE_WIDTH = 280;
export const FLOW_NODE_HEIGHT = 116;

@Component({
  selector: 'llm-flow-graph',
  standalone: true,
  imports: [CommonModule, GraphCanvasComponent],
  templateUrl: './flow-graph.component.html',
  styleUrl: './flow-graph.component.scss',
  host: {
    class: 'block w-full h-full',
  },
})
export class FlowGraphComponent {
  private graphStore = inject(GraphStore);
  private connection = inject(ChatConnectionService);
  private workspace = inject(ThinkspaceStateService);

  public canvasRef = viewChild(GraphCanvasComponent);

  public flowId = input.required<string>();
  public selectedNodeId = input<string | null>(null);
  public actionRequiredNodeIds = input<NodeIdSet>(new Set<string>());

  public nodeClicked = output<ChatItem>();
  public layoutChanged = output<GraphLayoutResult>();
  public userViewportMoved = output<void>();

  private pointerDownPos: { x: number; y: number } | null = null;
  private dragged = false;

  constructor() {
    effect(() => {
      const id = this.flowId();
      if (id) {
        this.connection.loadSubGraph(id);
      }
    });

    effect(() => {
      const currentLayout = this.layout();
      this.layoutChanged.emit(currentLayout);
    });
  }

  public isActionRequired(nodeId: string): boolean {
    return this.actionRequiredNodeIds().has(nodeId);
  }

  public onNodePointerDown(event: PointerEvent): void {
    if (event.button !== 0) return;
    event.stopPropagation();
    this.pointerDownPos = { x: event.clientX, y: event.clientY };
    this.dragged = false;
  }

  public onNodePointerMove(event: PointerEvent): void {
    if (!this.pointerDownPos) return;
    const dx = event.clientX - this.pointerDownPos.x;
    const dy = event.clientY - this.pointerDownPos.y;
    if (Math.hypot(dx, dy) > 5) {
      this.dragged = true;
    }
  }

  public onNodeClick(event: MouseEvent, nodeData: ChatItem): void {
    event.stopPropagation();
    if (this.dragged) {
      this.dragged = false;
      this.pointerDownPos = null;
      return;
    }
    this.pointerDownPos = null;
    this.nodeClicked.emit(nodeData);
  }

  public getNodeHeaderLabel(item: ChatItem): string {
    if (item.type === 'candidate_resolution') {
      const isPending =
        item.resolutionStatus === 'pending' ||
        (!item.resolutionStatus && Boolean(item.verificationStatus));
      return isPending ? 'Candidate Outcome' : 'Proposal Resolution';
    }
    if (item.type === 'flow_execution') return 'Flow Execution';
    if (item.type === 'candidate_proposal') return 'Candidate Proposal';
    if (item.type === 'file_delta') return 'File Update';
    return item.type;
  }

  public getAgentBadge(item: ChatItem): string | null {
    return item.metadata?.['agent_id'] || null;
  }

  public getCandidateBadges(item: ChatItem): CandidateNodeBadgeView | null {
    if (item.type !== 'candidate_resolution') {
      return null;
    }
    const res = item as CandidateResolutionChatItem;
    const files = res.files ?? [];
    const additions = files.reduce((sum, f) => sum + (f.additions || 0), 0);
    const deletions = files.reduce((sum, f) => sum + (f.deletions || 0), 0);

    let verificationLabel = '';
    let verificationClass = '';
    if (res.verificationStatus === 'no_changes') {
      verificationLabel = 'NO CHANGES';
      verificationClass = 'bg-gray-100 text-gray-700 border-gray-200';
    } else if (
      res.verificationStatus === 'verified' ||
      (res.verificationStatus !== 'verify_failed' && res.passed)
    ) {
      verificationLabel = 'VERIFIED';
      verificationClass = 'bg-emerald-50 text-emerald-800 border-emerald-200';
    } else if (res.verificationStatus === 'verify_failed' || res.passed === false) {
      verificationLabel = 'VERIFY FAILED';
      verificationClass = 'bg-amber-50 text-amber-800 border-amber-200';
    }

    const resStatus =
      res.resolutionStatus ||
      (res.verificationStatus ? 'pending' : res.accepted ? 'accepted' : 'rejected');

    let resolutionLabel = 'PENDING REVIEW';
    let resolutionClass = 'bg-slate-100 text-slate-700 border-slate-200';
    if (resStatus === 'accepted' || res.accepted) {
      resolutionLabel = 'MERGED';
      resolutionClass = 'bg-blue-50 text-blue-800 border-blue-200';
    } else if (resStatus === 'rejected') {
      resolutionLabel = 'REJECTED';
      resolutionClass = 'bg-red-50 text-red-700 border-red-200';
    } else if (resStatus === 'superseded') {
      resolutionLabel = 'SUPERSEDED';
      resolutionClass = 'bg-gray-100 text-gray-600 border-gray-200';
    }

    return {
      verificationLabel,
      verificationClass,
      resolutionLabel,
      resolutionClass,
      fileCount: files.length,
      additions,
      deletions,
    };
  }

  public layout = computed<GraphLayoutResult>(() => {
    const targetFlowId = this.flowId();
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();

    if (!spaceId || !chatId || !targetFlowId) {
      return { nodes: [], edges: [] };
    }

    const key = GraphStore.makeKey({ spaceId, chatId, projectionId: targetFlowId });
    const pointers = this.graphStore.projections().get(key) || [];
    const cache = this.graphStore.nodes();

    const localNodes = pointers
      .map((id) => cache.get(id))
      .filter((n): n is ChatItem => n !== undefined && !n.tombstoned);

    if (localNodes.length === 0) {
      return { nodes: [], edges: [] };
    }

    const flowNodesMap = new Map<string, ChatItem>(localNodes.map((n) => [n.id, n]));

    let added = true;
    while (added) {
      added = false;

      for (const node of Array.from(flowNodesMap.values())) {
        const edges = node.edges || {};
        for (const k of Object.keys(edges)) {
          if (k.startsWith('parent')) {
            const parentId = edges[k];
            if (!flowNodesMap.has(parentId)) {
              const parentNode = cache.get(parentId);
              if (parentNode && !parentNode.tombstoned) {
                flowNodesMap.set(parentId, parentNode);
                added = true;
              }
            }
          }
        }
      }

      for (const node of cache.values()) {
        if (node.tombstoned || flowNodesMap.has(node.id)) continue;
        const edges = node.edges || {};
        const pointsToLocal = Object.keys(edges).some(
          (k) => k.startsWith('parent') && localNodes.some((ln) => ln.id === edges[k])
        );
        if (pointsToLocal) {
          flowNodesMap.set(node.id, node);
          added = true;
        }
      }
    }

    const flowNodes = Array.from(flowNodesMap.values());

    const childrenMap = new Map<string, string[]>();
    const parentsMap = new Map<string, string[]>();

    for (const node of flowNodes) {
      const edges = node.edges || {};
      const validParents = Object.keys(edges)
        .filter((k) => k.startsWith('parent'))
        .map((k) => edges[k])
        .filter((pid) => flowNodesMap.has(pid));

      parentsMap.set(node.id, validParents);
      for (const pid of validParents) {
        const existingChildren = childrenMap.get(pid) ?? [];
        existingChildren.push(node.id);
        childrenMap.set(pid, existingChildren);
      }
    }

    const depthMap = new Map<string, number>();
    const computing = new Set<string>();

    const getDepth = (nodeId: string): number => {
      const cachedDepth = depthMap.get(nodeId);
      if (cachedDepth !== undefined) return cachedDepth;
      if (computing.has(nodeId)) return 0;

      computing.add(nodeId);
      const parents = parentsMap.get(nodeId) || [];
      let depth = 0;
      if (parents.length > 0) {
        depth = Math.max(...parents.map((pid) => getDepth(pid))) + 1;
      }
      computing.delete(nodeId);
      depthMap.set(nodeId, depth);
      return depth;
    };

    for (const node of flowNodes) {
      getDepth(node.id);
    }

    const GAP_X = 50;
    const GAP_Y = 80;
    const STEP_X = FLOW_NODE_WIDTH + GAP_X;

    const layers = new Map<number, ChatItem[]>();
    let maxDepth = 0;
    for (const node of flowNodes) {
      const d = depthMap.get(node.id) ?? 0;
      if (d > maxDepth) maxDepth = d;
      const layer = layers.get(d) ?? [];
      layer.push(node);
      layers.set(d, layer);
    }

    const xMap = new Map<string, number>();

    for (let d = 0; d <= maxDepth; d++) {
      const layerNodes = layers.get(d) || [];

      const desired = layerNodes.map((node, index) => {
        const parents = parentsMap.get(node.id) || [];
        const parentXs = parents
          .map((pid) => xMap.get(pid))
          .filter((x): x is number => x !== undefined);

        const targetX =
          parentXs.length > 0
            ? parentXs.reduce((sum, x) => sum + x, 0) / parentXs.length
            : index * STEP_X;

        const agentTag = node.metadata?.['agent_id'] || '';
        return { node, targetX, agentTag, index };
      });

      desired.sort((a, b) => {
        if (Math.abs(a.targetX - b.targetX) > 1) {
          return a.targetX - b.targetX;
        }
        if (a.agentTag !== b.agentTag) {
          return a.agentTag.localeCompare(b.agentTag);
        }
        return a.index - b.index;
      });

      const positioned: { id: string; x: number }[] = [];
      let nextMinX = -Infinity;
      for (const item of desired) {
        const x = Math.max(item.targetX, nextMinX);
        positioned.push({ id: item.node.id, x });
        nextMinX = x + STEP_X;
      }

      if (positioned.length > 0) {
        const avgDesired = desired.reduce((s, i) => s + i.targetX, 0) / desired.length;
        const avgActual = positioned.reduce((s, p) => s + p.x, 0) / positioned.length;
        const shift = avgDesired - avgActual;
        for (const p of positioned) {
          xMap.set(p.id, p.x + shift);
        }
      }
    }

    for (let d = maxDepth - 1; d >= 0; d--) {
      const layerNodes = layers.get(d) || [];
      if (layerNodes.length === 1) {
        const onlyNode = layerNodes[0];
        const children = childrenMap.get(onlyNode.id) || [];
        if (children.length > 1) {
          const childXs = children
            .map((cid) => xMap.get(cid))
            .filter((x): x is number => x !== undefined);

          if (childXs.length > 1) {
            const minX = Math.min(...childXs);
            const maxX = Math.max(...childXs);
            xMap.set(onlyNode.id, (minX + maxX) / 2);
          }
        }
      }
    }

    const allXs = Array.from(xMap.values());
    const minCanvasX = allXs.length > 0 ? Math.min(...allXs) : 0;

    const layoutNodes: LayoutNode[] = flowNodes.map((node) => ({
      id: node.id,
      x: (xMap.get(node.id) ?? 0) - minCanvasX,
      y: (depthMap.get(node.id) ?? 0) * (FLOW_NODE_HEIGHT + GAP_Y),
      data: node,
    }));

    const layoutNodeMap = new Map<string, LayoutNode>(layoutNodes.map((n) => [n.id, n]));

    const layoutEdges: LayoutEdge[] = [];
    for (const node of layoutNodes) {
      const parents = parentsMap.get(node.id) || [];
      for (const parentId of parents) {
        const parentNode = layoutNodeMap.get(parentId);
        if (parentNode) {
          const startX = parentNode.x + FLOW_NODE_WIDTH / 2;
          const startY = parentNode.y + FLOW_NODE_HEIGHT;
          const endX = node.x + FLOW_NODE_WIDTH / 2;
          const endY = node.y;

          const controlY = startY + (endY - startY) / 2;
          const pathData = `M ${startX} ${startY} C ${startX} ${controlY}, ${endX} ${controlY}, ${endX} ${endY}`;

          layoutEdges.push({ id: `${parentId}->${node.id}`, pathData });
        }
      }
    }

    return { nodes: layoutNodes, edges: layoutEdges };
  });
}