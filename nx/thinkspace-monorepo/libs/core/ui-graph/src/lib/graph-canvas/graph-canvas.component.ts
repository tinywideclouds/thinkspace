import {
  Component,
  DestroyRef,
  computed,
  inject,
  output,
  signal,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  RectBounds,
  computeFitBoundsTransform,
  computeNodeFocusZoomTransform,
  computePanToCenterRect,
  computeWheelZoomTransform,
  findVerticalNeighborRects,
} from '../math/graph.math';

@Component({
  selector: 'ui-graph-canvas',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './graph-canvas.component.html',
  styleUrl: './graph-canvas.component.scss',
  host: {
    class: 'block w-full h-full',
  },
})
export class GraphCanvasComponent {
  private destroyRef = inject(DestroyRef);

  public userViewportMoved = output<void>();

  public zoom = signal<number>(1);
  public panX = signal<number>(0);
  public panY = signal<number>(0);
  public isAnimating = signal<boolean>(false);

  private isDragging = false;
  private lastMouseX = 0;
  private lastMouseY = 0;
  private animTimer: ReturnType<typeof setTimeout> | null = null;

  public MIN_ZOOM = 0.1;
  public MAX_ZOOM = 3.0;
  public ZOOM_SENSITIVITY = 0.002;

  public transformString = computed(() => {
    return `translate(${this.panX()}px, ${this.panY()}px) scale(${this.zoom()})`;
  });

  constructor() {
    this.destroyRef.onDestroy(() => {
      if (this.animTimer) {
        clearTimeout(this.animTimer);
      }
    });
  }

  private startSmoothTransition(): void {
    if (this.animTimer) {
      clearTimeout(this.animTimer);
    }
    this.isAnimating.set(true);
    this.animTimer = setTimeout(() => {
      this.isAnimating.set(false);
      this.animTimer = null;
    }, 420);
  }

  public cancelAnimation(): void {
    if (this.animTimer) {
      clearTimeout(this.animTimer);
      this.animTimer = null;
    }
    if (this.isAnimating()) {
      this.isAnimating.set(false);
    }
  }

  public onWheel(event: WheelEvent): void {
    event.preventDefault();
    this.cancelAnimation();
    this.userViewportMoved.emit();

    const targetElement = event.currentTarget as HTMLElement;
    const rect = targetElement.getBoundingClientRect();

    const next = computeWheelZoomTransform({
      current: { zoom: this.zoom(), panX: this.panX(), panY: this.panY() },
      deltaY: event.deltaY,
      pointerX: event.clientX - rect.left,
      pointerY: event.clientY - rect.top,
      minZoom: this.MIN_ZOOM,
      maxZoom: this.MAX_ZOOM,
      sensitivity: this.ZOOM_SENSITIVITY,
    });

    this.zoom.set(next.zoom);
    this.panX.set(next.panX);
    this.panY.set(next.panY);
  }

  public onMouseDown(event: MouseEvent): void {
    if (event.button !== 0) return;
    this.cancelAnimation();
    this.userViewportMoved.emit();

    this.isDragging = true;
    this.lastMouseX = event.clientX;
    this.lastMouseY = event.clientY;

    document.body.style.cursor = 'grabbing';
  }

  public onMouseMove(event: MouseEvent): void {
    if (!this.isDragging) return;

    const deltaX = event.clientX - this.lastMouseX;
    const deltaY = event.clientY - this.lastMouseY;

    this.panX.update((x) => x + deltaX);
    this.panY.update((y) => y + deltaY);

    this.lastMouseX = event.clientX;
    this.lastMouseY = event.clientY;
  }

  public onMouseUp(): void {
    if (!this.isDragging) return;
    this.isDragging = false;
    document.body.style.cursor = 'default';
  }

  public resetView(animate = false): void {
    if (animate) {
      this.startSmoothTransition();
    } else {
      this.cancelAnimation();
    }
    this.zoom.set(1);
    this.panX.set(0);
    this.panY.set(0);
  }

  public fitBounds(
    bounds: RectBounds,
    viewportWidth: number,
    viewportHeight: number,
    padding = 48,
    animate = false,
    maxFitZoom = 1.0,
  ): void {
    if (animate) {
      this.startSmoothTransition();
    } else {
      this.cancelAnimation();
    }
    const fitted = computeFitBoundsTransform({
      bounds,
      viewportWidth,
      viewportHeight,
      padding,
      minZoom: this.MIN_ZOOM,
      maxZoom: this.MAX_ZOOM,
      maxFitZoom,
    });
    this.zoom.set(fitted.zoom);
    this.panX.set(fitted.panX);
    this.panY.set(fitted.panY);
  }

  public focusRect(
    target: RectBounds,
    viewportWidth: number,
    viewportHeight: number,
    options?: {
      fitAllBounds?: RectBounds;
      padding?: number;
      animate?: boolean;
    },
  ): void {
    if (options?.animate) {
      this.startSmoothTransition();
    } else {
      this.cancelAnimation();
    }

    const currentZoom = this.zoom();
    const panned = computePanToCenterRect({
      target,
      viewportWidth,
      viewportHeight,
      currentZoom,
    });

    let nextZoom = currentZoom;
    if (options?.fitAllBounds) {
      const padding = options.padding ?? 48;
      const availW = Math.max(1, viewportWidth - padding * 2);
      const availH = Math.max(1, viewportHeight - padding * 2);
      const scaleW = availW / Math.max(1, options.fitAllBounds.width);
      const scaleH = availH / Math.max(1, options.fitAllBounds.height);
      const requiredZoom = Math.min(1, scaleW, scaleH);
      if (requiredZoom < currentZoom) {
        nextZoom = Math.max(this.MIN_ZOOM, requiredZoom);
      }
    }

    if (nextZoom !== currentZoom) {
      const centerX = target.x + target.width / 2;
      const centerY = target.y + target.height / 2;
      this.zoom.set(nextZoom);
      this.panX.set(viewportWidth / 2 - centerX * nextZoom);
      this.panY.set(viewportHeight / 2 - centerY * nextZoom);
    } else {
      this.panX.set(panned.x);
      this.panY.set(panned.y);
    }
  }

  /**
   * Smoothly zooms onto `target` at the exact center of the viewport while keeping
   * `neighborPeekPx` of the bottom of any node above and the top of any node below visible.
   */
  public zoomToNodeWithNeighbors(
    target: RectBounds,
    allNodeRects: ReadonlyArray<RectBounds>,
    viewportWidth: number,
    viewportHeight: number,
    options?: {
      neighborPeekPx?: number;
      padding?: number;
      maxFocusZoom?: number;
      animate?: boolean;
    },
  ): void {
    if (options?.animate ?? true) {
      this.startSmoothTransition();
    } else {
      this.cancelAnimation();
    }

    const { above, below } = findVerticalNeighborRects(target, allNodeRects);
    const next = computeNodeFocusZoomTransform({
      target,
      above,
      below,
      viewportWidth,
      viewportHeight,
      neighborPeekPx: options?.neighborPeekPx ?? 38,
      padding: options?.padding ?? 28,
      minZoom: this.MIN_ZOOM,
      maxZoom: this.MAX_ZOOM,
      maxFocusZoom: options?.maxFocusZoom ?? 1.65,
    });

    this.zoom.set(next.zoom);
    this.panX.set(next.panX);
    this.panY.set(next.panY);
  }
}