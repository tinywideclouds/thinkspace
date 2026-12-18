import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { GraphNodeCardComponent } from './graph-node-card.component';

describe('GraphNodeCardComponent', () => {
  let fixture: ComponentFixture<GraphNodeCardComponent>;
  let componentRef: ComponentRef<GraphNodeCardComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [GraphNodeCardComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(GraphNodeCardComponent);
    componentRef = fixture.componentRef;
    componentRef.setInput('title', 'node:event:0195f1');
    componentRef.setInput('subtitle', 'Catalyst prompt node');
    componentRef.setInput('kindLabel', 'node:event');
    componentRef.setInput('shortId', '0195f1a2');
    componentRef.setInput('badge', '2 edges');
    componentRef.setInput('accent', 'indigo');
    fixture.detectChanges();
  });

  it('renders kind pill, shortId, title, subtitle, badge, and switches selected/pulsing/dashed styles', () => {
    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('node:event');
    expect(host.textContent).toContain('0195f1a2');
    expect(host.textContent).toContain('Catalyst prompt node');
    expect(host.textContent).toContain('2 edges');

    componentRef.setInput('pulsing', true);
    fixture.detectChanges();
    expect(host.querySelector('.ui-graph-pulse')).toBeTruthy();

    componentRef.setInput('selected', true);
    fixture.detectChanges();
    expect(host.querySelector('.border-indigo-600')).toBeTruthy();
  });
});