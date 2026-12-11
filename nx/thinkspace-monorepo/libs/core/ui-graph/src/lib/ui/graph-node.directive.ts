import { Directive, input, output } from '@angular/core';

@Directive({
  selector: '[uiGraphNode]',
  standalone: true,
  host: {
    '(pointerdown)': 'handlePointerDown($event)',
    '(mousedown)': 'handleMouseDown($event)',
    '(pointermove)': 'handlePointerMove($event)',
    '(click)': 'handleClick($event)',
    '(dblclick)': 'handleDoubleClick($event)',
  },
})
export class GraphNodeDirective<T = unknown> {
  public payload = input.required<T>({ alias: 'uiGraphNode' });
  public dragThresholdPx = input<number>(5);

  public nodeSelect = output<T>();
  public nodeZoom = output<T>();

  private startPos: { x: number; y: number } | null = null;
  private movedBeyondThreshold = false;

  public handlePointerDown(event: PointerEvent): void {
    if (event.button !== 0) return;
    event.stopPropagation();
    this.startPos = { x: event.clientX, y: event.clientY };
    this.movedBeyondThreshold = false;
  }

  public handleMouseDown(event: MouseEvent): void {
    if (event.button !== 0) return;
    event.stopPropagation();
  }

  public handlePointerMove(event: PointerEvent): void {
    if (!this.startPos) return;
    const dx = event.clientX - this.startPos.x;
    const dy = event.clientY - this.startPos.y;
    if (Math.hypot(dx, dy) > this.dragThresholdPx()) {
      this.movedBeyondThreshold = true;
    }
  }

  public handleClick(event: MouseEvent): void {
    event.stopPropagation();
    if (this.movedBeyondThreshold) {
      this.movedBeyondThreshold = false;
      this.startPos = null;
      return;
    }
    this.startPos = null;
    this.nodeSelect.emit(this.payload());
  }

  public handleDoubleClick(event: MouseEvent): void {
    event.stopPropagation();
    if (this.movedBeyondThreshold) {
      return;
    }
    this.nodeZoom.emit(this.payload());
  }
}