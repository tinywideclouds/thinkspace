import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { FlowExecutionChatItem } from '@org/llm-domain-chat';
import { FlowNodePanelComponent } from './flow-node-panel.component';

describe('FlowNodePanelComponent', () => {
  let component: FlowNodePanelComponent;
  let fixture: ComponentFixture<FlowNodePanelComponent>;
  let componentRef: ComponentRef<FlowNodePanelComponent>;

  const ts = () => Temporal.Now.instant();

  const flowItem: FlowExecutionChatItem = {
    id: 'flow-node-1',
    type: 'flow_execution',
    timestamp: ts(),
    tombstoned: false,
    content: 'Synthesis failed; accepted candidate/cand-1.',
    flowId: 'flow-abc',
    taskId: 'task-1',
    task: 'Explore math endpoints',
    status: 'COMPLETED',
    error: 'Patch Error: invalid JSON escape',
    agents: [
      {
        agentId: 'agent-1',
        candidateId: 'cand-1',
        passed: true,
        instruction: 'Implement query-param math handlers',
        rawPayload: '',
        verificationTrace: '[VERIFY] go test ./...: OK',
        stateDelta: '',
        files: [],
      },
      {
        agentId: 'synthesis',
        candidateId: 'cand-synth',
        passed: false,
        instruction: 'Synthesize best approach',
        rawPayload: '',
        verificationTrace: 'Patch Error: invalid JSON escape',
        stateDelta: '',
        files: [],
      },
    ],
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [FlowNodePanelComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowNodePanelComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('item', flowItem);
    componentRef.setInput('selectedAgentId', 'agent-1');
    fixture.detectChanges();
  });

  it('displays Flow Diagnostics, active agent instruction, and structured verification steps', () => {
    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Flow Diagnostics');
    expect(text).toContain('Patch Error: invalid JSON escape');
    expect(text).toContain('Implement query-param math handlers');
    expect(text).toContain('go test ./...');
    expect(component.structuredSteps()).toHaveLength(1);
  });

  it('emits agentSelected when clicking another agent tab and renders plain trace when unstructured', () => {
    const emitSpy = vi.spyOn(component.agentSelected, 'emit');
    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    const synthTab = buttons.find((b) => b.textContent?.includes('synthesis'));
    synthTab?.click();

    expect(emitSpy).toHaveBeenCalledWith('synthesis');

    componentRef.setInput('selectedAgentId', 'synthesis');
    fixture.detectChanges();

    expect(component.activeAgent()?.agentId).toBe('synthesis');
    expect(component.structuredSteps()).toEqual([]);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain(
      'Synthesize best approach'
    );
  });
});