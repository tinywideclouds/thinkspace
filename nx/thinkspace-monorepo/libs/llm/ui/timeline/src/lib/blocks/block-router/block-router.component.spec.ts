import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ComponentRef, signal, WritableSignal } from '@angular/core';
import { BlockRouterComponent } from './block-router.component';
import { TimelineFacade } from '../../timeline.facade';
import { ContextStage, PlanReviewRequest, PreviewContext } from '@org/llm-core-facade';
import { ChatConnectionService, ChatItem, FlowState, FlowExecutionChatItem } from '@org/llm-state-chat';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';

declare const Temporal: { Now: { instant: () => unknown } };

interface MockTimelineFacade {
  rawFeed: WritableSignal<ChatItem[]>;
  isItemDimmed: Mock<(item: ChatItem) => boolean>;
  isItemCollapsed: Mock<(item: ChatItem) => boolean>;
  hoveredTag: WritableSignal<string | null>;
  selectedTag: WritableSignal<string | null>;
  setHoveredTag: Mock<(tag: string | null) => void>;
  toggleSelectedTag: Mock<(tag: string | null) => void>;
  inspectFlow: Mock<(item: FlowExecutionChatItem) => void>;
  viewGraph: Mock<(flowId: string) => void>;
  flowStates: WritableSignal<Map<string, FlowState>>;
  pendingPlanReview: WritableSignal<PlanReviewRequest | null>;
  pendingContextReview: WritableSignal<PreviewContext | null>;
  isDebugMode: WritableSignal<boolean>;
  isEditMode: WritableSignal<boolean>;
  getFileContent: Mock<(path: string, ref: string) => Promise<string>>;
}

describe('BlockRouterComponent', () => {
  let component: BlockRouterComponent;
  let fixture: ComponentFixture<BlockRouterComponent>;
  let componentRef: ComponentRef<BlockRouterComponent>;
  let mockFacade: MockTimelineFacade;
  let submitContextApprovalSpy: Mock;

  beforeEach(async () => {
    submitContextApprovalSpy = vi.fn();
    mockFacade = {
      rawFeed: signal<ChatItem[]>([]),
      isItemDimmed: vi.fn(() => false),
      isItemCollapsed: vi.fn(() => false),
      hoveredTag: signal(null),
      selectedTag: signal(null),
      setHoveredTag: vi.fn(),
      toggleSelectedTag: vi.fn(),
      inspectFlow: vi.fn(),
      viewGraph: vi.fn(),
      flowStates: signal(new Map<string, FlowState>()),
      pendingPlanReview: signal(null),
      pendingContextReview: signal(null),
      isDebugMode: signal(false),
      isEditMode: signal(false),
      getFileContent: vi.fn().mockResolvedValue(''),
    };

    await TestBed.configureTestingModule({
      imports: [BlockRouterComponent],
      providers: [
        { provide: TimelineFacade, useValue: mockFacade },
        {
          provide: ChatConnectionService,
          useValue: {
            submitContextApproval: submitContextApprovalSpy,
            submitPlanReviewDecision: vi.fn(),
          },
        },
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(BlockRouterComponent);
    component = fixture.componentInstance;
    componentRef = fixture.componentRef;
  });

  it('should route to the user message block for prompt type', async () => {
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
  });

  it('should route to the model message block for model type', async () => {
    componentRef.setInput('chatItem', {
      id: '2',
      type: 'model',
      content: 'Model text',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    } as ChatItem);

    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-model-message-block')).toBeTruthy();
  });

  it('should route to the system whisper block for system type', async () => {
    componentRef.setInput('chatItem', {
      id: '3',
      type: 'system',
      content: 'Workspace transitioned to golang',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    } as ChatItem);

    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-system-whisper-block')).toBeTruthy();
  });

  it('should route to the file delta block', async () => {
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

    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-file-delta-block')).toBeTruthy();
  });

  it('should route to the flow execution card, scope pendingPlanReview only to running epic cards, and forward worker quick-launch', async () => {
    mockFacade.pendingPlanReview.set({
      prompt: 'Review Epic Blueprint',
      plan: { goal: 'Epic Goal', invariants: '', packages: [] },
    });
    mockFacade.pendingContextReview.set({
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Rules',
      longTermMemory: [],
      recentHistory: ['[agent-1] Do A'],
      fileContexts: [{ path: 'src/a.go', level: 'injected', tokenCount: 100 }],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });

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
      timestamp: Temporal.Now.instant() as Temporal.Instant,
      tombstoned: false,
    };
    componentRef.setInput('chatItem', fanOutItem);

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

    expect(submitContextApprovalSpy).toHaveBeenCalledWith(true, ['src/a.go'], [0]);
  });
});