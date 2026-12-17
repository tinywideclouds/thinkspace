import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  afterNextRender,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { ChangeBlock } from '@org/core-file-utils';
import {
  ChatItem,
  ContextRecipeComparison,
  ContextStage,
  DelegationStrategy,
  FlowExecutionChatItem,
  FlowStagePlanConfig,
  PlannedFlowStageNode,
  PreviewContext,
  ScaffoldDecisionInput,
  extractNodeFileChanges,
} from '@org/llm-domain-chat';
import {
  CandidateDiffLookup,
  WorkbenchFilePreview,
  normalizeCandidateId,
  resolveParentBaselineRef,
} from '@org/llm-domain-workbench';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowStore,
  GraphStore,
} from '@org/llm-state-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import {
  ContextInspectionMode,
  ContextInspectorComponent,
} from '@org/llm-ui-core';
import { FileViewerComponent } from '@org/core-ui';
import {
  FlowPendingResolutionKind,
  ReviewDecisionEvent,
  StrategySelectionEvent,
} from '@org/llm-ui-chat';
import { computeBounds } from '@org/core-ui-graph';
import {
  GateActionPanelComponent,
  NodeInspectorComponent,
  NodeInspectorFileRequest,
  isNodeActionRequired,
} from '@org/llm-ui-node-inspector';
import {
  FLOW_NODE_HEIGHT,
  FLOW_NODE_WIDTH,
  FlowBranchSummary,
  FlowGraphComponent,
  FlowLiveAgentSnapshot,
  FlowLiveStageSnapshot,
  FlowOverviewPanelComponent,
  GraphLayoutResult,
  LayoutNode,
  NodeIdSet,
  buildFlowBranchSummaries,
  createDefaultStagePlanConfig,
} from '@org/llm-ui-flow-graph';

export type GraphFollowMode = 'auto' | 'manual';
export type GraphFollowBehavior = 'pan' | 'zoom-to-show';
export type FlowSidebarFocusMode = 'overview' | 'node' | 'planned';

type HtmlContainerRef = ElementRef<HTMLElement>;

