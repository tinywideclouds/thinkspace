import { ComponentFixture, TestBed } from '@angular/core/testing';
import { FlowInspectorComponent, FlowInspectorItemView } from './flow-inspector.component';
import { ComponentRef } from '@angular/core';
import { vi, describe, beforeEach, it, expect } from 'vitest';

describe('FlowInspectorComponent', () => {
  let component: FlowInspectorComponent;
  let fixture: ComponentFixture<FlowInspectorComponent>;
  let componentRef: ComponentRef<FlowInspectorComponent>;

  const mockItem: FlowInspectorItemView = {
    id: 'exec-1',
    type: 'flow_execution',
    timestamp: { toString: () => '2026-10-23T12:00:00Z' } as unknown as Temporal.Instant,
    tombstoned: false,
    flowId: 'flow-999',
    taskId: 'task-1',
    task: 'Test Task',
    content: 'Task Summary',
    status: 'COMPLETED',
    error: '',
    agents: [
      {
        agentId: 'agent-1',
        passed: true,
        instruction: 'Do A',
        rawPayload: 'Output A',
        verificationTrace: 'Trace A',
        stateDelta: 'Delta A',
        files: [],
      },
      {
        agentId: 'agent-2',
        passed: false,
        instruction: 'Do B',
        rawPayload: '',
        verificationTrace: 'Trace B',
        stateDelta: '',
        targetRef: 'candidate/cand-2',
        files: [{ path: 'src/b.go', status: 'modified', additions: 7, deletions: 2 }],
      },
    ],
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [FlowInspectorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowInspectorComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('flowItem', mockItem);
    fixture.detectChanges();
  });

  it('initializes with accessible dialog semantics and sets the first agent as active', () => {
    const item = component.flowItem();

    expect(fixture.nativeElement.querySelector('[role="dialog"][aria-modal="true"]')).toBeTruthy();
    expect(item.flowId).toBe('flow-999');
    expect(item.agents.length).toBe(2);
    expect(component.selectedAgentId()).toBe('agent-1');
    expect(component.activeAgent()?.instruction).toBe('Do A');
  });

  it('renders lean file change summaries when stateDelta is stripped and resets selectedAgentId on flow switch', () => {
    component.selectedAgentId.set('agent-2');
    fixture.detectChanges();

    expect(component.activeAgent()?.instruction).toBe('Do B');
    expect(component.activeAgent()?.passed).toBe(false);
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('src/b.go');
    expect(text).toContain('+7');
    expect(text).toContain('candidate/cand-2');

    componentRef.setInput('flowItem', {
      ...mockItem,
      id: 'exec-2',
      flowId: 'flow-1000',
      agents: [
        {
          agentId: 'wp-core',
          passed: true,
          instruction: 'Core work',
          rawPayload: '',
          verificationTrace: '',
          stateDelta: '',
          files: [],
        },
      ],
    });
    fixture.detectChanges();

    expect(component.selectedAgentId()).toBe('wp-core');
  });

  it('emits inspectorClosed when close button is clicked or Escape is pressed', () => {
    const emitSpy = vi.spyOn(component.inspectorClosed, 'emit');
    const closeButton = fixture.nativeElement.querySelector(
      'button[aria-label="Close flow inspector"]'
    ) as HTMLButtonElement;

    closeButton.click();
    expect(emitSpy).toHaveBeenCalledTimes(1);

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(emitSpy).toHaveBeenCalledTimes(2);
  });
});