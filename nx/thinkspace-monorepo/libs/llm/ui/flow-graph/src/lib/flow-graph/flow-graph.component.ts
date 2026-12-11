import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  output,
  viewChild,
} from '@angular/core';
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
  FlowExecutionChatItem,
} from '@org/llm-state-chat';
import {
  DagEdgesComponent,
  DagNodeInput,
  GraphCanvasComponent,
  GraphNodeDirective,
  computeLayeredDagLayout,
} from '@org/core-ui-graph';
import { FlowPendingResolutionKind } from '@org/llm-ui-chat';
import {
  CandidateNodeBadgeView,
  FLOW_NODE_HEIGHT,
  FLOW_NODE_WIDTH,
  FlowCanvasPayload,
  GraphLayoutResult,
  LayoutNode,
  NodeIdSet,
} from '../flow-graph.models';
import {
  buildCandidateNodeBadges,
  buildPlannedDagInputs,
  isFlowGateSystemItem,
  resolveFlowNodesWithMainResolutions,
  resolveNodeParentIdsInFlow,
} from '../flow-graph.helpers';

@Component({
  selector: 'llm-flow-graph',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [GraphCanvasComponent, DagEdgesComponent, GraphNodeDirective],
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
  public awaitingResolution = input<FlowPendingResolutionKind>(null);

  public nodeClicked = output<ChatItem>();
  public plannedStageClicked = output<PlannedFlowStageNode>();
  public nodeZoomRequested = output<LayoutNode>();
  public backgroundClicked = output<void>();
  public layoutChanged = output<GraphLayoutResult>();
  public userViewportMoved = output<void>();

  private pointerDownPos: { x: number; y: number } | null = null;

  public liveItemsInLayout = computed<ChatItem[]>(() =>
    this.layout()
      .nodes.map((n) => n.data)
      .filter((item): item is ChatItem => Boolean(item))
  );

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

  public onCanvasPointerDown(event: PointerEvent): void {
    if (event.button === 0) {
      this.pointerDownPos = { x: event.clientX, y: event.clientY };
    }
  }

  public onCanvasMouseDown(event: MouseEvent): void {
    if (event.button === 0 && !this.pointerDownPos) {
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

  public onCanvasNodeZoomed(node: LayoutNode): void {
    this.onCanvasNodeSelected(node);
    this.nodeZoomRequested.emit(node);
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
    if (item.type === 'system') {
      const gateKind = isFlowGateSystemItem(item);
      if (gateKind === 'review') return 'Review Gate';
      if (gateKind === 'strategy') return 'Strategy Gate';
      if (gateKind === 'join') return 'Fan-In Join';
    }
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
    return buildCandidateNodeBadges(item, this.liveItemsInLayout());
  }

  public layout = computed<GraphLayoutResult>(() => {
    const targetFlowId = this.flowId();
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const planCfg = this.stagePlanConfig();
    const flowMeta = this.flowItem();
    const preview = this.workerPreview();
    const awaitingHuman = this.awaitingResolution() !== null;

    if (!spaceId || !chatId || !targetFlowId) {
      return { nodes: [], edges: [] };
    }

    const key = GraphStore.makeKey({ spaceId, chatId, projectionId: targetFlowId });
    const pointers = this.graphStore.projections().get(key) || [];
    const cache = this.graphStore.nodes();

    const localNodes = pointers
      .map((id) => cache.get(id))
      .filter((n): n is ChatItem => n !== undefined && !n.tombstoned);

    const flowNodes = resolveFlowNodesWithMainResolutions({
      targetFlowId,
      localNodes,
      cache,
      flowItem: flowMeta,
    });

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
        awaitingHumanResolution: awaitingHuman,
      });
    } else {
      if (flowNodes.length === 0) {
        return { nodes: [], edges: [] };
      }
      const liveMap = new Map<string, ChatItem>(flowNodes.map((n) => [n.id, n]));
      dagInputs = flowNodes.map((node) => ({
        id: node.id,
        parentIds: resolveNodeParentIdsInFlow(node, liveMap),
        laneKey: node.metadata?.['agent_id'] || '',
        width: FLOW_NODE_WIDTH,
        height: FLOW_NODE_HEIGHT,
        dashedEdge: false,
        data: { kind: 'live', item: node },
      }));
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