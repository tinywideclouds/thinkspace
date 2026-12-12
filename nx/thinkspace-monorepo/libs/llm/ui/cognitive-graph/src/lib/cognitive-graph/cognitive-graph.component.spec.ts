import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatItem, DigestMeta, FlowExecutionChatItem } from '@org/llm-domain-chat';
import { CognitiveGraphComponent } from './cognitive-graph.component';

describe('CognitiveGraphComponent', () => {
  let component: CognitiveGraphComponent;
  let fixture: ComponentFixture<CognitiveGraphComponent>;
  let componentRef: ComponentRef<CognitiveGraphComponent>;

  const sampleDigests: Record<string, DigestMeta> = {
    'sticky-1': {
      id: 'sticky-1',
      summary: 'Global architecture rule #auth',
      isSticky: true,
      tags: ['auth'],
      summarizedEvents: [],
    },
    'traj-1': {
      id: 'traj-1',
      summary: 'Refactored database module',
      isSticky: false,
      tags: ['database'],
      summarizedEvents: [],
    },
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [CognitiveGraphComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(CognitiveGraphComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('digests', sampleDigests);
    componentRef.setInput('focus', {
      primaryFocus: ['auth'],
      relatedContext: [],
      dormantLenses: [],
    });
    componentRef.setInput('activeFeed', [
      {
        id: 'msg-1',
        type: 'prompt',
        content: 'What next?',
        timestamp: Temporal.Now.instant(),
        tombstoned: false,
      } as ChatItem,
    ]);
    fixture.detectChanges();
  });

  it('partitions Core Anchors vs Cognitive Trajectory, evaluates focus matching, and renders Working Memory', () => {
    expect(component.stickyNodes().map((n) => n.id)).toEqual(['sticky-1']);
    expect(component.trajectoryNodes().map((n) => n.id)).toEqual(['traj-1']);
    expect(component.isDigestInFocus(sampleDigests['sticky-1'])).toBe(true);
    expect(component.isDigestInFocus(sampleDigests['traj-1'])).toBe(false);

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Core Anchors');
    expect(compiled.textContent).toContain('Global architecture rule');
    expect(compiled.textContent).toContain('Cognitive Trajectory');
    expect(compiled.textContent).toContain('Refactored database module');
    expect(compiled.textContent).toContain('Digestion Horizon');
    expect(compiled.textContent).toContain('What next?');
  });

  it('emits inspectFlow and viewGraph from embedded flow execution cards', () => {
    const inspectSpy = vi.spyOn(component.inspectFlow, 'emit');
    const graphSpy = vi.spyOn(component.viewGraph, 'emit');

    const flowItem: FlowExecutionChatItem = {
      id: 'f-1',
      type: 'flow_execution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      flowId: 'flow-xyz',
      taskId: 'chat-1',
      task: 'Test flow',
      status: 'COMPLETED',
      error: '',
      content: 'Done',
      agents: [],
    };
    componentRef.setInput('activeFeed', [flowItem]);
    fixture.detectChanges();

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];

    buttons.find((b) => b.textContent?.includes('Inspect Details'))?.click();
    expect(inspectSpy).toHaveBeenCalledWith(flowItem);

    buttons.find((b) => b.textContent?.includes('View Graph'))?.click();
    expect(graphSpy).toHaveBeenCalledWith('flow-xyz');
  });
});