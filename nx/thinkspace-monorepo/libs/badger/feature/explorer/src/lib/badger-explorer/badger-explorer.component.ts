import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  OnInit,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { BadgerExplorerStore } from '@org/badger-state';
import {
  BadgerGraphLayoutResult,
  BadgerGraphViewComponent,
  BadgerKeyBrowserComponent,
  BadgerRecordInspectorComponent,
  BadgerUiGraphNode,
} from '@org/badger-ui';
import { PositionedDagNode } from '@org/core-ui-graph';

@Component({
  selector: 'badger-explorer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  providers: [BadgerExplorerStore],
  imports: [
    BadgerKeyBrowserComponent,
    BadgerGraphViewComponent,
    BadgerRecordInspectorComponent,
  ],
  host: { class: 'block w-full h-full' },
  templateUrl: './badger-explorer.component.html',
})
export class BadgerExplorerComponent implements OnInit {
  public readonly store = inject(BadgerExplorerStore);

  public readonly preferredStore = input<string>('');
  public readonly initialPrefix = input<string>('');
  public readonly initialScopeFilter = input<string>('');
  public readonly showCloseButton = input<boolean>(true);

  public readonly closed = output<void>();

  public readonly viewportContainer =
    viewChild<ElementRef<HTMLElement>>('viewportContainer');
  public readonly graphView = viewChild<BadgerGraphViewComponent>('graphView');

  public readonly latestLayout = signal<BadgerGraphLayoutResult | null>(null);
  private lastFittedSignature = '';

  public ngOnInit(): void {
    this.store.initialize({
      preferredStore: this.preferredStore(),
      initialPrefix: this.initialPrefix(),
      initialScopeFilter: this.initialScopeFilter(),
    });
  }

  private getViewportSize(): { width: number; height: number } {
    const el = this.viewportContainer()?.nativeElement;
    if (!el) {
      return { width: 900, height: 600 };
    }
    const rect = el.getBoundingClientRect?.() ?? { width: 900, height: 600 };
    return {
      width: rect.width || el.clientWidth || 900,
      height: rect.height || el.clientHeight || 600,
    };
  }

  public onLayoutChanged(layout: BadgerGraphLayoutResult): void {
    this.latestLayout.set(layout);
    if (!layout.bounds || layout.nodes.length === 0) {
      this.lastFittedSignature = '';
      return;
    }

    const sig = `${layout.orientation}:${layout.nodes.length}:${layout.edges.length}:${layout.nodes[0]?.id ?? ''}:${layout.nodes[layout.nodes.length - 1]?.id ?? ''}`;
    if (sig !== this.lastFittedSignature) {
      this.lastFittedSignature = sig;
      queueMicrotask(() => this.fitGraph(false));
    }
  }

  public fitGraph(animate = true): void {
    const bounds = this.latestLayout()?.bounds;
    const canvas = this.graphView()?.canvasRef();
    if (!bounds || !canvas) {
      return;
    }
    const { width, height } = this.getViewportSize();
    canvas.fitBounds(bounds, width, height, 48, animate);
  }

  public onCanvasNodeSelected(node: BadgerUiGraphNode): void {
    this.store.inspectKey(node.key);
  }

  public onCanvasNodeZoomed(
    positioned: PositionedDagNode<BadgerUiGraphNode>,
  ): void {
    const layout = this.latestLayout();
    const canvas = this.graphView()?.canvasRef();
    if (!layout || !canvas) {
      return;
    }
    const { width, height } = this.getViewportSize();
    const allRects = layout.nodes.map((n) => ({
      x: n.x,
      y: n.y,
      width: n.width,
      height: n.height,
    }));
    canvas.zoomToNodeWithNeighbors(
      {
        x: positioned.x,
        y: positioned.y,
        width: positioned.width,
        height: positioned.height,
      },
      allRects,
      width,
      height,
      {
        orientation: this.store.orientation(),
        neighborPeekPx: 40,
        padding: 32,
        animate: true,
      },
    );
  }
}