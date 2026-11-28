import { Component, signal, computed } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  RectBounds,
  computeFitBoundsTransform,
  computePanToCenterRect,
  computeWheelZoomTransform,
} from '../math/graph.math';

@Component({
  selector: 'llm-graph-canvas',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './graph-canvas.component.html',
  styleUrl: './graph-canvas.component.scss',
  host: {
    class: 'block w-full h-full',
  },
})
export class GraphCanvasComponent {
  public zoom = signal<number>(1);
  public panX = signal<number>(0);
  public panY = signal<number>(0);

  private isDragging = false;
  private lastMouseX = 0;
  private lastMouseY = 0;

  public MIN_ZOOM = 0.1;
  public MAX_ZOOM = 3.0;
  public ZOOM_SENSITIVITY = 0.002;

  public transformString = computed(() => {
    return `translate(${this.panX()}px, ${this.panY()}px) scale(${this.zoom()})`;
  });

  public onWheel(event: WheelEvent): void {
    event.preventDefault();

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

  public resetView(): void {
    this.zoom.set(1);
    this.panX.set(0);
    this.panY.set(0);
  }

  public fitBounds(
    bounds: RectBounds,
    viewportWidth: number,
    viewportHeight: number,
    padding = 48
  ): void {
    const fitted = computeFitBoundsTransform({
      bounds,
      viewportWidth,
      viewportHeight,
      padding,
      minZoom: this.MIN_ZOOM,
      maxZoom: this.MAX_ZOOM,
    });
    this.zoom.set(fitted.zoom);
    this.panX.set(fitted.panX);
    this.panY.set(fitted.panY);
  }

  public focusRect(
    target: RectBounds,
    viewportWidth: number,
    viewportHeight: number,
    options?: { fitAllBounds?: RectBounds; padding?: number }
  ): void {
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
}