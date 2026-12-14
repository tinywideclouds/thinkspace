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
  ChatItem,
  FlowExecutionChatItem,
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
} from '@org/llm-domain-chat';
import {
  DagEdge,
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
  FlowLiveStageSnapshot,
  FlowNodeSemanticKind,
  GraphLayoutResult,
  LayoutNode,
  NodeIdSet,
} from '../flow-graph.models';
import {
  buildCandidateNodeBadges,
  buildPlannedDagInputs,
  classifyFlowNodeSemanticKind,
  isFlowGateSystemItem,
  resolveFlowExecutionFrontier,
  resolveFlowNodesWithMainResolutions,
  resolveNodeParentIdsInFlow,
  styleFlowDagEdges,
} from '../flow-graph.helpers';

const EMPTY_NODES_CACHE: ReadonlyMap<string, ChatItem> = new Map();

const SEMANTIC_CARD_STYLES: Record<FlowNodeSemanticKind, string> = {
  root: 'border border-slate-200 border-l-[3px] border-l-slate-400 bg-white hover:border-slate-300',
  worker:
    'border border-indigo-200/85 border-l-[3px] border-l-indigo-400 bg-indigo-50/15 hover:border-indigo-300 hover:bg-white',
  fan_in:
    'border border-cyan-200/90 border-l-[3px] border-l-cyan-500 bg-cyan-50/20 hover:border-cyan-300 hover:bg-white',
  gate:
    'border border-amber-300/90 border-l-[3px] border-l-amber-500 bg-amber-50/35 hover:border-amber-400 hover:bg-amber-50/50',
  synthesis:
    'border border-violet-200/90 border-l-[3px] border-l-violet-400 bg-violet-50/20 hover:border-violet-300 hover:bg-white',
  audit:
    'border border-purple-200/90 border-l-[3px] border-l-purple-400 bg-purple-50/25 hover:border-purple-300 hover:bg-white',
  outcome_ok:
    'border border-emerald-200/90 border-l-[3px] border-l-emerald-500 bg-emerald-50/20 hover:border-emerald-300 hover:bg-white',
  outcome_warn:
    'border border-rose-200/90 border-l-[3px] border-l-rose-400 bg-rose-50/20 hover:border-rose-300 hover:bg-white',
  resolution:
    'border border-emerald-300 border-l-[3px] border-l-emerald-600 bg-emerald-50/40 hover:border-emerald-400',
};

