import { ComponentFixture, TestBed } from '@angular/core/testing';
import { FlowTrackerComponent, FlowTrackerFlowView } from './flow-tracker.component';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect } from 'vitest';

describe('FlowTrackerComponent', () => {
  let component: FlowTrackerComponent;
  let fixture: ComponentFixture<FlowTrackerComponent>;
  let componentRef: ComponentRef<FlowTrackerComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [FlowTrackerComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowTrackerComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    const mockMap = new Map<string, FlowTrackerFlowView>();
    mockMap.set('flow-done', {
      flowId: 'flow-done',
      taskId: 'task-0',
      agentCount: 1,
      completedCount: 1,
      status: 'completed',
      agents: new Map([
        [
          'agent-1',
          {
            agentId: 'agent-1',
            agentIndex: 1,
            instruction: 'Completed flow agent',
            status: 'completed',
            attempt: 1,
            trace: '',
            passed: true,
            timeline: [],
          },
        ],
      ]),
    });
    mockMap.set('flow-1', {
      flowId: 'flow-1',
      taskId: 'task-1',
      agentCount: 1,
      completedCount: 0,
      status: 'running',
      agents: new Map([
        [
          'agent-1',
          {
            agentId: 'agent-1',
            agentIndex: 1,
            instruction: 'Write a loop',
            status: 'running_tests',
            attempt: 1,
            trace: '',
            passed: false,
            timeline: [
              {
                id: '1',
                timestamp: Date.now(),
                message: '[Attempt 1] Status: running_tests',
                isError: false,
              },
            ],
          },
        ],
      ]),
    });

    componentRef.setInput('systemLogs', []);
    componentRef.setInput('flows', mockMap);
    componentRef.setInput('retainLogs', false);
    fixture.detectChanges();
  });

  it('sorts running flows ahead of completed flows and disambiguates duplicate agent-1 tabs across flows', () => {
    const flows = component.flowsArray();
    expect(flows.map((f) => f.flowId)).toEqual(['flow-1', 'flow-done']);

    component.activeTab.set('flow-done::agent-1');
    fixture.detectChanges();
    expect(component.activeAgentData()?.instruction).toBe('Completed flow agent');

    component.activeTab.set('flow-1::agent-1');
    fixture.detectChanges();
    expect(component.activeAgentData()?.instruction).toBe('Write a loop');
  });

  it('renders the dynamic agent status in the tab header', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('🤖 Agent 1 - running tests ⏳');
  });
});