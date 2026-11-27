import {
  Component,
  ElementRef,
  afterNextRender,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { ChangeBlock } from '@org/core-file-utils';
import {
  CandidateDiffLookup,
  ChatConnectionService,
  ChatItem,
  CognitiveStore,
  ContextRecipeComparison,
  GraphStore,
  ThinkspaceStateService,
  WorkbenchFilePreview,
  WorkbenchService,
  extractNodeFileChanges,
  normalizeCandidateId,
} from '@org/llm-state-chat';
import {
  ContextInspectionMode,
  ContextInspectorComponent,
  FileViewerComponent,
  ReviewDecisionEvent,
  StrategySelectionEvent,
} from '@org/llm-ui-core';
import {
  NodeInspectorComponent,
  NodeInspectorFileRequest,
  isNodeActionRequired,
} from '@org/llm-ui-node-inspector';
import {
  FLOW_NODE_HEIGHT,
  FLOW_NODE_WIDTH,
  FlowGraphComponent,
  GraphLayoutResult,
  LayoutNode,
  NodeIdSet,
} from '../flow-graph/flow-graph.component';

export type GraphFollowMode = 'auto' | 'manual';
export type GraphFollowBehavior = 'pan' | 'zoom-to-show';

type HtmlContainerRef = ElementRef<HTMLElement>;

function resolveParentBaselineRef(req: NodeInspectorFileRequest, fallbackBranch: string): string {
  const trimmedRef = req.ref.trim();
  if (
    req.candidateId ||
    trimmedRef.startsWith('candidate/') ||
    trimmedRef.startsWith('proposal-')
  ) {
    return `${trimmedRef}~1`;
  }
  return req.baseRef || fallbackBranch || 'main';
}

@Component({
  selector: 'llm-flow-graph-manager',
  standalone: true,
  imports: [
    CommonModule,
    FlowGraphComponent,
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
  private graphStore = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);
  private cognitive = inject(CognitiveStore);
  private connection = inject(ChatConnectionService);

  public flowId = input.required<string>();

  public viewportContainer = viewChild<HtmlContainerRef>('viewportContainer');
  public graphView = viewChild<FlowGraphComponent>('graphView');

  public selectedNodeId = signal<string | null>(null);
  public followMode = signal<GraphFollowMode>('auto');
  public followBehavior = signal<GraphFollowBehavior>('pan');
  public isHydratingSelectedNode = signal<boolean>(false);

  public openedFileRequest = signal<NodeInspectorFileRequest | null>(null);
  public isLoadingOpenedFile = signal<boolean>(false);
  public openedFileError = signal<string | null>(null);

  public openedRecipeId = signal<string | null>(null);
  public recipeInspection = signal<ContextRecipeComparison | null>(null);
  public isLoadingRecipe = signal<boolean>(false);
  public recipeError = signal<string | null>(null);

  private knownNodeIds = new Set<string>();
  private lastAddedNodeIds: string[] = [];
  private lastAutoFocusedActionId: string | null = null;
  private unseenNodeIds = signal(new Set<string>());
  private latestLayout = signal<GraphLayoutResult>({ nodes: [], edges: [] });

  public pendingStrategy = this.cognitive.pendingStrategy;
  public pendingReview = this.cognitive.pendingReview;
  public pendingTransition = this.cognitive.pendingTransition;

  public hasUnseenNewNodes = computed<boolean>(() => this.unseenNodeIds().size > 0);
  public unseenCount = computed<number>(() => this.unseenNodeIds().size);

  public subgraphNodes = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const id = this.flowId();
    if (!spaceId || !chatId || !id) return [];
    const local = this.graphStore.getProjectionItems({ spaceId, chatId, projectionId: id });
    const layoutNodes = this.latestLayout().nodes.map((n) => n.data);
    const merged = new Map<string, ChatItem>();
    for (const item of [...layoutNodes, ...local]) {
      merged.set(item.id, item);
    }
    return Array.from(merged.values());
  });

  public actionRequiredNodeIds = computed<NodeIdSet>(() => {
    const strategy = this.pendingStrategy();
    const review = this.pendingReview();
    const transition = this.pendingTransition();

    const set = new Set<string>();
    if (!strategy && !review && !transition) {
      return set;
    }

    for (const ln of this.latestLayout().nodes) {
      if (
        isNodeActionRequired(ln.data, {
          pendingStrategy: strategy,
          pendingReview: review,
          pendingTransition: transition,
        })
      ) {
        set.add(ln.id);
      }
    }
    return set;
  });

  public selectedNode = computed<ChatItem | null>(() => {
    const targetId = this.selectedNodeId();
    if (!targetId) return null;
    const fromLayout = this.latestLayout().nodes.find((n) => n.id === targetId)?.data;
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
    const baseBranch = req.baseRef || this.workbench.baseRef?.() || 'main';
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
      const hit = records?.find((r) => r.path === req.path);
      if (hit) return hit.blocks;
    }
    const node = this.selectedNode();
    if (node) {
      const nodeChanges = extractNodeFileChanges(node, this.subgraphNodes(), lookup);
      const match = nodeChanges.find((c) => c.path === req.path);
      if (match) return match.blocks;
    }
    return [];
  });

  constructor() {
    effect(() => {
      this.flowId();
      untracked(() => {
        this.selectedNodeId.set(null);
        this.openedFileRequest.set(null);
        this.openedFileError.set(null);
        this.openedRecipeId.set(null);
        this.recipeInspection.set(null);
        this.recipeError.set(null);
        this.followMode.set('auto');
        this.knownNodeIds.clear();
        this.lastAddedNodeIds = [];
        this.lastAutoFocusedActionId = null;
        this.unseenNodeIds.set(new Set<string>());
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
      const matching = layoutNodes.filter((n) => actionIds.has(n.id));
      if (matching.length === 0) {
        return;
      }
      const deepest = matching.reduce((best, curr) => (curr.y >= best.y ? curr : best));
      if (this.lastAutoFocusedActionId === deepest.id) {
        return;
      }
      this.lastAutoFocusedActionId = deepest.id;
      untracked(() => {
        this.selectedNodeId.set(deepest.id);
        this.focusLatestNodes([deepest.id]);
      });
    });

    effect(() => {
      const node = this.selectedNode();
      const context = this.subgraphNodes();
      if (!node) return;
      untracked(() => {
        void this.hydrateNodeDiffRanges(node, context);
      });
    });

    afterNextRender(() => {
      if (this.followMode() === 'auto' && this.latestLayout().nodes.length > 0) {
        this.focusLatestNodes();
      }
    });
  }

  private async hydrateNodeDiffRanges(node: ChatItem, context: ChatItem[]): Promise<void> {
    if (typeof this.workbench.materializeCandidateDiff !== 'function') {
      return;
    }
    const changes = extractNodeFileChanges(node, context);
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
    this.followMode.set('auto');
    this.unseenNodeIds.set(new Set<string>());
    this.focusLatestNodes();
  }

  public onNodeSelected(node: ChatItem): void {
    this.selectedNodeId.set(node.id);
    this.openedRecipeId.set(null);
    this.recipeInspection.set(null);
    this.recipeError.set(null);
  }

  public onStrategySelected(decision: StrategySelectionEvent): void {
    this.connection.selectStrategy(decision);
  }

  public onReviewDecided(decision: ReviewDecisionEvent): void {
    this.connection.submitReview(decision);
  }

  public onTransitionDecided(approved: boolean): void {
    this.connection.submitTransitionDecision(approved);
  }

  public closeInspector(): void {
    this.selectedNodeId.set(null);
    this.openedFileRequest.set(null);
    this.openedFileError.set(null);
    this.openedRecipeId.set(null);
    this.recipeInspection.set(null);
    this.recipeError.set(null);
  }

  public closeFileViewer(): void {
    this.openedFileRequest.set(null);
    this.openedFileError.set(null);
  }

  public closeRecipeViewer(): void {
    this.openedRecipeId.set(null);
    this.recipeInspection.set(null);
    this.recipeError.set(null);
  }

  public async onInspectRecipe(
    recipeId: string,
    mode: ContextInspectionMode = 'compare'
  ): Promise<void> {
    if (!recipeId) return;
    this.openedFileRequest.set(null);
    this.openedRecipeId.set(recipeId);
    this.recipeError.set(null);

    if (typeof this.workbench.inspectContextRecipe !== 'function') {
      this.recipeError.set('Context recipe inspection is unavailable.');
      return;
    }

    const fetchMode: 'compare' | 'sent' = mode === 'sent' ? 'sent' : 'compare';
    const cached = this.workbench.getCachedContextRecipe?.(recipeId, undefined, fetchMode);
    if (cached) {
      this.recipeInspection.set(cached);
    }

    this.isLoadingRecipe.set(!cached);
    try {
      const result = await this.workbench.inspectContextRecipe(recipeId, { mode: fetchMode });
      if (this.openedRecipeId() === recipeId) {
        this.recipeInspection.set(result);
      }
    } catch {
      if (this.openedRecipeId() === recipeId && !this.recipeInspection()) {
        this.recipeError.set(`Failed to load context recipe ${recipeId}`);
      }
    } finally {
      if (this.openedRecipeId() === recipeId) {
        this.isLoadingRecipe.set(false);
      }
    }
  }

  public async onInspectFile(req: NodeInspectorFileRequest): Promise<void> {
    if (!req.path || !req.ref) return;
    this.openedRecipeId.set(null);
    this.recipeInspection.set(null);
    this.openedFileRequest.set(req);
    this.openedFileError.set(null);
    this.isLoadingOpenedFile.set(true);

    const baseBranch = req.baseRef || this.workbench.baseRef?.() || 'main';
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
      if (this.openedFileRequest()?.path === req.path) {
        this.openedFileError.set(`Failed to load ${req.path} at ${req.ref}`);
      }
    } finally {
      if (this.openedFileRequest()?.path === req.path) {
        this.isLoadingOpenedFile.set(false);
      }
    }
  }

  public onLayoutChanged(layoutResult: GraphLayoutResult): void {
    this.latestLayout.set(layoutResult);

    const addedIds: string[] = [];
    for (const node of layoutResult.nodes) {
      if (!this.knownNodeIds.has(node.id)) {
        this.knownNodeIds.add(node.id);
        addedIds.push(node.id);
      }
    }

    if (addedIds.length === 0) return;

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
    const ids = candidateIds && candidateIds.length > 0 ? candidateIds : this.lastAddedNodeIds;
    if (ids.length > 0) {
      const idSet = new Set(ids);
      const matched = nodes.filter((n) => idSet.has(n.id));
      if (matched.length > 0) {
        const maxAddedY = Math.max(...matched.map((n) => n.y));
        return matched.filter((n) => n.y === maxAddedY);
      }
    }

    const maxY = Math.max(...nodes.map((n) => n.y));
    return nodes.filter((n) => n.y === maxY);
  }

  public focusLatestNodes(addedIds?: string[]): void {
    const nodes = this.latestLayout().nodes;
    const canvas = this.graphView()?.canvasRef();
    const containerEl = this.viewportContainer()?.nativeElement;
    if (!nodes.length || !canvas || !containerEl) return;

    const rect = containerEl.getBoundingClientRect?.();
    const width = containerEl.clientWidth || rect?.width || 800;
    const height = containerEl.clientHeight || rect?.height || 600;

    if (this.followBehavior() === 'zoom-to-show') {
      const minX = Math.min(...nodes.map((n) => n.x));
      const maxX = Math.max(...nodes.map((n) => n.x + FLOW_NODE_WIDTH));
      const minY = Math.min(...nodes.map((n) => n.y));
      const maxY = Math.max(...nodes.map((n) => n.y + FLOW_NODE_HEIGHT));

      const spanX = Math.max(FLOW_NODE_WIDTH, maxX - minX + 120);
      const spanY = Math.max(FLOW_NODE_HEIGHT, maxY - minY + 140);
      const targetZoom = Math.max(
        canvas.MIN_ZOOM,
        Math.min(1, Math.min(width / spanX, height / spanY))
      );

      canvas.zoom.set(targetZoom);
      canvas.panX.set(width / 2 - ((minX + maxX) / 2) * targetZoom);
      canvas.panY.set(height / 2 - ((minY + maxY) / 2) * targetZoom);
      return;
    }

    const targets = this.resolveTargetNodes(nodes, addedIds);
    const minTargetX = Math.min(...targets.map((n) => n.x));
    const maxTargetX = Math.max(...targets.map((n) => n.x + FLOW_NODE_WIDTH));
    const minTargetY = Math.min(...targets.map((n) => n.y));
    const maxTargetY = Math.max(...targets.map((n) => n.y + FLOW_NODE_HEIGHT));

    const zoom = canvas.zoom();
    const centerX = (minTargetX + maxTargetX) / 2;
    const centerY = (minTargetY + maxTargetY) / 2;
    canvas.panX.set(width / 2 - centerX * zoom);
    canvas.panY.set(height / 2 - centerY * zoom);
  }
}