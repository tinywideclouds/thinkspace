import { Component, input, output, computed, inject, effect, viewChild } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
} from '@org/llm-core-facade';
import {
  GraphStore,
  ChatConnectionService,
  ThinkspaceStateService,
  ChatItem,
  CandidateResolutionChatItem,
  FlowExecutionChatItem,
} from '@org/llm-state-chat';
import {
  DagEdgesComponent,
  DagNodeInput,
  GraphCanvasComponent,
  GraphNodeDirective,
  computeLayeredDagLayout,
} from '@org/core-ui-graph';
import {
  CandidateNodeBadgeView,
  FLOW_NODE_HEIGHT,
  FLOW_NODE_WIDTH,
  FlowCanvasPayload,
  GraphLayoutResult,
  LayoutNode,
  NodeIdSet,
  buildPlannedDagInputs,
} from '../flow-graph.models';

@Component({
  selector: 'llm-flow-graph',
  standalone: true,
  imports: [CommonModule, GraphCanvasComponent, DagEdgesComponent, GraphNodeDirective],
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

  public stagePlanConfig = input<FlowStagePlanConfig | null>(null);
  public workerPreview = input<PreviewContext | null>(null);
  public flowItem = input<FlowExecutionChatItem | null>(null);
  public supportsChallenge = input<boolean>(false);

  public nodeClicked = output<ChatItem>();
  public plannedStageClicked = output<PlannedFlowStageNode>();
  public backgroundClicked = output<void>();
  public layoutChanged = output<GraphLayoutResult>();
  public userViewportMoved = output<void>();

  private pointerDownPos: { x: number; y: number } | null = null;

  constructor() {
    effect(() => {
      const id = this.flowId();
      if (id) {
        this.connection.loadSubGraph(id);
      }
    });

    effect(() => {
      this.layoutChanged.emit(this.layout());
    });
  }

  public onCanvasMouseDown(event: MouseEvent): void {
    if (event.button === 0) {
      this.pointerDownPos = { x: event.clientX, y: event.clientY };
    }
  }

  public onCanvasClick(event: MouseEvent): void {
    const start = this.pointerDownPos;
    this.pointerDownPos = null;
    if (!start) return;

    if (Math.hypot(event.clientX - start.x, event.clientY - start.y) > 5) {
      return;
    }

    const targetEl = event.target as HTMLElement | null;
    if (targetEl?.closest('button')) {
      return;
    }
    this.backgroundClicked.emit();
  }

  public isActionRequired(nodeId: string): boolean {
    return this.actionRequiredNodeIds().has(nodeId);
  }

  public onCanvasNodeSelected(node: LayoutNode): void {
    if (node.isPlanned && node.planned) {
      this.plannedStageClicked.emit(node.planned);
      return;
    }
    if (node.data) {
      this.nodeClicked.emit(node.data);
    }
  }

  public getPlannedIcon(stage: PlannedFlowStageNode): string {
    switch (stage.kind) {
      case 'branch':
        return '🤖';
      case 'fan_in':
        return '💎';
      case 'synthesis':
        return '✨';
      case 'adversarial_audit':
        return '🛡️';
      case 'merge':
        return '🏁';
    }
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

  public hasContextRecipe(item: ChatItem): boolean {
    return Boolean(item.metadata?.['context_recipe_id']?.trim());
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
    const planCfg = this.stagePlanConfig();
    const flowMeta = this.flowItem();
    const preview = this.workerPreview();

    if (!spaceId || !chatId || !targetFlowId) {
      return { nodes: [], edges: [] };
    }

    const key = GraphStore.makeKey({ spaceId, chatId, projectionId: targetFlowId });
    const pointers = this.graphStore.projections().get(key) || [];
    const cache = this.graphStore.nodes();

    const localNodes = pointers
      .map((id) => cache.get(id))
      .filter((n): n is ChatItem => n !== undefined && !n.tombstoned);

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

    let dagInputs: DagNodeInput<FlowCanvasPayload>[];

    if (planCfg) {
      let rootAnchor: ChatItem | null = null;
      const mgrParentId = flowMeta?.edges?.['parent_id'];
      if (mgrParentId && cache.has(mgrParentId)) {
        const mgr = cache.get(mgrParentId)!;
        if (!mgr.tombstoned) {
          rootAnchor = mgr;
        }
      } else if (flowMeta && flowNodes.length === 0) {
        rootAnchor = flowMeta;
      }

      dagInputs = buildPlannedDagInputs({
        liveNodes: flowNodes,
        rootAnchorNode: rootAnchor,
        flowItem: flowMeta,
        workerPreview: preview,
        config: planCfg,
        supportsChallenge: this.supportsChallenge(),
      });
    } else {
      if (flowNodes.length === 0) {
        return { nodes: [], edges: [] };
      }
      dagInputs = flowNodes.map((node) => {
        const edges = node.edges || {};
        const parentIds = Object.keys(edges)
          .filter((k) => k.startsWith('parent'))
          .map((k) => edges[k])
          .filter((pid) => flowNodesMap.has(pid));

        return {
          id: node.id,
          parentIds,
          laneKey: node.metadata?.['agent_id'] || '',
          width: FLOW_NODE_WIDTH,
          height: FLOW_NODE_HEIGHT,
          dashedEdge: false,
          data: { kind: 'live', item: node },
        };
      });
    }

    if (dagInputs.length === 0) {
      return { nodes: [], edges: [] };
    }

    const computedDag = computeLayeredDagLayout(dagInputs, {
      orientation: 'TB',
      nodeWidth: FLOW_NODE_WIDTH,
      nodeHeight: FLOW_NODE_HEIGHT,
      gapX: 50,
      gapY: 80,
    });

    const nodes: LayoutNode[] = computedDag.nodes.map((n) => {
      if (n.data.kind === 'planned') {
        return {
          id: n.id,
          x: n.x,
          y: n.y,
          isPlanned: true,
          planned: n.data.stage,
        };
      }
      return {
        id: n.id,
        x: n.x,
        y: n.y,
        isPlanned: false,
        data: n.data.item,
      };
    });

    return {
      nodes,
      edges: computedDag.edges,
    };
  });
}