const SEMANTIC_HEADER_TEXT: Record<FlowNodeSemanticKind, string> = {
  root: 'text-slate-600',
  worker: 'text-indigo-700',
  fan_in: 'text-cyan-800',
  gate: 'text-amber-900',
  synthesis: 'text-violet-800',
  audit: 'text-purple-800',
  outcome_ok: 'text-emerald-800',
  outcome_warn: 'text-rose-800',
  resolution: 'text-emerald-900',
};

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
  public canvasRef = viewChild(GraphCanvasComponent);

  public flowId = input.required<string>();
  public localNodes = input<ChatItem[]>([]);
  public allNodesCache = input<ReadonlyMap<string, ChatItem>>(EMPTY_NODES_CACHE);
  public selectedNodeId = input<string | null>(null);
  public actionRequiredNodeIds = input<NodeIdSet>(new Set<string>());

  public stagePlanConfig = input<FlowStagePlanConfig | null>(null);
  public workerPreview = input<PreviewContext | null>(null);
  public flowItem = input<FlowExecutionChatItem | null>(null);
  public supportsChallenge = input<boolean>(false);
  public awaitingResolution = input<FlowPendingResolutionKind>(null);
  public liveStage = input<FlowLiveStageSnapshot | null>(null);

  public subGraphLoadRequested = output<string>();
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

  /**
   * Purely structural layout (nodes + base connector paths).
   * Must NEVER depend on `actionRequiredNodeIds` or `liveStage` so `layoutChanged`
   * never forms a cycle with parent components computing `actionRequiredNodeIds` from `latestLayout`.
   */
  public layout = computed<GraphLayoutResult>(() => {
    const targetFlowId = this.flowId();
    const planCfg = this.stagePlanConfig();
    const flowMeta = this.flowItem();
    const preview = this.workerPreview();
    const awaitingHuman = this.awaitingResolution() !== null;
    const cache = this.allNodesCache();

    if (!targetFlowId) {
      return { nodes: [], edges: [] };
    }

    const activeLocalNodes = this.localNodes().filter((n) => !n.tombstoned);

    const flowNodes = resolveFlowNodesWithMainResolutions({
      targetFlowId,
      localNodes: activeLocalNodes,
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

  /** Separate live execution frontier overlay (does not trigger `layoutChanged`). */
  public frontier = computed(() =>
    resolveFlowExecutionFrontier({
      nodes: this.layout().nodes,
      liveStage: this.liveStage(),
      actionRequiredNodeIds: this.actionRequiredNodeIds(),
      isBlueprintReview: this.workerPreview() !== null,
    })
  );

  /** Edges tinted for active frontier and merged paths without re-emitting structural layout. */
  public styledEdges = computed<DagEdge[]>(() => {
    const base = this.layout();
    return styleFlowDagEdges(base.edges, base.nodes, this.frontier().activeNodeIds);
  });

  constructor() {
    effect(() => {
      const id = this.flowId();
      if (id) {
        untracked(() => {
          this.subGraphLoadRequested.emit(id);
        });
      }
    });

    effect(() => {
      const currentLayout = this.layout();
      untracked(() => {
        this.layoutChanged.emit(currentLayout);
      });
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

  public isNodeRunning(nodeId: string): boolean {
    return this.frontier().activeNodeIds.has(nodeId);
  }

  public getLiveCaption(nodeId: string): string | null {
    return this.frontier().nodeLiveCaptions.get(nodeId) ?? null;
  }

  public getPlannedCardClasses(
    stage: PlannedFlowStageNode,
    isSelected: boolean,
    isRunning: boolean
  ): string {
    if (isSelected) {
      return 'border-2 border-indigo-600 ring-2 ring-indigo-300 bg-white shadow-md';
    }
    if (isRunning) {
      return 'border-2 border-sky-400 bg-sky-50/45 llm-frontier-breathe';
    }
    switch (stage.kind) {
      case 'fan_in':
      case 'merge':
        return 'border-2 border-dashed border-amber-300/80 bg-amber-50/25 hover:border-amber-400 hover:bg-white';
      case 'synthesis':
        return 'border-2 border-dashed border-violet-300/80 bg-violet-50/25 hover:border-violet-400 hover:bg-white';
      case 'adversarial_audit':
        return 'border-2 border-dashed border-purple-300/85 bg-purple-50/35 hover:border-purple-400 hover:bg-white';
      default:
        return 'border-2 border-dashed border-slate-300 bg-white/85 hover:border-indigo-400 hover:bg-white';
    }
  }

  public getLiveCardClasses(
    item: ChatItem,
    isSelected: boolean,
    needsAction: boolean,
    isRunning: boolean
  ): string {
    const kind = classifyFlowNodeSemanticKind(item, this.liveItemsInLayout());
    if (isSelected) {
      return 'border-2 border-blue-500 ring-2 ring-blue-300 shadow-md bg-white';
    }
    if (needsAction) {
      return 'border-2 border-amber-400 border-l-[3px] border-l-amber-500 ring-2 ring-amber-200/80 shadow-md bg-amber-50/45';
    }
    if (isRunning) {
      return 'border border-sky-400 border-l-[3px] border-l-sky-500 bg-sky-50/30 llm-frontier-breathe';
    }
    return `${SEMANTIC_CARD_STYLES[kind]} hover:shadow-md`;
  }

  public getHeaderLabelColorClass(item: ChatItem, isRunning: boolean): string {
    if (isRunning) {
      return 'text-sky-800';
    }
    const kind = classifyFlowNodeSemanticKind(item, this.liveItemsInLayout());
    return SEMANTIC_HEADER_TEXT[kind];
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
      if (gateKind === 'join') return 'Branch Join';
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
}