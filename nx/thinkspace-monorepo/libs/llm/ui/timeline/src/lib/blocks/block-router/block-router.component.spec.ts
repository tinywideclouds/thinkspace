import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  ChatItem,
  ContextStage,
  FlowExecutionChatItem,
} from '@org/llm-domain-chat';
import { BlockRouterComponent } from './block-router.component';

describe('BlockRouterComponent', () => {
  let component: BlockRouterComponent;
  let fixture: ComponentFixture<BlockRouterComponent>;
  let componentRef: ComponentRef<BlockRouterComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [BlockRouterComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(BlockRouterComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('routes prompt, model, system whisper, thinkstate_transition pill, and file_delta items to their respective blocks', async () => {
    const inspectTransitionSpy = vi.spyOn(component.transitionInspectRequested, 'emit');

    componentRef.setInput('chatItem', {
      id: '1',
      type: 'prompt',
      content: 'User text',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    } as ChatItem);
    await fixture.whenStable();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('llm-user-message-block')).toBeTruthy();

    componentRef.setInput('chatItem', {
      id: '2',
      type: 'model',
      content: 'Model text',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    } as ChatItem);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('llm-model-message-block')).toBeTruthy();

    componentRef.setInput('chatItem', {
      id: '3',
      type: 'system',
      content: 'Phase 1 receipt',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    } as ChatItem);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('llm-system-whisper-block')).toBeTruthy();

    componentRef.setInput('chatItem', {
      id: '3-pill',
      type: 'system',
      content: 'Scaffolded typescript ThinkState (local · verify: none)',
      metadata: {
        event_kind: 'thinkstate_transition',
        to_think_state: 'typescript',
        source_root: 'main',
        runtime: 'local',
        local_verify: 'none',
      },
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    } as ChatItem);
    fixture.detectChanges();
    const pillEl = fixture.nativeElement.querySelector(
      'llm-thinkstate-transition-block'
    ) as HTMLElement;
    expect(pillEl).toBeTruthy();
    (pillEl.querySelector('button') as HTMLButtonElement).click();
    expect(inspectTransitionSpy).toHaveBeenCalledWith({
      thinkState: 'typescript',
      sourceRoot: 'main',
    });

    componentRef.setInput('chatItem', {
      id: '4',
      type: 'file_delta',
      path: 'src/app.ts',
      previewSnippet: 'patch',
      fileRef: 'ref',
      content: 'summary text',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    } as ChatItem);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('llm-file-delta-block')).toBeTruthy();
  });

  it('scopes pendingPlanReview only to running epic cards and emits approveWorkerReviewRequested on worker quick-launch', async () => {
    const approveWorkerSpy = vi.spyOn(component.approveWorkerReviewRequested, 'emit');

    const fanOutItem: FlowExecutionChatItem = {
      id: '5',
      type: 'flow_execution',
      flowId: 'flow-123',
      taskId: 'task-123',
      task: 'Mock Task',
      status: 'RUNNING',
      error: '',
      agents: [],
      content: 'Awaiting blueprint & context review...',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    };

    componentRef.setInput('chatItem', fanOutItem);
    componentRef.setInput('renderContext', {
      rawFeed: [fanOutItem],
      pendingPlanReview: {
        prompt: 'Review Epic Blueprint',
        plan: { goal: 'Epic Goal', invariants: '', packages: [] },
      },
      pendingContextReview: {
        spaceId: 'golang',
        chatId: 'chat-1',
        stage: ContextStage.WORKER,
        managerSystemPrompt: 'Rules',
        longTermMemory: [],
        recentHistory: ['[agent-1] Do A'],
        fileContexts: [{ path: 'src/a.go', level: 'injected', tokenCount: 100 }],
        focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
      },
    });

    await fixture.whenStable();
    fixture.detectChanges();

    expect(component.pendingPlanReviewForItem(fanOutItem)).toBeNull();

    const card = fixture.nativeElement.querySelector('llm-chat-flow-card') as HTMLElement;
    expect(card).toBeTruthy();
    expect(card.textContent).toContain('Edit Graph & Context');

    const launchBtn = Array.from(card.querySelectorAll('button')).find((button) =>
      button.textContent?.includes('Launch')
    ) as HTMLButtonElement;
    launchBtn.click();

    expect(approveWorkerSpy).toHaveBeenCalledTimes(1);
  });
});