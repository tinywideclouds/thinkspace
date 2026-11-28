import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Component, input, output, signal, WritableSignal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { ChatContainerComponent } from './chat-container.component';
import {
  ChatConnectionService,
  FlowStore,
  CognitiveStore,
  ThinkspaceStateService,
  FlowState,
  LogItem,
  FlowExecutionChatItem,
  InspectedFileChange,
  DEFAULT_SPACE_SETTINGS,
} from '@org/llm-state-chat';
import {
  PreviewContext,
  ContextStage,
  FileContextMetaData,
  AttentionFocus,
  PhaseGateState,
  PlanReviewRequest,
  SpaceSettings,
  ThinkStateShortcut,
} from '@org/llm-core-facade';
import {
  ChatInputComponent,
  ContextInspectorComponent,
  SpaceSettingsModalComponent,
} from '@org/llm-ui-core';
import { TimelineFacade, LinearFeedComponent } from '@org/llm-ui-timeline';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import { FocusHudComponent } from '@org/llm-ui-hud';
import { DeskComponent } from '@org/llm-ui-workbench';
import { FlowGraphManagerComponent } from '@org/llm-ui-flow-graph';
import { EpicGraphManagerComponent } from '@org/llm-ui-epic-graph';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';

@Component({ selector: 'llm-linear-feed', standalone: true, template: '' })
class MockLinearFeedComponent {}

@Component({ selector: 'llm-cognitive-graph', standalone: true, template: '' })
class MockCognitiveGraphComponent {}

@Component({ selector: 'llm-focus-hud', standalone: true, template: '' })
class MockFocusHudComponent {
  focus = input<any>();
  activeHoverTag = input<any>();
  tagHovered = output<any>();
  tagClicked = output<any>();
}

@Component({ selector: 'llm-desk', standalone: true, template: '' })
class MockDeskComponent {
  items = input<any>();
  fileSelected = output<any>();
}

@Component({ selector: 'llm-flow-graph-manager', standalone: true, template: '' })
class MockFlowGraphManagerComponent {
  flowId = input<any>();
}

@Component({ selector: 'llm-epic-graph-manager', standalone: true, template: '' })
class MockEpicGraphManagerComponent {
  plan = input<any>();
  reviewPrompt = input<any>();
  editable = input<any>();
  flowId = input<any>();
  fileChanges = input<any>();
  planDecided = output<any>();
  openExecutionTrace = output<any>();
}

interface MockConnectionService {
  connected: WritableSignal<boolean>;
  clearSession: Mock<() => void>;
  submitContextApproval: Mock<(approved: boolean, paths?: string[], indices?: number[]) => void>;
  submitPrompt: Mock<(input: unknown) => void>;
  submitPlanReviewDecision: Mock<(dec: unknown) => void>;
  pausePhaseGateOnActivity: Mock<() => void>;
}

interface MockFlowStore {
  systemLogs: WritableSignal<LogItem[]>;
  flowStates: WritableSignal>;
  retainLogs: WritableSignal<boolean>;
  inspectedFlow: WritableSignal<FlowExecutionChatItem | null>;
  inspectedLiveFlowItem: WritableSignal<FlowExecutionChatItem | null>;
  inspectedGraphId: WritableSignal<string | null>;
  inspectedFileChanges: WritableSignal<InspectedFileChange[]>;
  manualClearLogs: Mock<() => void>;
}

interface MockCognitiveStore {
  activeWorkbench: WritableSignal<FileContextMetaData[]>;
  pendingContextReview: WritableSignal<PreviewContext | null>;
  pendingTransition: WritableSignal<{ targetDomain: string; reasoning: string } | null>;
  pendingStrategy: WritableSignal<boolean>;
  pendingReviewBranch: WritableSignal<string | null>;
  pendingPhaseGate: WritableSignal<PhaseGateState | null>;
  pendingPlanReview: WritableSignal<PlanReviewRequest | null>;
  copyFullContextPreview: Mock<(previewId: string) => void>;
}

interface MockTimelineFacade {
  viewMode: WritableSignal<'linear' | 'cognitive'>;
  hoveredTag: WritableSignal<string | null>;
  activeFocus: WritableSignal<AttentionFocus | null>;
  isEditMode: WritableSignal<boolean>;
  modalRecipeInspection: WritableSignal<unknown>;
  modalRecipeMode: WritableSignal<'compare' | 'sent'>;
  toggleEditMode: Mock<() => void>;
  closeRecipeModal: Mock<() => void>;
  uiSettings: {
    tagFilterMode: WritableSignal<'visual' | 'context'>;
  };
}

interface MockWorkspaceState {
  spaces: WritableSignal<{ id: string; name: string; isConfigured: boolean }[]>;
  activeSpaceId: WritableSignal<string | null>;
  chats: WritableSignal<{ id: string; name: string; createdAt: string }[]>;
  activeChatId: WritableSignal<string | null>;
  spaceSettings: WritableSignal<SpaceSettings>;
  shortcuts: WritableSignal<ThinkStateShortcut[]>;
  hasChatRole: WritableSignal<boolean>;
  loadChats: Mock<(spaceId: string) => void>;
  createChat: Mock<(name: string) => void>;
  loadSpaceSettings: Mock<(spaceId?: string) => Promise<SpaceSettings>>;
  updateSpaceSettings: Mock<(settings: SpaceSettings) => Promise<SpaceSettings>>;
  loadShortcuts: Mock<(opts?: unknown) => Promise<ThinkStateShortcut[]>>;
}

