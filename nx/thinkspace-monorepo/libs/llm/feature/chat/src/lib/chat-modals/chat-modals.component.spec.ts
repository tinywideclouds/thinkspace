import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ContextStage, PreviewContext } from '@org/llm-core-facade';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowExecutionChatItem,
  FlowStore,
} from '@org/llm-state-chat';
import { ContextInspectorComponent } from '@org/llm-ui-core';
import { FlowInspectorComponent } from '@org/llm-ui-flow';
import { TimelineFacade } from '@org/llm-ui-timeline';
import { ChatModalsComponent } from './chat-modals.component';

describe('ChatModalsComponent', () => {
  let fixture: ComponentFixture<ChatModalsComponent>;

  const pendingContextReviewSig = signal<PreviewContext | null>(null);
  const inspectedFlowSig = signal<FlowExecutionChatItem | null>(null);
  const inspectedGraphIdSig = signal<string | null>(null);
  const modalRecipeInspectionSig = signal<unknown>(null);
  const submitContextApprovalSpy = vi.fn();
  const closeRecipeModalSpy = vi.fn();
  const closeInspectionSpy = vi.fn(() => {
    inspectedFlowSig.set(null);
    inspectedGraphIdSig.set(null);
  });

  beforeEach(async () => {
    vi.clearAllMocks();
    pendingContextReviewSig.set(null);
    inspectedFlowSig.set(null);
    inspectedGraphIdSig.set(null);
    modalRecipeInspectionSig.set(null);

    await TestBed.configureTestingModule({
      imports: [ChatModalsComponent],
      providers: [
        {
          provide: ChatConnectionService,
          useValue: { submitContextApproval: submitContextApprovalSpy },
        },
        {
          provide: CognitiveStore,
          useValue: {
            pendingContextReview: pendingContextReviewSig,
            copyFullContextPreview: vi.fn(),
          },
        },
        {
          provide: FlowStore,
          useValue: {
            inspectedFlow: inspectedFlowSig,
            inspectedGraphId: inspectedGraphIdSig,
            closeInspection: closeInspectionSpy,
          },
        },
        {
          provide: TimelineFacade,
          useValue: {
            modalRecipeInspection: modalRecipeInspectionSig,
            modalRecipeMode: signal('compare'),
            closeRecipeModal: closeRecipeModalSpy,
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ChatModalsComponent);
    fixture.detectChanges();
  });

  it('mounts accessible ContextInspector dialog ONLY on ContextStage.MANAGER, suppresses modal on WORKER, and cancels on Escape', () => {
    pendingContextReviewSig.set({
      spaceId: 'space-1',
      chatId: 'chat-1',
      previewId: 'prev-worker',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Worker rules',
      longTermMemory: [],
      recentHistory: ['[agent-1] Do A'],
      fileContexts: [{ path: 'src/main.go', level: 'injected', tokenCount: 120 }],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    fixture.detectChanges();
    expect(fixture.debugElement.query(By.directive(ContextInspectorComponent))).toBeNull();

    pendingContextReviewSig.set({
      spaceId: 'space-1',
      chatId: 'chat-1',
      previewId: 'prev-123',
      stage: ContextStage.MANAGER,
      managerSystemPrompt: 'System rules',
      longTermMemory: [],
      recentHistory: ['[user] hello'],
      fileContexts: [{ path: 'src/main.go', level: 'injected', tokenCount: 120 }],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    fixture.detectChanges();

    expect(
      fixture.nativeElement.querySelector('[role="dialog"][aria-modal="true"]')
    ).toBeTruthy();

    const inspectorDebug = fixture.debugElement.query(By.directive(ContextInspectorComponent));
    expect(inspectorDebug).toBeTruthy();

    const inspector = inspectorDebug.componentInstance as ContextInspectorComponent;
    inspector.onApprove();
    expect(submitContextApprovalSpy).toHaveBeenCalledWith(true, ['src/main.go'], [0], undefined);

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(submitContextApprovalSpy).toHaveBeenCalledWith(false);
  });

  it('mounts FlowInspector only when inspectedGraphId is null', () => {
    inspectedFlowSig.set({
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
      agents: [],
    });
    fixture.detectChanges();
    expect(fixture.debugElement.query(By.directive(FlowInspectorComponent))).toBeTruthy();

    inspectedGraphIdSig.set('flow-999');
    fixture.detectChanges();
    expect(fixture.debugElement.query(By.directive(FlowInspectorComponent))).toBeNull();
  });
});