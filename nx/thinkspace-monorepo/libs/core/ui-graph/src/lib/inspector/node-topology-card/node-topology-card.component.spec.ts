import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { NodeTopologyCardComponent } from './node-topology-card.component';

describe('NodeTopologyCardComponent', () => {
  let component: NodeTopologyCardComponent;
  let fixture: ComponentFixture<NodeTopologyCardComponent>;
  let componentRef: ComponentRef<NodeTopologyCardComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [NodeTopologyCardComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(NodeTopologyCardComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('renders nothing when tags, metadata, and edges are all empty', () => {
    fixture.detectChanges();
    expect(component.hasAnyContent()).toBe(false);
    expect(fixture.nativeElement.querySelector('section')).toBeNull();
  });

  it('renders tags, metadata rows, and interactive edge & tag clicks', () => {
    const edgeSpy = vi.spyOn(component.edgeClicked, 'emit');
    const tagSpy = vi.spyOn(component.tagClicked, 'emit');

    componentRef.setInput('tags', ['sumerian', 'ur-3']);
    componentRef.setInput('metadata', [{ key: 'total_tokens', value: '512' }]);
    componentRef.setInput('edges', [
      { key: 'parent_id', target: 'node:event:0195f1a2-full-uuid', shortTarget: '0195f1a2' },
    ]);
    componentRef.setInput('interactiveEdges', true);
    componentRef.setInput('interactiveTags', true);
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('#sumerian');
    expect(host.textContent).toContain('total_tokens');
    expect(host.textContent).toContain('512');
    expect(host.textContent).toContain('parent_id → 0195f1a2');

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('#sumerian'))?.click();
    expect(tagSpy).toHaveBeenCalledWith('sumerian');

    buttons.find((b) => b.textContent?.includes('parent_id'))?.click();
    expect(edgeSpy).toHaveBeenCalledWith({
      key: 'parent_id',
      target: 'node:event:0195f1a2-full-uuid',
      shortTarget: '0195f1a2',
    });
  });
});