describe('ChatContainerComponent', () => {
  let component: ChatContainerComponent;
  let fixture: ComponentFixture<ChatContainerComponent>;

  let mockConnection: MockConnectionService;
  let mockFlow: MockFlowStore;
  let mockCognitive: MockCognitiveStore;
  let mockWorkspace: MockWorkspaceState;
  let mockTimelineFacade: MockTimelineFacade;

  beforeEach(async () => {
    mockConnection = {
      connected: signal(true),
      clearSession: vi.fn(),
      submitContextApproval: vi.fn(),
      submitPrompt: vi.fn(),
      submitPlanReviewDecision: vi.fn(),
      pausePhaseGateOnActivity: vi.fn(),
    };

    mockFlow = {
      systemLogs: signal<LogItem[]>([]),
      flowStates: signal(new Map<string, FlowState>()),
      retainLogs: signal(false),
      inspectedFlow: signal<FlowExecutionChatItem | null>(null),
      inspectedLiveFlowItem: signal<FlowExecutionChatItem | null>(null),
      inspectedGraphId: signal<string | null>(null),
      inspectedFileChanges: signal<InspectedFileChange[]>([]),
      manualClearLogs: vi.fn(),
    };

    mockCognitive = {
      activeWorkbench: signal<FileContextMetaData[]>([]),
      pendingContextReview: signal<PreviewContext | null>(null),
      pendingTransition: signal<{ targetDomain: string; reasoning: string } | null>(null),
      pendingStrategy: signal(false),
      pendingReviewBranch: signal<string | null>(null),
      pendingPhaseGate: signal<PhaseGateState | null>(null),
      pendingPlanReview: signal<PlanReviewRequest | null>(null),
      copyFullContextPreview: vi.fn(),
    };

    mockTimelineFacade = {
      viewMode: signal('linear'),
      hoveredTag: signal<string | null>(null),
      activeFocus: signal<AttentionFocus | null>({
        primaryFocus: ['auth'],
        relatedContext: [],
        dormantLenses: [],
      }),
      isEditMode: signal(false),
      modalRecipeInspection: signal(null),
      modalRecipeMode: signal('compare'),
      toggleEditMode: vi.fn(),
      closeRecipeModal: vi.fn(),
      uiSettings: {
        tagFilterMode: signal('visual'),
      },
    };

    mockWorkspace = {
      spaces: signal([{ id: 'space-1', name: 'Dev', isConfigured: true }]),
      activeSpaceId: signal('space-1'),
      chats: signal([{ id: 'chat-1', name: 'Refactor', createdAt: '2026-10-21T00:00:00Z' }]),
      activeChatId: signal('chat-1'),
      spaceSettings: signal(DEFAULT_SPACE_SETTINGS),
      shortcuts: signal([
        { id: 'review', label: 'Review', role: 'manager', flow: 'auto', prompt: 'Review code' },
      ]),
      hasChatRole: signal(true),
      loadChats: vi.fn(),
      createChat: vi.fn(),
      loadSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
      updateSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
      loadShortcuts: vi.fn().mockResolvedValue([]),
    };

    await TestBed.configureTestingModule({
      imports: [ChatContainerComponent],
      providers: [
        { provide: ChatConnectionService, useValue: mockConnection },
        { provide: FlowStore, useValue: mockFlow },
        { provide: CognitiveStore, useValue: mockCognitive },
        { provide: ThinkspaceStateService, useValue: mockWorkspace },
        { provide: TimelineFacade, useValue: mockTimelineFacade },
      ],
    })
      .overrideComponent(ChatContainerComponent, {
        remove: {
          imports: [
            LinearFeedComponent,
            CognitiveGraphComponent,
            FocusHudComponent,
            DeskComponent,
            FlowGraphManagerComponent,
            EpicGraphManagerComponent,
          ],
        },
        add: {
          imports: [
            MockLinearFeedComponent,
            MockCognitiveGraphComponent,
            MockFocusHudComponent,
            MockDeskComponent,
            MockFlowGraphManagerComponent,
            MockEpicGraphManagerComponent,
          ],
        },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ChatContainerComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('should create the shell component and load space settings and shortcuts', () => {
    expect(component).toBeTruthy();
    expect(mockWorkspace.loadSpaceSettings).toHaveBeenCalledWith('space-1');
    expect(mockWorkspace.loadShortcuts).toHaveBeenCalledWith({
      spaceId: 'space-1',
      chatId: 'chat-1',
    });
  });

  it('should clear chat session when switching chats', () => {
    component.onChatSelected('chat-2');
    expect(mockWorkspace.activeChatId()).toBe('chat-2');
    expect(mockConnection.clearSession).toHaveBeenCalled();
  });

  it('should mount FlowGraphManagerComponent when inspectedGraphId is set without an EpicGraphPlan', () => {
    mockFlow.inspectedGraphId.set('flow-abc');
    fixture.detectChanges();

    const managerDebug = fixture.debugElement.query(By.directive(MockFlowGraphManagerComponent));
    expect(managerDebug).toBeTruthy();
    expect((managerDebug.componentInstance as MockFlowGraphManagerComponent).flowId()).toBe(
      'flow-abc'
    );
  });

  it('should mount EpicGraphManagerComponent in editable Blueprint Review mode on pendingPlanReview and forward decision', () => {
    const samplePlan = {
      goal: 'Guided Refactor',
      invariants: 'Disjoint files',
      packages: [
        {
          id: 'wp-1',
          title: 'Core',
          instruction: 'Add ModelSpec',
          dependsOn: [],
          targetFiles: ['a.go'],
          agentCount: 1,
          requireGate: true,
          status: 'pending',
          attempt: 0,
        },
      ],
    };

    mockCognitive.pendingPlanReview.set({
      plan: samplePlan,
      prompt: 'Review blueprint',
    });
    fixture.detectChanges();

    const epicDebug = fixture.debugElement.query(By.directive(MockEpicGraphManagerComponent));
    expect(epicDebug).toBeTruthy();
    const inst = epicDebug.componentInstance as MockEpicGraphManagerComponent;
    expect(inst.editable()).toBe(true);

    inst.planDecided.emit({
      approved: true,
      tunedPlan: samplePlan,
      reason: 'Ship it',
    });
    expect(mockConnection.submitPlanReviewDecision).toHaveBeenCalledWith({
      approved: true,
      tunedPlan: samplePlan,
      reason: 'Ship it',
    });
  });

  it('should mount EpicGraphManagerComponent in Wave Plan mode when inspecting an Epic and toggle to Execution Trace', () => {
    mockFlow.inspectedLiveFlowItem.set({
      id: 'flow-ev-1',
      type: 'flow_execution',
      timestamp: { toString: () => '2026-10-23T12:00:00Z' } as unknown as Temporal.Instant,
      tombstoned: false,
      content: 'Running Wave 2',
      flowId: 'epic-0017-guided',
      taskId: 'epic-0017',
      task: 'Refactor',
      status: 'RUNNING',
      error: '',
      agents: [],
      epicPlan: {
        goal: 'Refactor',
        invariants: '',
        packages: [
          {
            id: 'wp-1',
            title: 'Core',
            instruction: 'Do core',
            dependsOn: [],
            targetFiles: ['a.go'],
            agentCount: 1,
            requireGate: false,
            status: 'completed',
            attempt: 1,
          },
        ],
      },
    });
    mockFlow.inspectedGraphId.set('epic-0017-guided');
    fixture.detectChanges();

    expect(component.dagOverlayTab()).toBe('epic_plan');
    expect(fixture.debugElement.query(By.directive(MockEpicGraphManagerComponent))).toBeTruthy();

    // Switch to Execution Trace (TB)
    component.switchToExecutionTrace('epic-0017-guided');
    fixture.detectChanges();

    expect(component.dagOverlayTab()).toBe('execution_trace');
    expect(fixture.debugElement.query(By.directive(MockFlowGraphManagerComponent))).toBeTruthy();
  });

  it('should mount ContextInspector modal when pendingContextReview is set and forward approval/abort decisions', () => {
    mockCognitive.pendingContextReview.set({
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

    const inspectorDebug = fixture.debugElement.query(By.directive(ContextInspectorComponent));
    expect(inspectorDebug).toBeTruthy();

    const inspector = inspectorDebug.componentInstance as ContextInspectorComponent;
    inspector.onApprove();
    expect(mockConnection.submitContextApproval).toHaveBeenCalledWith(true, ['src/main.go'], [0]);

    inspector.reviewCancelled.emit();
    expect(mockConnection.submitContextApproval).toHaveBeenCalledWith(false);
  });

  it('should open SpaceSettingsModal and persist saved settings', async () => {
    component.openSettings();
    fixture.detectChanges();

    const modalDebug = fixture.debugElement.query(By.directive(SpaceSettingsModalComponent));
    expect(modalDebug).toBeTruthy();

    const updated: SpaceSettings = {
      ...DEFAULT_SPACE_SETTINGS,
      guidedAutoContinueSeconds: 120,
      allowAgenticEpic: true,
    };
    await component.onSettingsSaved(updated);
    fixture.detectChanges();

    expect(mockWorkspace.updateSpaceSettings).toHaveBeenCalledWith(updated);
    expect(component.isSettingsOpen()).toBe(false);
  });

  it('should pause active phase gate timer when user interacts with ChatInputComponent', () => {
    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    expect(inputDebug).toBeTruthy();

    (inputDebug.componentInstance as ChatInputComponent).userActivity.emit();
    expect(mockConnection.pausePhaseGateOnActivity).toHaveBeenCalled();
  });
});