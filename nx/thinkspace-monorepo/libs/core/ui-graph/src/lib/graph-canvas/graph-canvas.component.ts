import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  output,
  signal,
} from '@angular/core';
import { EdgeOrientation } from '../math/edge-routing';
import {
  RectBounds,
  computeFitBoundsTransform,
  computeNodeFocusZoomTransform,
  computePanToCenterRect,
  computeWheelZoomTransform,
  findNeighborRects,
} from '../math/graph.math';

@Component({
  selector: 'ui-graph-canvas',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './graph-canvas.component.html',
  styleUrl: './graph-canvas.component.scss',
  host: {
    class: 'block w-full h-full',
  },
})
export class GraphCanvasComponent {
  private destroyRef = inject(DestroyRef);

  public userViewportMoved = output<void>();
  public backgroundClicked = output<void>();

  public zoom = signal<number>(1);
  public panX = signal<number>(0);
  public panY = signal<number>(0);
  public isAnimating = signal<boolean>(false);

  private isDragging = false;
  private activePointerId: number | null = null;
  private lastMouseX = 0;
  private lastMouseY = 0;
  private clickStartPos: { x: number; y: number } | null = null;
  private animTimer: ReturnType<typeof setTimeout> | null = null;

  public readonly MIN_ZOOM = 0.1;
  public readonly MAX_ZOOM = 3.0;
  public readonly ZOOM_SENSITIVITY = 0.002;
  public readonly CLICK_DRAG_THRESHOLD_PX = 5;

  public transformString = computed<string>(
    () => `translate(${this.panX()}px, ${this.panY()}px) scale(${this.zoom()})`,
  );

  constructor() {
    this.destroyRef.onDestroy(() => {
      if (this.animTimer !== null) {
        clearTimeout(this.animTimer);
        this.animTimer = null;
      }
      this.resetBodyCursor();
    });
  }

  private setBodyCursor(cursor: string): void {
    if (typeof document !== 'undefined' && document.body) {
      document.body.style.cursor = cursor;
    }
  }

  private resetBodyCursor(): void {
    if (this.isDragging) {
      this.isDragging = false;
      this.activePointerId = null;
      this.setBodyCursor('');
    }
  }

  private startSmoothTransition(): void {
    if (this.animTimer !== null) {
      clearTimeout(this.animTimer);
    }
    this.isAnimating.set(true);
    this.animTimer = setTimeout(() => {
      this.isAnimating.set(false);
      this.animTimer = null;
    }, 420);
  }

  public cancelAnimation(): void {
    if (this.animTimer !== null) {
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

    const targetElement = event.currentTarget as HTMLElement | null;
    const rect = targetElement?.getBoundingClientRect() ?? { left: 0, top: 0 };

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

  public onPointerDown(event: PointerEvent): void {
    if (event.button !== 0) return;
    this.activePointerId = event.pointerId;
    this.clickStartPos = { x: event.clientX, y: event.clientY };
    this.beginDrag(event.clientX, event.clientY);
  }

  public onMouseDown(event: MouseEvent): void {
    if (event.button !== 0 || this.isDragging) return;
    this.clickStartPos = { x: event.clientX, y: event.clientY };
    this.beginDrag(event.clientX, event.clientY);
  }

  private beginDrag(clientX: number, clientY: number): void {
    this.cancelAnimation();
    this.isDragging = true;
    this.lastMouseX = clientX;
    this.lastMouseY = clientY;
    this.setBodyCursor('grabbing');
  }

  public onPointerMove(event: PointerEvent): void {
    if (!this.isDragging) return;
    if (this.activePointerId !== null && event.pointerId !== this.activePointerId) {
      return;
    }
    this.applyDragMove(event.clientX, event.clientY);
  }

  public onMouseMove(event: MouseEvent): void {
    if (!this.isDragging || this.activePointerId !== null) return;
    this.applyDragMove(event.clientX, event.clientY);
  }

  private applyDragMove(clientX: number, clientY: number): void {
    const deltaX = clientX - this.lastMouseX;
    const deltaY = clientY - this.lastMouseY;
    if (deltaX === 0 && deltaY === 0) {
      return;
    }

    this.userViewportMoved.emit();
    this.panX.update((x) => x + deltaX);
    this.panY.update((y) => y + deltaY);

    this.lastMouseX = clientX;
    this.lastMouseY = clientY;
  }

  public onPointerUp(): void {
    this.resetBodyCursor();
  }

  public onMouseUp(): void {
    this.resetBodyCursor();
  }

  public onViewportClick(event: MouseEvent): void {
    const start = this.clickStartPos;
    this.clickStartPos = null;
    if (start) {
      const dist = Math.hypot(event.clientX - start.x, event.clientY - start.y);
      if (dist > this.CLICK_DRAG_THRESHOLD_PX) {
        return;
      }
    }

    const targetEl = event.target as HTMLElement | null;
    if (
      targetEl?.closest(
        'button, [role="button"], a, input, select, textarea, [data-graph-interactive="true"], [data-epic-interactive="true"]',
      )
    ) {
      return;
    }
    this.backgroundClicked.emit();
  }

  public onViewportKeydown(event: KeyboardEvent): void {
    if (event.target !== event.currentTarget) {
      return;
    }
    if (event.key === 'Escape') {
      event.preventDefault();
      this.backgroundClicked.emit();
    }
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

  public zoomToNodeWithNeighbors(
    target: RectBounds,
    allNodeRects: ReadonlyArray<RectBounds>,
    viewportWidth: number,
    viewportHeight: number,
    options?: {
      orientation?: EdgeOrientation;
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

    const orientation = options?.orientation ?? 'TB';
    const { prev, next: nextNeighbor } = findNeighborRects(
      target,
      allNodeRects,
      orientation,
    );

    const nextTransform = computeNodeFocusZoomTransform({
      target,
      above: orientation === 'TB' ? prev : null,
      below: orientation === 'TB' ? nextNeighbor : null,
      left: orientation === 'LR' ? prev : null,
      right: orientation === 'LR' ? nextNeighbor : null,
      viewportWidth,
      viewportHeight,
      neighborPeekPx: options?.neighborPeekPx ?? 38,
      padding: options?.padding ?? 28,
      minZoom: this.MIN_ZOOM,
      maxZoom: this.MAX_ZOOM,
      maxFocusZoom: options?.maxFocusZoom ?? 1.65,
    });

    this.zoom.set(nextTransform.zoom);
    this.panX.set(nextTransform.panX);
    this.panY.set(nextTransform.panY);
  }
}