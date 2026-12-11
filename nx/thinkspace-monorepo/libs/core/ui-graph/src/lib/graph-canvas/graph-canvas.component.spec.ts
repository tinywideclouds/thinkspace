import { ComponentFixture, TestBed } from '@angular/core/testing';
import { GraphCanvasComponent } from './graph-canvas.component';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';

describe('GraphCanvasComponent', () => {
  let component: GraphCanvasComponent;
  let fixture: ComponentFixture<GraphCanvasComponent>;

  beforeEach(async () => {
    vi.useFakeTimers();
    document.body.style.cursor = '';
    await TestBed.configureTestingModule({
      imports: [GraphCanvasComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(GraphCanvasComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  afterEach(() => {
    vi.useRealTimers();
    document.body.style.cursor = '';
  });

  it('initializes with default zoom and pan and resets cleanly', () => {
    expect(component.zoom()).toBe(1);
    expect(component.panX()).toBe(0);
    expect(component.panY()).toBe(0);
    expect(component.transformString()).toBe('translate(0px, 0px) scale(1)');

    component.zoom.set(2.5);
    component.panX.set(100);
    component.panY.set(200);
    component.resetView();

    expect(component.zoom()).toBe(1);
    expect(component.panX()).toBe(0);
    expect(component.panY()).toBe(0);
  });

  it('begins dragging on primary button, cancels active animations, emits userViewportMoved, and restores cursor on destroy', () => {
    const movedSpy = vi.spyOn(component.userViewportMoved, 'emit');
    component.fitBounds({ x: 0, y: 0, width: 800, height: 400 }, 800, 600, 40, true);
    expect(component.isAnimating()).toBe(true);

    const startPanX = component.panX();
    const startPanY = component.panY();

    component.onMouseDown(new MouseEvent('mousedown', { button: 0, clientX: 50, clientY: 100 }));
    expect(component.isAnimating()).toBe(false);
    expect(movedSpy).toHaveBeenCalledTimes(1);
    expect(document.body.style.cursor).toBe('grabbing');

    component.onMouseMove(new MouseEvent('mousemove', { clientX: 100, clientY: 80 }));
    expect(component.panX()).toBe(startPanX + 50);
    expect(component.panY()).toBe(startPanY - 20);

    // Destroying mid-drag resets document.body.style.cursor
    fixture.destroy();
    expect(document.body.style.cursor).toBe('');
  });

  it('ignores non-primary mouse buttons and non-dragging mousemove events', () => {
    const movedSpy = vi.spyOn(component.userViewportMoved, 'emit');
    component.onMouseDown(new MouseEvent('mousedown', { button: 2, clientX: 50, clientY: 100 }));
    component.onMouseMove(new MouseEvent('mousemove', { clientX: 150, clientY: 80 }));

    expect(movedSpy).not.toHaveBeenCalled();
    expect(component.panX()).toBe(0);
    expect(component.panY()).toBe(0);
  });

  it('stops dragging on mouseup', () => {
    component.onMouseDown(new MouseEvent('mousedown', { button: 0, clientX: 100, clientY: 100 }));
    component.onMouseUp();
    component.onMouseMove(new MouseEvent('mousemove', { clientX: 200, clientY: 200 }));

    expect(component.panX()).toBe(0);
    expect(component.panY()).toBe(0);
    expect(document.body.style.cursor).toBe('');
  });

  it('calculates zoom, offsets pan towards pointer, and emits userViewportMoved on wheel event', () => {
    const movedSpy = vi.spyOn(component.userViewportMoved, 'emit');
    const mockTarget = document.createElement('div');
    vi.spyOn(mockTarget, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      width: 1000,
      height: 1000,
      right: 1000,
      bottom: 1000,
      x: 0,
      y: 0,
      toJSON: () => undefined,
    });

    const wheelEvent = new WheelEvent('wheel', {
      deltaY: -100,
      clientX: 500,
      clientY: 500,
      cancelable: true,
    });
    Object.defineProperty(wheelEvent, 'currentTarget', { value: mockTarget });

    component.onWheel(wheelEvent);

    expect(movedSpy).toHaveBeenCalledTimes(1);
    expect(component.zoom()).toBeGreaterThan(1);
    expect(component.panX()).toBeLessThan(0);
    expect(component.panY()).toBeLessThan(0);
  });

  it('fits bounds, supports animated transitions, and clears animation flag after timeout', () => {
    component.fitBounds({ x: 0, y: 0, width: 1200, height: 800 }, 800, 600, 40, true);
    expect(component.zoom()).toBeLessThan(1);
    expect(component.isAnimating()).toBe(true);

    vi.advanceTimersByTime(450);
    expect(component.isAnimating()).toBe(false);

    component.zoom.set(1);
    component.focusRect({ x: 200, y: 100, width: 280, height: 116 }, 800, 600, {
      fitAllBounds: { x: 0, y: 0, width: 2000, height: 1500 },
      padding: 40,
      animate: true,
    });
    expect(component.zoom()).toBeLessThan(1);
    expect(component.isAnimating()).toBe(true);
  });
});