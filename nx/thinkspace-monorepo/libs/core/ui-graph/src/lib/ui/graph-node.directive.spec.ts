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
    >
      Node
    </button>
  `,
})
class NodeHostComponent {
  item = { id: 'wp-1', title: 'Wave 1 Package' };
  onSelect = vi.fn();
}

function pointerEvt(
  type: 'pointerdown' | 'pointermove',
  x: number,
  y: number,
  button = 0,
): Event {
  const evt = new MouseEvent(type, {
    button,
    clientX: x,
    clientY: y,
    bubbles: true,
    cancelable: true,
  });
  return evt;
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

  it('emits nodeSelect on a clean click or small pointer jitter within threshold', () => {
    btn.dispatchEvent(pointerEvt('pointerdown', 100, 100, 0));
    btn.dispatchEvent(pointerEvt('pointermove', 103, 104, 0));
    btn.click();

    expect(host.onSelect).toHaveBeenCalledTimes(1);
    expect(host.onSelect).toHaveBeenCalledWith(host.item);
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
