import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BadgerGraphViewComponent } from './badger-graph-view.component';

describe('BadgerGraphViewComponent', () => {
  let component: BadgerGraphViewComponent;
  let fixture: ComponentFixture<BadgerGraphViewComponent>;
  let componentRef: ComponentRef<BadgerGraphViewComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [BadgerGraphViewComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(BadgerGraphViewComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('snapshot', {
      store: 'thinkgraph',
      nodes: [
        {
          id: 'node:event:s1:c1:e1',
          key: 'node:event:s1:c1:e1',
          namespace: 'node:event',
          kind: 'prompt',
          title: 'Root Catalyst',
          accent: 'indigo',
          sizeBytes: 128,
          tags: ['ur-3'],
        },
        {
          id: 'node:event:s1:c1:e2',
          key: 'node:event:s1:c1:e2',
          namespace: 'node:event',
          kind: 'model',
          title: 'Model Reply',
          accent: 'indigo',
          sizeBytes: 256,
        },
      ],
      edges: [
        {
          id: 'e2->e1',
          sourceKey: 'node:event:s1:c1:e2',
          targetKey: 'node:event:s1:c1:e1',
          label: 'parent_id',
        },
      ],
    });
    fixture.detectChanges();
  });

  it('lays out parent-child Badger nodes, renders cards and edges, and emits nodeSelected and nodeZoomRequested', () => {
    const selectSpy = vi.spyOn(component.nodeSelected, 'emit');
    const zoomSpy = vi.spyOn(component.nodeZoomRequested, 'emit');

    const layout = component.layout();
    expect(layout.nodes).toHaveLength(2);
    expect(layout.edges).toHaveLength(1);

    const rootNode = layout.nodes.find((n) => n.id === 'node:event:s1:c1:e1')!;
    const childNode = layout.nodes.find((n) => n.id === 'node:event:s1:c1:e2')!;
    expect(childNode.y).toBeGreaterThan(rootNode.y);

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Root Catalyst');
    expect(host.textContent).toContain('#ur-3');

    const nodeButtons = Array.from(
      host.querySelectorAll('.z-10 > button'),
    ) as HTMLButtonElement[];
    nodeButtons[1].click();
    expect(selectSpy).toHaveBeenCalledWith(
      expect.objectContaining({ key: 'node:event:s1:c1:e2' }),
    );

    nodeButtons[1].dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
    expect(zoomSpy).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'node:event:s1:c1:e2' }),
    );
  });
});