@Component({
  selector: 'feature-flow-graph-manager',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    FlowGraphComponent,
    FlowOverviewPanelComponent,
    GateActionPanelComponent,
    NodeInspectorComponent,
    FileViewerComponent,
    ContextInspectorComponent,
  ],
  templateUrl: './flow-graph-manager.component.html',
  styleUrl: './flow-graph-manager.component.scss',
  host: {
    class: 'block w-full h-full relative overflow-hidden',
  },
})
export class FlowGraphManagerComponent {
  public graphStore = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);
  private cognitive = inject(CognitiveStore);
  public connection = inject(ChatConnectionService);
  private flowStore = inject(FlowStore, { optional: true });

  public flowId = input.required<string>();
  public parentFlowId = input<string | null>(null);
  public blueprintClosed = output<void>();
  public returnToParent = output<void>();

  public viewportContainer = viewChild<HtmlContainerRef>('viewportContainer');
  public graphView = viewChild<FlowGraphComponent>('graphView');

  public sidebarFocus = signal<FlowSidebarFocusMode>('overview');
  public isOverviewCollapsed = signal<boolean>(false);
  public selectedNodeId = signal<string | null>(null);
  public selectedPlannedStageId = signal<string | null>(null);
  public followMode = signal<GraphFollowMode>('auto');
  public followBehavior = signal<GraphFollowBehavior>('zoom-to-show');
  public isHydratingSelectedNode = signal<boolean>(false);

  public stagePlanConfig = signal<FlowStagePlanConfig>({
    fanInPreset: 'ask_at_gate',
    autoAccept: false,
    challengePreset: 'on_demand',
    challengeRetention: '',
    retainedFilePaths: [],
    branchInstructions: {},
  });
  private baselinePlanConfig = signal<FlowStagePlanConfig | null>(null);
  private didAutoDispatchPresetForTurn = false;
  private fileInspectNonce = 0;
  private recipeInspectNonce = 0;

  public openedFileRequest = signal<NodeInspectorFileRequest | null>(null);
  public isLoadingOpenedFile = signal<boolean>(false);
  public openedFileError = signal<string | null>(null);

  public sidebarRecipeInspection = signal<ContextRecipeComparison | null>(null);
  public isLoadingRecipe = signal<boolean>(false);
  public recipeError = signal<string | null>(null);
  public expandedOverlayRecipeMode = signal<ContextInspectionMode | null>(null);

  private knownNodeIds = new Set<string>();
  private lastAddedNodeIds: string[] = [];
  private lastAutoFocusedActionId: string | null = null;
  private unseenNodeIds = signal(new Set<string>());
  public latestLayout = signal<GraphLayoutResult>({ nodes: [], edges: [] });

  public pendingStrategy = this.cognitive.pendingStrategy;
  public pendingStrategyCanChallenge = computed<boolean>(
    () => this.cognitive.pendingStrategyCanChallenge?.() ?? false
  );
  public pendingStrategyCanMerge = computed<boolean>(
    () => this.cognitive.pendingStrategyCanMerge?.() ?? false
  );
  public pendingReview = this.cognitive.pendingReview;
  public pendingScaffold = this.cognitive.pendingScaffold;

  public localProjectionNodes = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const targetFlowId = this.flowId();
    if (!spaceId || !chatId || !targetFlowId) {
      return [];
    }
    if (typeof this.graphStore.getProjectionItems === 'function') {
      return this.graphStore.getProjectionItems({
        spaceId,
        chatId,
        projectionId: targetFlowId,
      });
    }
    const key = GraphStore.makeKey({ spaceId, chatId, projectionId: targetFlowId });
    const pointers = this.graphStore.projections().get(key) || [];
    const cache = this.graphStore.nodes();
    return pointers
      .map((id) => cache.get(id))
      .filter((n): n is ChatItem => n !== undefined && !n.tombstoned);
  });

  public awaitingResolutionKind = computed<FlowPendingResolutionKind>(() => {
    if (this.pendingReview() !== null) {
      return 'review';
    }
    if (this.pendingStrategy()) {
      return 'strategy';
    }
    return null;
  });

  public supportsChallenge = computed<boolean>(
    () => this.workspace.supportsChallenge?.() ?? false
  );

  public effectiveParentGraphId = computed<string | null>(
    () => this.parentFlowId() || this.flowStore?.inspectedParentGraphId?.() || null
  );

  public baseRef = computed<string>(() => this.workbench.baseRef?.() || 'main');

  public isOverviewActive = computed<boolean>(() => this.sidebarFocus() === 'overview');

  public activeFlowItem = computed<FlowExecutionChatItem | null>(() => {
    const target = this.flowId();
    if (!target) return null;
    if (typeof this.graphStore.getFlowNode === 'function') {
      return this.graphStore.getFlowNode(target);
    }
    for (const item of this.graphStore.nodes().values()) {
      if (item.type === 'flow_execution' && item.flowId === target) {
        return item;
      }
    }
    return null;
  });

  public pendingWorkerPreview = computed<PreviewContext | null>(() => {
    if (this.effectiveParentGraphId()) {
      return null;
    }
    const review = this.cognitive.pendingContextReview?.() ?? null;
    return review?.stage === ContextStage.WORKER ? review : null;
  });

  public isBlueprintReviewActive = computed<boolean>(() => {
    return this.pendingWorkerPreview() !== null;
  });

  public liveStageSnapshot = computed<FlowLiveStageSnapshot>(() => {
    const targetId = this.flowId();
    const liveFlow = this.flowStore?.flowStates?.()?.get(targetId);
    const card = this.activeFlowItem();
    const awaitingHuman =
      this.awaitingResolutionKind() !== null ||
      this.isBlueprintReviewActive() ||
      this.pendingScaffold() !== null;
    const connRunning = Boolean(this.connection.isTurnRunning?.());
    const cardRunning = card?.status === 'RUNNING';
    const flowTelemetryRunning = liveFlow?.status === 'running';

    const isRunning =
      !awaitingHuman &&
      card?.status !== 'COMPLETED' &&
      card?.status !== 'FAILED' &&
      (connRunning || cardRunning || Boolean(flowTelemetryRunning));

    const agents = new Map<string, FlowLiveAgentSnapshot>();
    if (liveFlow?.agents) {
      for (const [id, ag] of liveFlow.agents.entries()) {
        agents.set(id, {
          agentId: ag.agentId,
          agentIndex: ag.agentIndex,
          status: ag.status,
          attempt: ag.attempt,
          passed: ag.passed,
        });
      }
    }

    const headline =
      (this.connection.turnActivityMessage?.() || '').trim() ||
      (isRunning ? (card?.content || '').trim() : '');

    return {
      isRunning,
      stageHeadline: headline,
      agents,
    };
  });

  public headerLiveStatus = computed<string | null>(() => {
    const snap = this.liveStageSnapshot();
    if (!snap.isRunning) {
      return null;
    }
    if (snap.stageHeadline) {
      return snap.stageHeadline;
    }
    let runningAgents = 0;
    for (const ag of snap.agents.values()) {
      if (ag.status !== 'completed' && ag.status !== 'failed') {
        runningAgents++;
      }
    }
    if (runningAgents > 0) {
      return `${runningAgents} ${runningAgents === 1 ? 'worker' : 'branches'} running`;
    }
    return 'Executing...';
  });

  public rootProposalNode = computed<ChatItem | null>(() => {
    const parentId = this.activeFlowItem()?.edges?.['parent_id'];
    if (parentId) {
      const hit = this.graphStore.nodes().get(parentId);
      if (hit && !hit.tombstoned) return hit;
    }
    const topLive = this.latestLayout().nodes.find(
      (node) => !node.isPlanned && node.y === 0 && node.data
    );
    return topLive?.data ?? null;
  });

  public branchSummaries = computed<FlowBranchSummary[]>(() =>
    buildFlowBranchSummaries({
      layoutNodes: this.latestLayout().nodes,
      flowItem: this.activeFlowItem(),
      workerPreview: this.pendingWorkerPreview(),
      config: this.stagePlanConfig(),
      liveStage: this.liveStageSnapshot(),
    })
  );

  public hasVerificationFailureInContext = computed<boolean>(() =>
    this.inspectorContextItems().some(
      (item) =>
        (item.type === 'candidate_resolution' &&
          (item.verificationStatus === 'verify_failed' || item.passed === false)) ||
        (item.type === 'flow_execution' && item.status === 'FAILED')
    )
  );

  public isPlanModified = computed<boolean>(() => {
    const base = this.baselinePlanConfig();
    if (!base) return false;
    return JSON.stringify(this.stagePlanConfig()) !== JSON.stringify(base);
  });

  public activeSelectionId = computed<string | null>(
    () => this.selectedPlannedStageId() || this.selectedNodeId()
  );

  public selectedPlannedStage = computed<PlannedFlowStageNode | null>(() => {
    const targetId = this.selectedPlannedStageId();
    if (!targetId) return null;
    const hit = this.latestLayout().nodes.find((node) => node.isPlanned && node.id === targetId);
    return hit?.planned ?? null;
  });

  public selectedBreadcrumbLabel = computed<string | null>(() => {
    const stage = this.selectedPlannedStage();
    if (stage) {
      return stage.agentId || stage.title;
    }
    const node = this.selectedNode();
    if (node) {
      const agentId = node.metadata?.['agent_id'];
      return agentId ? agentId : node.id.slice(0, 8);
    }
    return null;
  });

  public hasUnseenNewNodes = computed<boolean>(() => this.unseenNodeIds().size > 0);
  public unseenCount = computed<number>(() => this.unseenNodeIds().size);

  public liveNodeCount = computed<number>(
    () => this.latestLayout().nodes.filter((node) => !node.isPlanned).length
  );
  public plannedNodeCount = computed<number>(
    () => this.latestLayout().nodes.filter((node) => node.isPlanned).length
  );

  public subgraphNodes = computed<ChatItem[]>(() => {
    const local = this.localProjectionNodes();
    const layoutNodes = this.latestLayout()
      .nodes.map((node) => node.data)
      .filter((item): item is ChatItem => Boolean(item));
    const merged = new Map<string, ChatItem>();
    for (const item of [...layoutNodes, ...local]) {
      merged.set(item.id, item);
    }
    return Array.from(merged.values());
  });

  public inspectorContextItems = computed<ChatItem[]>(() => {
    const items = this.subgraphNodes();
    const flowCard = this.activeFlowItem();
    if (flowCard && !items.some((item) => item.id === flowCard.id)) {
      return [flowCard, ...items];
    }
    return items;
  });

  public actionRequiredNodeIds = computed<NodeIdSet>(() => {
    const strategy = this.pendingStrategy();
    const review = this.pendingReview();
    const scaffold = this.pendingScaffold();

    const set = new Set<string>();
    if (!strategy && !review && !scaffold) {
      return set;
    }

    for (const layoutNode of this.latestLayout().nodes) {
      if (
        layoutNode.data &&
        isNodeActionRequired(layoutNode.data, {
          pendingStrategy: strategy,
          pendingReview: review,
          pendingScaffold: scaffold,
        })
      ) {
        set.add(layoutNode.id);
      }
    }
    return set;
  });

  public selectedNode = computed<ChatItem | null>(() => {
    const targetId = this.selectedNodeId();
    if (!targetId) return null;
    const fromLayout = this.latestLayout().nodes.find((node) => node.id === targetId)?.data;
    if (fromLayout) return fromLayout;
    return this.graphStore.nodes().get(targetId) ?? null;
  });

  public diffLookup = computed<CandidateDiffLookup>(() => {
    this.workbench.materializedDiffs?.();
    return (candId: string, baseBranch?: string) =>
      this.workbench.getCachedCandidateDiff
        ? this.workbench.getCachedCandidateDiff(candId, baseBranch)
        : null;
  });

  public openedFilePreview = computed<WorkbenchFilePreview | null>(() => {
    const req = this.openedFileRequest();
    if (!req) return null;
    this.workbench.materializedFiles?.();
    return this.workbench.getCachedFilePreview
      ? this.workbench.getCachedFilePreview(req.path, req.ref, req.baseRef)
      : null;
  });

  public openedBaselineContent = computed<string | null>(() => {
    const req = this.openedFileRequest();
    if (!req || req.status === 'added') return null;
    this.workbench.materializedFiles?.();
    const baseBranch = req.baseRef || this.baseRef();
    const parentRef = resolveParentBaselineRef(req, baseBranch);
    const basePath = req.oldPath || req.path;
    const preview = this.workbench.getCachedFilePreview
      ? this.workbench.getCachedFilePreview(basePath, parentRef, baseBranch)
      : null;
    return preview ? preview.content : null;
  });

  public openedFileBlocks = computed<ChangeBlock[]>(() => {
    const req = this.openedFileRequest();
    if (!req) return [];
    const lookup = this.diffLookup();
    if (req.candidateId) {
      const records = lookup(req.candidateId, req.baseRef);
      const hit = records?.find((record) => record.path === req.path);
      if (hit) return hit.blocks;
    }
    const node = this.selectedNode();
    if (node) {
      const nodeChanges = extractNodeFileChanges(node, this.inspectorContextItems(), lookup);
      const match = nodeChanges.find((change) => change.path === req.path);
      if (match) return match.blocks;
    }
    return [];
  });

  constructor() {
    effect(() => {
      this.flowId();
      untracked(() => {
        this.sidebarFocus.set('overview');
        this.isOverviewCollapsed.set(false);
        this.selectedNodeId.set(null);
        this.selectedPlannedStageId.set(null);
        this.openedFileRequest.set(null);
        this.openedFileError.set(null);
        this.sidebarRecipeInspection.set(null);
        this.recipeError.set(null);
        this.expandedOverlayRecipeMode.set(null);
        this.followMode.set('auto');
        this.followBehavior.set('zoom-to-show');
        this.knownNodeIds.clear();
        this.lastAddedNodeIds = [];
        this.lastAutoFocusedActionId = null;
        this.didAutoDispatchPresetForTurn = false;
        this.unseenNodeIds.set(new Set<string>());

        const existingGlobalPlan = this.cognitive.activeFlowStagePlan?.() ?? null;
        const seeded = existingGlobalPlan ?? this.buildDefaultStagePlan(this.pendingWorkerPreview());
        this.stagePlanConfig.set(seeded);
        this.baselinePlanConfig.set({
          ...seeded,
          retainedFilePaths: [...seeded.retainedFilePaths],
          branchInstructions: { ...seeded.branchInstructions },
        });
      });
    });

    effect(() => {
      const preview = this.pendingWorkerPreview();
      if (!preview) return;
      untracked(() => {
        const seeded = this.buildDefaultStagePlan(preview);
        this.stagePlanConfig.set(seeded);
        this.baselinePlanConfig.set({
          ...seeded,
          retainedFilePaths: [...seeded.retainedFilePaths],
          branchInstructions: { ...seeded.branchInstructions },
        });
        this.cognitive.setFlowStagePlan?.(seeded);
      });
    });

    effect(() => {
      const strategyActive = this.pendingStrategy();
      if (!strategyActive) {
        this.didAutoDispatchPresetForTurn = false;
        return;
      }
      if (this.didAutoDispatchPresetForTurn) return;

      const cfg = this.stagePlanConfig();
      const canChal = this.pendingStrategyCanChallenge();
      const canMrg = this.pendingStrategyCanMerge();

      untracked(() => {
        if (cfg.challengePreset === 'auto' && canChal) {
          this.didAutoDispatchPresetForTurn = true;
          const downgraded: FlowStagePlanConfig = { ...cfg, challengePreset: 'on_demand' };
          this.stagePlanConfig.set(downgraded);
          this.cognitive.setFlowStagePlan?.(downgraded);
          this.connection.selectStrategy({
            strategy: DelegationStrategy.CHALLENGE,
            autoAccept: false,
            challengeRetention: cfg.challengeRetention,
          });
          return;
        }

        if (cfg.fanInPreset === 'merge' && canMrg) {
          this.didAutoDispatchPresetForTurn = true;
          this.connection.selectStrategy({
            strategy: DelegationStrategy.MERGE,
            autoAccept: cfg.autoAccept,
            ...(cfg.challengeRetention ? { challengeRetention: cfg.challengeRetention } : {}),
          });
          return;
        }

        if (cfg.fanInPreset !== 'ask_at_gate' && cfg.fanInPreset !== 'merge') {
          this.didAutoDispatchPresetForTurn = true;
          const mapped =
            cfg.fanInPreset === 'refine'
              ? DelegationStrategy.REFINE
              : cfg.fanInPreset === 'review'
                ? DelegationStrategy.REVIEW
                : DelegationStrategy.MANUAL;
          this.connection.selectStrategy({
            strategy: mapped,
            autoAccept: cfg.fanInPreset === 'refine' ? cfg.autoAccept : false,
            ...(cfg.challengeRetention ? { challengeRetention: cfg.challengeRetention } : {}),
          });
        }
      });
    });

    effect(() => {
      const behavior = this.followBehavior();
      const mode = this.followMode();
      if (mode === 'auto' && behavior) {
        untracked(() => this.focusLatestNodes());
      }
    });

    effect(() => {
      const actionIds = this.actionRequiredNodeIds();
      const mode = this.followMode();
      if (actionIds.size === 0) {
        this.lastAutoFocusedActionId = null;
        return;
      }
      if (mode !== 'auto') {
        return;
      }
      const layoutNodes = this.latestLayout().nodes;
      const matching = layoutNodes.filter((node) => actionIds.has(node.id));
      if (matching.length === 0) {
        return;
      }
      const deepest = matching.reduce((best, curr) => (curr.y >= best.y ? curr : best));
      if (this.lastAutoFocusedActionId === deepest.id) {
        return;
      }
      this.lastAutoFocusedActionId = deepest.id;
      untracked(() => {
        this.selectedPlannedStageId.set(null);
        this.selectedNodeId.set(deepest.id);
        this.sidebarFocus.set('node');
        this.focusLatestNodes([deepest.id]);
      });
    });

    effect(() => {
      const node = this.selectedNode();
      const contextItems = this.inspectorContextItems();
      if (!node) return;
      untracked(() => {
        void this.hydrateNodeDiffRanges(node, contextItems);
      });
    });

    afterNextRender(() => {
      if (this.latestLayout().nodes.length > 0) {
        this.focusLatestNodes();
      }
    });
  }

  private buildDefaultStagePlan(workerPreview: PreviewContext | null): FlowStagePlanConfig {
    const settings = this.workspace.spaceSettings?.();
    const challengeTrigger =
      settings?.challengeTrigger || this.workspace.defaultChallengeTrigger?.();
    const challengeRetention =
      settings?.challengeRetention || this.workspace.defaultChallengeRetention?.();

    return createDefaultStagePlanConfig({
      flowItem: this.activeFlowItem(),
      workerPreview,
      supportsChallenge: this.supportsChallenge(),
      challengeTrigger,
      challengeRetention,
    });
  }

  private getViewportDimensions(): { width: number; height: number } {
    const containerEl = this.viewportContainer()?.nativeElement;
    if (!containerEl) {
      return { width: 800, height: 600 };
    }
    const rect = containerEl.getBoundingClientRect?.();
    return {
      width: containerEl.clientWidth || rect?.width || 800,
      height: containerEl.clientHeight || rect?.height || 600,
    };
  }

  private async hydrateNodeDiffRanges(node: ChatItem, contextItems: ChatItem[]): Promise<void> {
    if (typeof this.workbench.materializeCandidateDiff !== 'function') {
      return;
    }
    const changes = extractNodeFileChanges(node, contextItems);
    if (changes.length === 0) return;

    const candidatePairs = new Map<string, string | undefined>();
    for (const change of changes) {
      if (change.candidateId) {
        const normId = normalizeCandidateId(change.candidateId);
        if (normId && !candidatePairs.has(normId)) {
          candidatePairs.set(normId, change.baseRef);
        }
      }
    }
    if (candidatePairs.size === 0) return;

    this.isHydratingSelectedNode.set(true);
    try {
      await Promise.all(
        Array.from(candidatePairs.entries()).map(([candId, baseRef]) =>
          this.workbench.materializeCandidateDiff(candId, baseRef).catch(() => [])
        )
      );
    } finally {
      if (this.selectedNode()?.id === node.id) {
        this.isHydratingSelectedNode.set(false);
      }
    }
  }

  public onReturnToParentGraph(): void {
    this.flowStore?.returnToParentGraph?.();
    this.returnToParent.emit();
  }

  public selectOverview(animate = true): void {
    this.selectedNodeId.set(null);
    this.selectedPlannedStageId.set(null);
    this.sidebarFocus.set('overview');
    this.isOverviewCollapsed.set(false);
    this.followBehavior.set('zoom-to-show');
    this.fitGraphToViewport(animate);
  }

  public fitAllNodes(): void {
    this.selectOverview(true);
  }

  public fitGraphToViewport(animate = false): void {
    const nodes = this.latestLayout().nodes;
    const canvas = this.graphView()?.canvasRef();
    if (!nodes.length || !canvas) return;

    const bounds = computeBounds(
      nodes.map((node) => ({
        x: node.x,
        y: node.y,
        width: FLOW_NODE_WIDTH,
        height: FLOW_NODE_HEIGHT,
      }))
    );
    if (!bounds) return;

    const { width, height } = this.getViewportDimensions();
    canvas.fitBounds(bounds, width, height, 52, animate);
  }

  public toggleOverviewCollapse(): void {
    this.isOverviewCollapsed.update((collapsed) => !collapsed);
  }

  public enableAutoFollow(): void {
    this.followBehavior.set('pan');
    this.setFollowMode('auto');
  }

  public setFollowMode(mode: GraphFollowMode): void {
    this.followMode.set(mode);
    if (mode === 'auto') {
      this.unseenNodeIds.set(new Set<string>());
      this.focusLatestNodes();
    }
  }

  public onUserViewportMoved(): void {
    if (this.followMode() !== 'manual') {
      this.followMode.set('manual');
    }
  }

  public jumpToLatestNodes(): void {
    const unseen = Array.from(this.unseenNodeIds());
    if (unseen.length > 0) {
      this.lastAddedNodeIds = unseen;
    }
    this.followBehavior.set('pan');
    this.followMode.set('auto');
    this.unseenNodeIds.set(new Set<string>());
    this.focusLatestNodes();
  }

  public onNodeSelected(node: ChatItem): void {
    this.recipeInspectNonce++;
    this.selectedPlannedStageId.set(null);
    this.selectedNodeId.set(node.id);
    this.sidebarFocus.set('node');
    this.sidebarRecipeInspection.set(null);
    this.recipeError.set(null);
    this.expandedOverlayRecipeMode.set(null);
  }

  public onPlannedStageSelected(stage: PlannedFlowStageNode): void {
    this.selectedNodeId.set(null);
    this.selectedPlannedStageId.set(stage.id);
    this.sidebarFocus.set('planned');
    this.expandedOverlayRecipeMode.set(null);
  }

  public onNodeZoomRequested(node: LayoutNode): void {
    const canvas = this.graphView()?.canvasRef();
    if (!canvas) return;

    this.followMode.set('manual');
    const { width, height } = this.getViewportDimensions();
    const allRects = this.latestLayout().nodes.map((n) => ({
      x: n.x,
      y: n.y,
      width: FLOW_NODE_WIDTH,
      height: FLOW_NODE_HEIGHT,
    }));

    canvas.zoomToNodeWithNeighbors(
      {
        x: node.x,
        y: node.y,
        width: FLOW_NODE_WIDTH,
        height: FLOW_NODE_HEIGHT,
      },
      allRects,
      width,
      height,
      { neighborPeekPx: 38, padding: 28, animate: true }
    );
  }

  public onRootProposalSelected(root: ChatItem): void {
    this.onNodeSelected(root);
    const recId = root.metadata?.['context_recipe_id']?.trim();
    if (recId) {
      void this.onInspectRecipe(recId, 'compare');
    }
    this.centerLayoutNodeById(root.id);
  }

  public onBranchSelectedFromOverview(agentId: string): void {
    const nodes = this.latestLayout().nodes;
    const plannedBranch = nodes.find(
      (node) => node.isPlanned && node.planned?.kind === 'branch' && node.planned.agentId === agentId
    );
    if (plannedBranch?.planned) {
      this.onPlannedStageSelected(plannedBranch.planned);
      this.centerLayoutNodeById(plannedBranch.id);
      return;
    }

    const liveForAgent = nodes.filter(
      (node) => !node.isPlanned && node.data?.metadata?.['agent_id'] === agentId
    );
    if (liveForAgent.length > 0) {
      const target = liveForAgent.reduce((best, cur) => (cur.y >= best.y ? cur : best));
      if (target.data) {
        this.onNodeSelected(target.data);
        this.centerLayoutNodeById(target.id);
      }
    }
  }

  private centerLayoutNodeById(nodeId: string): void {
    const hit = this.latestLayout().nodes.find((node) => node.id === nodeId);
    const canvas = this.graphView()?.canvasRef();
    if (!hit || !canvas) return;
    this.followMode.set('manual');
    const { width, height } = this.getViewportDimensions();
    canvas.focusRect(
      { x: hit.x, y: hit.y, width: FLOW_NODE_WIDTH, height: FLOW_NODE_HEIGHT },
      width,
      height,
      { animate: true }
    );
  }

  public onStagePlanConfigChange(next: FlowStagePlanConfig): void {
    this.stagePlanConfig.set(next);
    this.cognitive.setFlowStagePlan?.(next);
  }

  public resetBlueprintEdits(): void {
    const base = this.baselinePlanConfig();
    if (base) {
      const restored: FlowStagePlanConfig = {
        ...base,
        retainedFilePaths: [...base.retainedFilePaths],
        branchInstructions: { ...base.branchInstructions },
      };
      this.stagePlanConfig.set(restored);
      this.cognitive.setFlowStagePlan?.(restored);
    }
  }

  public submitBlueprintLaunch(approved: boolean): void {
    const preview = this.pendingWorkerPreview();
    if (!approved) {
      this.cognitive.setFlowStagePlan?.(null);
      this.connection.submitContextApproval?.(false);
      this.blueprintClosed.emit();
      return;
    }

    const cfg = this.stagePlanConfig();
    const baselineInstructions = this.baselinePlanConfig()?.branchInstructions ?? {};
    const editedBranchInstructions: Record<string, string> = {};
    for (const [agentId, instruction] of Object.entries(cfg.branchInstructions)) {
      const trimmed = instruction.trim();
      if (trimmed && trimmed !== (baselineInstructions[agentId] || '').trim()) {
        editedBranchInstructions[agentId] = trimmed;
      }
    }

    const allHistoryIndices = (preview?.recentHistory ?? []).map((_, idx) => idx);
    this.cognitive.setFlowStagePlan?.(cfg);
    this.connection.submitContextApproval?.(
      true,
      cfg.retainedFilePaths,
      allHistoryIndices,
      editedBranchInstructions,
      cfg
    );
    this.followMode.set('auto');
    this.followBehavior.set('pan');
  }

  public onStrategySelected(decision: StrategySelectionEvent): void {
    this.connection.selectStrategy(decision);
  }

  public onReviewDecided(decision: ReviewDecisionEvent): void {
    this.connection.submitReview(decision);
  }

  public onScaffoldDecided(decision: ScaffoldDecisionInput): void {
    this.connection.submitScaffoldDecision(decision);
  }

  public closeInspector(): void {
    this.fileInspectNonce++;
    this.recipeInspectNonce++;
    this.selectedNodeId.set(null);
    this.selectedPlannedStageId.set(null);
    this.sidebarFocus.set('overview');
    this.openedFileRequest.set(null);
    this.openedFileError.set(null);
    this.sidebarRecipeInspection.set(null);
    this.recipeError.set(null);
    this.expandedOverlayRecipeMode.set(null);
  }

  public closeFileViewer(): void {
    this.fileInspectNonce++;
    this.openedFileRequest.set(null);
    this.openedFileError.set(null);
  }

  public closeRecipeViewer(): void {
    this.expandedOverlayRecipeMode.set(null);
  }

  public async onInspectRecipe(
    recipeId: string,
    mode: ContextInspectionMode = 'compare'
  ): Promise<void> {
    if (!recipeId) return;
    const reqNonce = ++this.recipeInspectNonce;
    this.recipeError.set(null);

    if (typeof this.cognitive.inspectContextRecipe !== 'function') {
      this.recipeError.set('Context recipe inspection is unavailable.');
      return;
    }

    const fetchMode: 'compare' | 'sent' = mode === 'sent' ? 'sent' : 'compare';
    const activeChatId = this.workspace.activeChatId() || undefined;
    const cached = this.cognitive.getCachedContextRecipe?.(recipeId, activeChatId, fetchMode);
    if (cached) {
      this.sidebarRecipeInspection.set(cached);
    }

    this.isLoadingRecipe.set(!cached);
    try {
      const result = await this.cognitive.inspectContextRecipe(recipeId, {
        chatId: activeChatId,
        mode: fetchMode,
      });
      if (
        reqNonce === this.recipeInspectNonce &&
        this.selectedNode()?.metadata?.['context_recipe_id']?.trim() === recipeId
      ) {
        this.sidebarRecipeInspection.set(result);
      }
    } catch {
      if (reqNonce === this.recipeInspectNonce && !this.sidebarRecipeInspection()) {
        this.recipeError.set(`Failed to load context recipe ${recipeId}`);
      }
    } finally {
      if (reqNonce === this.recipeInspectNonce) {
        this.isLoadingRecipe.set(false);
      }
    }
  }

  public onExpandRecipeOverlay(ev: { recipeId: string; mode: ContextInspectionMode }): void {
    this.openedFileRequest.set(null);
    this.expandedOverlayRecipeMode.set(ev.mode);
    if (!this.sidebarRecipeInspection()) {
      void this.onInspectRecipe(ev.recipeId, ev.mode);
    }
  }

  public async onInspectFile(req: NodeInspectorFileRequest): Promise<void> {
    if (!req.path || !req.ref) return;
    const reqNonce = ++this.fileInspectNonce;
    this.expandedOverlayRecipeMode.set(null);
    this.openedFileRequest.set(req);
    this.openedFileError.set(null);
    this.isLoadingOpenedFile.set(true);

    const baseBranch = req.baseRef || this.baseRef();
    const parentRef = resolveParentBaselineRef(req, baseBranch);

    try {
      const tasks: Promise<unknown>[] = [];

      if (req.candidateId && typeof this.workbench.materializeCandidateDiff === 'function') {
        tasks.push(
          this.workbench.materializeCandidateDiff(req.candidateId, baseBranch).catch(() => [])
        );
      }

      if (req.status !== 'deleted' && typeof this.workbench.inspectFile === 'function') {
        tasks.push(this.workbench.inspectFile(req.path, req.ref, baseBranch));
      }

      if (req.status !== 'added' && typeof this.workbench.inspectFile === 'function') {
        const basePath = req.oldPath || req.path;
        tasks.push(
          this.workbench.inspectFile(basePath, parentRef, baseBranch).catch(() => null)
        );
      }

      await Promise.all(tasks);
    } catch {
      if (reqNonce === this.fileInspectNonce && this.openedFileRequest()?.path === req.path) {
        this.openedFileError.set(`Failed to load ${req.path} at ${req.ref}`);
      }
    } finally {
      if (reqNonce === this.fileInspectNonce && this.openedFileRequest()?.path === req.path) {
        this.isLoadingOpenedFile.set(false);
      }
    }
  }

  public onLayoutChanged(layoutResult: GraphLayoutResult): void {
    this.latestLayout.set(layoutResult);

    const plannedId = this.selectedPlannedStageId();
    if (plannedId && !layoutResult.nodes.some((node) => node.isPlanned && node.id === plannedId)) {
      this.selectedPlannedStageId.set(null);
      if (this.sidebarFocus() === 'planned') {
        this.sidebarFocus.set('overview');
      }
    }

    const addedIds: string[] = [];
    for (const node of layoutResult.nodes) {
      if (!node.isPlanned && !this.knownNodeIds.has(node.id)) {
        this.knownNodeIds.add(node.id);
        addedIds.push(node.id);
      }
    }

    if (addedIds.length === 0) {
      if (this.followMode() === 'auto' && this.followBehavior() === 'zoom-to-show') {
        this.fitGraphToViewport(false);
      }
      return;
    }

    this.lastAddedNodeIds = addedIds;

    if (this.followMode() === 'manual') {
      this.unseenNodeIds.update((prev) => {
        const next = new Set(prev);
        for (const id of addedIds) {
          next.add(id);
        }
        return next;
      });
      return;
    }

    this.focusLatestNodes(addedIds);
  }

  private resolveTargetNodes(nodes: LayoutNode[], candidateIds?: string[]): LayoutNode[] {
    const liveOnly = nodes.filter((node) => !node.isPlanned);
    const pool = liveOnly.length > 0 ? liveOnly : nodes;

    const ids = candidateIds && candidateIds.length > 0 ? candidateIds : this.lastAddedNodeIds;
    if (ids.length > 0) {
      const idSet = new Set(ids);
      const matched = pool.filter((node) => idSet.has(node.id));
      if (matched.length > 0) {
        const maxAddedY = Math.max(...matched.map((node) => node.y));
        return matched.filter((node) => node.y === maxAddedY);
      }
    }

    const maxY = Math.max(...pool.map((node) => node.y));
    return pool.filter((node) => node.y === maxY);
  }

  public focusLatestNodes(addedIds?: string[]): void {
    const nodes = this.latestLayout().nodes;
    const canvas = this.graphView()?.canvasRef();
    const containerEl = this.viewportContainer()?.nativeElement;
    if (!nodes.length || !canvas || !containerEl) return;

    if (this.followBehavior() === 'zoom-to-show') {
      this.fitGraphToViewport(false);
      return;
    }

    const { width, height } = this.getViewportDimensions();
    const targets = this.resolveTargetNodes(nodes, addedIds);
    const minTargetX = Math.min(...targets.map((node) => node.x));
    const maxTargetX = Math.max(...targets.map((node) => node.x + FLOW_NODE_WIDTH));
    const minTargetY = Math.min(...targets.map((node) => node.y));
    const maxTargetY = Math.max(...targets.map((node) => node.y + FLOW_NODE_HEIGHT));

    const zoom = canvas.zoom();
    const centerX = (minTargetX + maxTargetX) / 2;
    const centerY = (minTargetY + maxTargetY) / 2;
    canvas.panX.set(width / 2 - centerX * zoom);
    canvas.panY.set(height / 2 - centerY * zoom);
  }
}