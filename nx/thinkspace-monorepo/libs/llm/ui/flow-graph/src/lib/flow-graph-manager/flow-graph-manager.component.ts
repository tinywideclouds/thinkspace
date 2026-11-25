import {
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  GraphStore,
  ThinkspaceStateService,
  WorkbenchService,
  ChatItem,
} from '@org/llm-state-chat';
import { NodeInspectorComponent, NodeInspectorFileRequest } from '@org/llm-ui-core';
import {
  FLOW_NODE_HEIGHT,
  FLOW_NODE_WIDTH,
  FlowGraphComponent,
  GraphLayoutResult,
} from '../flow-graph/flow-graph.component';

export type GraphFollowMode = 'auto' | 'manual';
export type GraphFollowBehavior = 'pan' | 'zoom-to-show';

@Component({
  selector: 'llm-flow-graph-manager',
  standalone: true,
  imports: [CommonModule, FlowGraphComponent, NodeInspectorComponent],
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

  public flowId = input.required<string>();

  public viewportContainer = viewChild<ElementRef<HTMLElement>>('viewportContainer');
  public graphView = viewChild<FlowGraphComponent>('graphView');

  public selectedNodeId = signal<string | null>(null);
  public followMode = signal<GraphFollowMode>('auto');
  public followBehavior = signal<GraphFollowBehavior>('pan');

  private knownNodeIds = new Set<string>();
  private unseenNodeIds = signal<Set<string>>(new Set());
  private latestLayout = signal<GraphLayoutResult>({ nodes: [], edges: [] });

  public hasUnseenNewNodes = computed<boolean>(() => this.unseenNodeIds().size > 0);
  public unseenCount = computed<number>(() => this.unseenNodeIds().size);

  public subgraphNodes = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const id = this.flowId();
    if (!spaceId || !chatId || !id) return [];
    return this.graphStore.getProjectionItems({ spaceId, chatId, projectionId: id });
  });

  public selectedNode = computed<ChatItem | null>(() => {
    const targetId = this.selectedNodeId();
    if (!targetId) return null;
    const fromLayout = this.latestLayout().nodes.find(n => n.id === targetId)?.data;
    if (fromLayout) return fromLayout;
    return this.graphStore.nodes().get(targetId) ?? null;
  });

  constructor() {
    effect(() => {
      this.flowId();
      untracked(() => {
        this.selectedNodeId.set(null);
        this.followMode.set('auto');
        this.knownNodeIds.clear();
        this.unseenNodeIds.set(new Set());
      });
    });
  }

  public setFollowMode(mode: GraphFollowMode): void {
    this.followMode.set(mode);
    if (mode === 'auto') {
      this.unseenNodeIds.set(new Set());
      this.focusLatestNodes();
    }
  }

  public onUserViewportMoved(): void {
    if (this.followMode() !== 'manual') {
      this.followMode.set('manual');
    }
  }

  public jumpToLatestNodes(): void {
    this.followMode.set('auto');
    this.unseenNodeIds.set(new Set());
    this.focusLatestNodes();
  }

  public onNodeSelected(node: ChatItem): void {
    this.selectedNodeId.set(node.id);
  }

  public async onInspectFile(req: NodeInspectorFileRequest): Promise<void> {
    if (!req.path || !req.ref) return;
    try {
      await this.workbench.selectFile(req.path, req.ref);
    } catch {
      // WorkbenchService records fileError signal on failure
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

    if (this.followMode() === 'manual') {
      this.unseenNodeIds.update(prev => {
        const next = new Set(prev);
        for (const id of addedIds) {
          next.add(id);
        }
        return next;
      });
      return;
    }

    this.focusLatestNodes();
  }

  private focusLatestNodes(): void {
    const nodes = this.latestLayout().nodes;
    const canvas = this.graphView()?.canvasRef();
    const containerEl = this.viewportContainer()?.nativeElement;
    if (!nodes.length || !canvas || !containerEl) return;

    const latest = nodes[nodes.length - 1];
    const width = containerEl.clientWidth || 800;
    const height = containerEl.clientHeight || 600;

    if (this.followBehavior() === 'zoom-to-show') {
      const minX = Math.min(...nodes.map(n => n.x));
      const maxX = Math.max(...nodes.map(n => n.x + FLOW_NODE_WIDTH));
      const minY = Math.min(...nodes.map(n => n.y));
      const maxY = Math.max(...nodes.map(n => n.y + FLOW_NODE_HEIGHT));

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

    const zoom = canvas.zoom();
    const centerX = latest.x + FLOW_NODE_WIDTH / 2;
    const centerY = latest.y + FLOW_NODE_HEIGHT / 2;
    canvas.panX.set(width / 2 - centerX * zoom);
    canvas.panY.set(height / 2 - centerY * zoom);
  }
}