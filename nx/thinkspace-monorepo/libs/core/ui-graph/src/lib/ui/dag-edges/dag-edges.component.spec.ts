import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';
import { DagEdgesComponent } from './dag-edges.component';

describe('DagEdgesComponent', () => {
  let fixture: ComponentFixture<DagEdgesComponent>;
  let componentRef: ComponentRef<DagEdgesComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [DagEdgesComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(DagEdgesComponent);
    componentRef = fixture.componentRef;
  });

  it('renders SVG paths for each edge and supports mixed solid and per-edge dashed styling', () => {
    componentRef.setInput('edges', [
      {
        id: 'n1->n2',
        sourceId: 'n1',
        targetId: 'n2',
        pathData: 'M 0 0 C 0 40, 100 40, 100 80',
      },
      {
        id: 'n2->n3',
        sourceId: 'n2',
        targetId: 'n3',
        pathData: 'M 100 80 C 100 120, 200 120, 200 160',
        dashed: true,
      },
    ]);
    fixture.detectChanges();

    const paths = Array.from(
      fixture.nativeElement.querySelectorAll('path'),
    ) as SVGPathElement[];
    expect(paths).toHaveLength(2);
    expect(paths[0].getAttribute('d')).toBe('M 0 0 C 0 40, 100 40, 100 80');
    expect(paths[0].getAttribute('stroke')).toBe('#cbd5e1');
    expect(paths[0].getAttribute('stroke-dasharray')).toBeNull();

    expect(paths[1].getAttribute('stroke')).toBe('#94a3b8');
    expect(paths[1].getAttribute('stroke-dasharray')).toBe('6 4');
  });

  it('applies global dashed, dashedEdgeStroke, and edgeStrokeWidth when configured', () => {
    componentRef.setInput('edges', [
      {
        id: 'w1->w2',
        sourceId: 'w1',
        targetId: 'w2',
        pathData: 'M 10 10 L 120 10',
      },
    ]);
    componentRef.setInput('dashed', true);
    componentRef.setInput('dashedEdgeStroke', '#6366f1');
    componentRef.setInput('edgeStrokeWidth', 3);
    fixture.detectChanges();

    const path = fixture.nativeElement.querySelector('path') as SVGPathElement;
    expect(path.getAttribute('stroke')).toBe('#6366f1');
    expect(path.getAttribute('stroke-width')).toBe('3');
    expect(path.getAttribute('stroke-dasharray')).toBe('6 4');
  });
});
