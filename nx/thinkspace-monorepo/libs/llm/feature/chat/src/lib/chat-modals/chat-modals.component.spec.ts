import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  ContextStage,
  FlowExecutionChatItem,
  PreviewContext,
} from '@org/llm-domain-chat';
import { ThinkStateScaffoldSpec } from '@org/llm-domain-thinkspace';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import { ChatScaffoldPromptComponent } from '@org/llm-ui-chat';
import { ContextInspectorComponent } from '@org/llm-ui-core';
import { FlowInspectorComponent } from '@org/llm-ui-flow';
import { ChatModalsComponent } from './chat-modals.component';

describe('ChatModalsComponent', () => {
  let fixture: ComponentFixture<ChatModalsComponent>;

  const pendingContextReviewSig = signal<PreviewContext | null>(null);
  const activeScaffoldSpecSig = signal<ThinkStateScaffoldSpec | null>(null);
  const inspectedFlowSig = signal<FlowExecutionChatItem | null>(null);
  const inspectedGraphIdSig = signal<string | null>(null);
  const modalRecipeInspectionSig = signal<unknown>(null);
  const submitContextApprovalSpy = vi.fn();
  const saveScaffoldConfigSpy = vi.fn().mockResolvedValue(null);
  const closeRecipeModalSpy = vi.fn();
  const closeInspectionSpy = vi.fn(() => {
    inspectedFlowSig.set(null);
    inspectedGraphIdSig.set(null);
  });

  beforeEach(async () => {
    vi.clearAllMocks();
    pendingContextReviewSig.set(null);
    activeScaffoldSpecSig.set(null);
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
          provide: ThinkspaceStateService,
          useValue: {
            activeScaffoldSpec: activeScaffoldSpecSig,
            saveScaffoldConfig: saveScaffoldConfigSpy,
          },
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

  it('mounts reusable ChatScaffoldPromptComponent in mode="configure" when activeScaffoldSpec is loaded and saves or closes cleanly', async () => {
    activeScaffoldSpecSig.set({
      spaceId: 'coding',
      sourceRoot: 'main',
      thinkState: 'typescript',
      hasToolchain: true,
      recommendedRuntime: 'local',
      currentRootRuntime: 'local',
      recommendedLocalVerify: 'safe',
      currentLocalVerify: 'none',
      scaffoldDirectories: ['src', 'docs'],
      configTargetPath: '/space/chats/configs/typescript.yaml',
      configExistsOnDisk: true,
      configYaml: 'typescript:\n  version: 5\n',
      defaultConfigYaml: 'typescript:\n  version: 5\n',
      container: {
        supported: true,
        state: 'unavailable',
        ready: false,
        image: 'thinkspace/typescript-plugin:latest',
        supportsChallenge: true,
        requirements: [],
        activeCommands: [],
      },
      localProfiles: [],
    });
    fixture.detectChanges();

    const promptDebug = fixture.debugElement.query(
      By.directive(ChatScaffoldPromptComponent)
    );
    expect(promptDebug).toBeTruthy();
    const promptComp = promptDebug.componentInstance as ChatScaffoldPromptComponent;
    expect(promptComp.mode()).toBe('configure');

    promptComp.saveConfiguration();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(saveScaffoldConfigSpy).toHaveBeenCalledWith('typescript', {
      sourceRoot: 'main',
      selectedRuntime: 'local',
      localVerify: 'none',
      configYaml: 'typescript:\n  version: 5\n',
    });
    expect(activeScaffoldSpecSig()).toBeNull();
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