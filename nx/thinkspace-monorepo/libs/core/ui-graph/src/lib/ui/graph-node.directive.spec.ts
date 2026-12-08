import { Component } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { GraphNodeDirective } from './graph-node.directive';

@Component({
  standalone: true,
  imports: [GraphNodeDirective],
  template: `
    <button
      type="button"
      [uiGraphNode]="item"
      [dragThresholdPx]="5"
      (nodeSelect)="onSelect($event)"
      (nodeZoom)="onZoom($event)"
    >
      Node
    </button>
  `,
})
class NodeHostComponent {
  item = { id: 'wp-1', title: 'Wave 1 Package' };
  onSelect = vi.fn();
  onZoom = vi.fn();
}

function pointerEvt(
  type: 'pointerdown' | 'pointermove' | 'dblclick',
  x: number,
  y: number,
  button = 0,
): Event {
  return new MouseEvent(type, {
    button,
    clientX: x,
    clientY: y,
    bubbles: true,
    cancelable: true,
  });
}

describe('GraphNodeDirective', () => {
  let fixture: ComponentFixture<NodeHostComponent>;
  let host: NodeHostComponent;
  let btn: HTMLButtonElement;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [NodeHostComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(NodeHostComponent);
    host = fixture.componentInstance;
    fixture.detectChanges();
    btn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
  });

  it('emits nodeSelect on a clean click and nodeZoom on double-click', () => {
    btn.dispatchEvent(pointerEvt('pointerdown', 100, 100, 0));
    btn.dispatchEvent(pointerEvt('pointermove', 103, 104, 0));
    btn.click();

    expect(host.onSelect).toHaveBeenCalledTimes(1);
    expect(host.onSelect).toHaveBeenCalledWith(host.item);

    btn.dispatchEvent(pointerEvt('dblclick', 103, 104, 0));
    expect(host.onZoom).toHaveBeenCalledTimes(1);
    expect(host.onZoom).toHaveBeenCalledWith(host.item);
  });

  it('suppresses nodeSelect when pointer moves beyond dragThresholdPx, then resets for next click', () => {
    btn.dispatchEvent(pointerEvt('pointerdown', 100, 100, 0));
    btn.dispatchEvent(pointerEvt('pointermove', 120, 100, 0));
    btn.click();

    expect(host.onSelect).not.toHaveBeenCalled();

    btn.dispatchEvent(pointerEvt('pointerdown', 10, 10, 0));
    btn.click();

    expect(host.onSelect).toHaveBeenCalledTimes(1);
    expect(host.onSelect).toHaveBeenCalledWith(host.item);
  });

  it('ignores non-primary mouse buttons on pointerdown', () => {
    btn.dispatchEvent(pointerEvt('pointerdown', 100, 100, 2));
    btn.dispatchEvent(pointerEvt('pointermove', 250, 250, 2));
    btn.click();

    expect(host.onSelect).toHaveBeenCalledTimes(1);
  });
});