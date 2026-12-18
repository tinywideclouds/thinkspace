import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { BadgerRecordInspectorComponent } from './badger-record-inspector.component';

describe('BadgerRecordInspectorComponent', () => {
  let component: BadgerRecordInspectorComponent;
  let fixture: ComponentFixture<BadgerRecordInspectorComponent>;
  let componentRef: ComponentRef<BadgerRecordInspectorComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [BadgerRecordInspectorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(BadgerRecordInspectorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    componentRef.setInput('entry', {
      key: 'node:event:epic-nodes:chat-1:ev-2',
      namespace: 'node:event',
      segments: { space: 'epic-nodes', chat: 'chat-1', id: 'ev-2' },
      sizeBytes: 180,
      version: 3,
      encoding: 'json',
      valuePreview: '{\n  "type": "model"\n}',
      extractedEdges: [
        {
          id: 'ev-2->ev-1',
          sourceKey: 'node:event:epic-nodes:chat-1:ev-2',
          targetKey: 'node:event:epic-nodes:chat-1:ev-1',
          label: 'parent_id',
        },
      ],
    });
    fixture.detectChanges();
  });

  it('renders raw key, formatted JSON preview, key segments, and interactive edge & +1 Hop actions', () => {
    const hopSpy = vi.spyOn(component.expandNeighborsRequested, 'emit');
    const edgeSpy = vi.spyOn(component.edgeTargetClicked, 'emit');

    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('node:event:epic-nodes:chat-1:ev-2');
    expect(host.textContent).toContain('"type": "model"');
    expect(host.textContent).toContain('seg.space');
    expect(host.textContent).toContain('epic-nodes');

    const buttons = Array.from(host.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('+1 Hop'))?.click();
    expect(hopSpy).toHaveBeenCalledWith('node:event:epic-nodes:chat-1:ev-2');

    buttons.find((b) => b.textContent?.includes('parent_id'))?.click();
    expect(edgeSpy).toHaveBeenCalledWith('node:event:epic-nodes:chat-1:ev-1');
  });
});