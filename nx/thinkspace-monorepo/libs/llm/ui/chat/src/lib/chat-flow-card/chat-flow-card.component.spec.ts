import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChatFlowCardComponent } from './chat-flow-card.component';
import { ComponentRef } from '@angular/core';
import { vi, describe, beforeEach, it, expect } from 'vitest';
import { ContextStage } from '@org/llm-core-facade';
import { FlowExecutionChatItem } from '@org/llm-state-chat';

describe('ChatFlowCardComponent', () => {
  let component: ChatFlowCardComponent;
  let fixture: ComponentFixture<ChatFlowCardComponent>;
  let componentRef: ComponentRef<ChatFlowCardComponent>;

  const mockItem: FlowExecutionChatItem = {
    id: '1',
    type: 'flow_execution',
    timestamp: { toString: () => '2026-10-23T12:00:00Z' } as unknown as Temporal.Instant,
    tombstoned: false,
    flowId: 'flow-123',
    taskId: 'task-123',
    task: 'I am assigning 2 agents to explore adding JWT authentication.',
    status: 'COMPLETED',
    error: '',
    content: 'Successfully implemented JWT authentication.',
    agents: [
      {
        agentId: 'agent-1',
        passed: true,
        instruction: 'Do A',
        rawPayload: '',
        verificationTrace: '',
        stateDelta: '',
        files: [],
      },
    ],
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ChatFlowCardComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatFlowCardComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;

    componentRef.setInput('item', mockItem);
    fixture.detectChanges();
  });

  it('should display the fixed task header and durable summary', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain(
      'Task: I am assigning 2 agents to explore adding JWT authentication.'
    );
    expect(compiled.textContent).toContain('Successfully implemented JWT authentication.');
  });

  it('should display the error root cause when status is FAILED and error is present', () => {
    const errorItem: FlowExecutionChatItem = {
      ...mockItem,
      status: 'FAILED',
      error: 'The verification step failed because DB_MAX_IDLE is undefined.',
    };
    componentRef.setInput('item', errorItem);
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Root Cause Analysis');
    expect(compiled.textContent).toContain(
      'The verification step failed because DB_MAX_IDLE is undefined.'
    );
  });

  it('should display Stage / Synthesis Diagnostics when status is COMPLETED with warning error', () => {
    const completedWithWarning: FlowExecutionChatItem = {
      ...mockItem,
      status: 'COMPLETED',
      content: 'Synthesis failed; accepted 1 surviving candidate(s).',
      error: 'Patch Error: invalid patch syntax',
    };
    componentRef.setInput('item', completedWithWarning);
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).toContain('Stage / Synthesis Diagnostics');
    expect(compiled.textContent).toContain('Patch Error: invalid patch syntax');
  });

  it('should not display diagnostics blocks when error is empty', () => {
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.textContent).not.toContain('Root Cause Analysis');
    expect(compiled.textContent).not.toContain('Stage / Synthesis Diagnostics');
  });

  it('should emit inspect event with the full flow item on click of Inspect Details', () => {
    const emitSpy = vi.spyOn(component.inspect, 'emit');
    const host = fixture.nativeElement as HTMLElement;
    const buttons = Array.from(host.querySelectorAll('button'));
    const inspectButton = buttons.find((button) => button.textContent?.includes('Inspect Details'));

    inspectButton?.click();

    expect(emitSpy).toHaveBeenCalledWith(mockItem);
  });

  it('should emit viewGraph event with the flowId on click of View Graph', () => {
    const emitSpy = vi.spyOn(component.viewGraph, 'emit');
    const host = fixture.nativeElement as HTMLElement;
    const buttons = Array.from(host.querySelectorAll('button'));
    const viewGraphButton = buttons.find((button) => button.textContent?.includes('View Graph'));

    viewGraphButton?.click();

    expect(emitSpy).toHaveBeenCalledWith('flow-123');
  });

  it('renders Flow Blueprint & Context Ready using recentHistory branch count and supports Launch and Cancel', () => {
    componentRef.setInput('item', {
      ...mockItem,
      status: 'RUNNING',
      content: 'Awaiting blueprint & context review...',
      agents: [],
    });
    componentRef.setInput('pendingWorkerReview', {
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Worker rules',
      longTermMemory: [],
      recentHistory: ['[agent-1] Approach A', '[agent-2] Approach B'],
      fileContexts: [{ path: 'src/auth.go', level: 'injected', tokenCount: 240 }],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    const text = host.textContent || '';
    expect(text).toContain('Flow Blueprint & Context Ready');
    expect(text).toContain('2 branches');
    expect(text).toContain('~240 file tokens');

    const viewSpy = vi.spyOn(component.viewGraph, 'emit');
    const approveWorkerSpy = vi.spyOn(component.approveWorkerReview, 'emit');
    const cancelSpy = vi.spyOn(component.cancelFlow, 'emit');

    const buttons = Array.from(host.querySelectorAll('button'));
    buttons.find((button) => button.textContent?.includes('Edit Graph & Context'))?.click();
    expect(viewSpy).toHaveBeenCalledWith('flow-123');

    buttons.find((button) => button.textContent?.includes('Launch'))?.click();
    expect(approveWorkerSpy).toHaveBeenCalledTimes(1);

    buttons.find((button) => button.textContent?.includes('Cancel'))?.click();
    expect(cancelSpy).toHaveBeenCalledTimes(1);
  });

  it('renders Preparing Epic with Cancel -> Epic Ready for Approval -> Guided Epic Running -> Epic Ready for Final Review', () => {
    const host = fixture.nativeElement as HTMLElement;
    const cancelSpy = vi.spyOn(component.cancelFlow, 'emit');
    const epicPreparing: FlowExecutionChatItem = {
      ...mockItem,
      flowId: 'epic-0017-guided',
      task: 'Guided Refactor',
      status: 'RUNNING',
      content: 'Compiling dependency DAG...',
      agents: [],
    };
    componentRef.setInput('item', epicPreparing);
    fixture.detectChanges();

    expect(host.textContent).toContain('Preparing Epic...');
    const prepCancelBtn = Array.from(host.querySelectorAll('button')).find((button) =>
      button.textContent?.includes('Cancel')
    );
    prepCancelBtn?.click();
    expect(cancelSpy).toHaveBeenCalledWith(epicPreparing);

    const samplePlan = {
      goal: 'Guided Refactor',
      invariants: '',
      packages: [
        {
          id: 'wp-1',
          title: 'Core',
          instruction: 'Do core',
          dependsOn: [],
          targetFiles: ['a.go'],
          agentCount: 1,
          requireGate: true,
          status: 'pending',
          attempt: 0,
        },
      ],
    };
    componentRef.setInput('pendingPlanReview', {
      plan: samplePlan,
      prompt: 'Review blueprint',
    });
    fixture.detectChanges();

    expect(host.textContent).toContain('Epic Ready for Approval');
    expect(host.textContent).toContain('Edit Graph');

    const viewSpy = vi.spyOn(component.viewGraph, 'emit');
    const editBtn = Array.from(host.querySelectorAll('button')).find((button) =>
      button.textContent?.includes('Edit Graph')
    );
    editBtn?.click();
    expect(viewSpy).toHaveBeenCalledWith('epic-0017-guided');

    componentRef.setInput('pendingPlanReview', null);
    componentRef.setInput('item', {
      ...epicPreparing,
      content: 'Executing Phase 1...',
      epicPlan: samplePlan,
    });
    fixture.detectChanges();

    expect(host.textContent).toContain('Guided Epic Running');
    expect(host.textContent).toContain('View Graph');

    componentRef.setInput('item', {
      ...epicPreparing,
      content: 'All waves verified on candidate/epic-final — choose Manual Review or Refine.',
      epicPlan: {
        ...samplePlan,
        packages: [{ ...samplePlan.packages[0], status: 'completed' }],
      },
    });
    fixture.detectChanges();

    expect(host.textContent).toContain('Epic Ready for Final Review');
    expect(host.textContent).toContain('1/1 packages merged');
  });
});