import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { NodeInspectorComponent } from './node-inspector.component';
import { FlowExecutionChatItem } from '@org/llm-state-chat';

describe('NodeInspectorComponent', () => {
  let component: NodeInspectorComponent;
  let fixture: ComponentFixture<NodeInspectorComponent>;
  let componentRef: ComponentRef<NodeInspectorComponent>;

  beforeEach(async () => {
    vi.stubGlobal('Temporal', {
      Now: { instant: () => ({ toString: () => '2026-10-23T12:00:00Z' }) },
      Instant: { from: (s: string) => ({ toString: () => s }) },
    });

    await TestBed.configureTestingModule({
      imports: [NodeInspectorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(NodeInspectorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
    fixture.detectChanges();
  });

  it('should extract file changes and structured blocks for a flow_execution node', () => {
    const flowItem: FlowExecutionChatItem = {
      id: 'flow-node-1',
      type: 'flow_execution',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Completed refactor',
      flowId: 'flow-1',
      taskId: 'task-1',
      task: 'Refactor service',
      status: 'COMPLETED',
      error: '',
      agents: [
        {
          agentId: 'agent-1',
          candidateId: 'cand-42',
          passed: true,
          instruction: 'Update service',
          rawPayload: '{}',
          verificationTrace: 'Tests passed',
          stateDelta: '--- a/src/service.ts\n+++ b/src/service.ts\n@@ -1 +1,2 @@\n export class Svc {}\n+export const v = 2;',
        },
      ],
    };

    componentRef.setInput('node', flowItem);
    componentRef.setInput('contextItems', [
      flowItem,
      {
        id: 'res-1',
        type: 'candidate_resolution',
        timestamp: Temporal.Instant.from('2026-10-23T12:00:01Z'),
        tombstoned: false,
        content: 'ACCEPTED',
        candidateId: 'cand-42',
        accepted: true,
        reason: 'verified',
      },
    ]);
    fixture.detectChanges();

    const changes = component.fileChanges();
    expect(changes).toHaveLength(1);
    expect(changes[0].path).toBe('src/service.ts');
    expect(changes[0].candidateId).toBe('cand-42');
    expect(changes[0].accepted).toBe(true);
    expect(changes[0].additions).toBe(1);
    expect(component.resolveRefForChange(changes[0])).toBe('candidate/cand-42');
  });

  it('should render non-file node details for prompt nodes without file changes', () => {
    componentRef.setInput('node', {
      id: 'prompt-1',
      type: 'prompt',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Investigate topology',
    });
    fixture.detectChanges();

    expect(component.fileChanges()).toEqual([]);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('Node Details');
  });

  it('should emit inspectorClosed when closed', () => {
    const closeSpy = vi.spyOn(component.inspectorClosed, 'emit');
    componentRef.setInput('node', {
      id: 'prompt-1',
      type: 'prompt',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Hello',
    });
    fixture.detectChanges();

    const closeBtn = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    closeBtn.click();
    expect(closeSpy).toHaveBeenCalled();
  });
});