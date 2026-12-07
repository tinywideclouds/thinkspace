import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Component, input, output, signal, WritableSignal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { of } from 'rxjs';
import { WikipediaClientService } from '@org/core-wiki-client';
import { ChatContainerComponent } from './chat-container.component';
import {
  ChatConnectionService,
  FlowStore,
  CognitiveStore,
  PendingScaffoldRequest,
  ThinkspaceStateService,
  FlowState,
  LogItem,
  FlowExecutionChatItem,
  InspectedFileChange,
  DEFAULT_SPACE_SETTINGS,
} from '@org/llm-state-chat';
import {
  PreviewContext,
  ComposerCommand,
  ContextStage,
  DelegationStrategy,
  EpicFinalResolutionPrompt,
  FileContextMetaData,
  AttentionFocus,
  PhaseGateState,
  PlanReviewRequest,
  SpaceSettings,
  ThinkStateShortcut,
} from '@org/llm-core-facade';
import { ContextInspectorComponent } from '@org/llm-ui-core';
import { ChatInputComponent } from '@org/llm-ui-chat-input';
import { TimelineFacade, LinearFeedComponent } from '@org/llm-ui-timeline';
import { CognitiveGraphComponent } from '@org/llm-ui-cognitive-graph';
import { FocusHudComponent } from '@org/llm-ui-hud';
import { DeskComponent } from '@org/llm-ui-workbench';
import { FlowGraphManagerComponent } from '@org/llm-ui-flow-graph';
import { EpicGraphManagerComponent } from '@org/llm-ui-epic-graph';
import { describe, beforeEach, afterEach, it, expect, vi, Mock } from 'vitest';

@Component({ selector: 'llm-linear-feed', standalone: true, template: '' })
class MockLinearFeedComponent {
  suppressBuiltinToc = input<boolean>(false);
}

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
  fileSelected = output<string>();
}

@Component({ selector: 'llm-flow-graph-manager', standalone: true, template: '' })
class MockFlowGraphManagerComponent {
  flowId = input<any>();
  blueprintClosed = output<void>();
}

@Component({ selector: 'llm-epic-graph-manager', standalone: true, template: '' })
class MockEpicGraphManagerComponent {
  plan = input<any>();
  reviewPrompt = input<any>();
  editable = input<any>();
  flowId = input<any>();
  fileChanges = input<any>();
  liveFlow = input<any>();
  pendingPhaseGate = input<any>();
  pendingFinalResolution = input<any>();
  planDecided = output<any>();
  phaseGateDecision = output<any>();
  phaseGatePauseToggled = output<any>();
  finalResolutionDecided = output<any>();
  openExecutionTrace = output<any>();
  openSubGraph = output<any>();
}

interface MockConnectionService {
  connected: WritableSignal<boolean>;
  clearSession: Mock<() => void>;
  submitContextApproval: Mock<
    (
      approved: boolean,
      paths?: string[],
      indices?: number[],
      branchInstructions?: Record<string, string>
    ) => void
  >;
  submitPrompt: Mock<(input: unknown) => void>;
  selectStrategy: Mock<(decision: unknown) => void>;
  submitPlanReviewDecision: Mock<(dec: unknown) => void>;
  submitPhaseGateDecision: Mock<(dec: unknown) => void>;
  setPhaseGatePaused: Mock<(paused: boolean) => void>;
  pausePhaseGateOnActivity: Mock<() => void>;
}

interface MockFlowStore {
  systemLogs: WritableSignal<LogItem[]>;
  flowStates: WritableSignal<Map<string, FlowState>>;
  retainLogs: WritableSignal<boolean>;
  inspectedFlow: WritableSignal<FlowExecutionChatItem | null>;
  inspectedLiveFlowItem: WritableSignal<FlowExecutionChatItem | null>;
  inspectedGraphId: WritableSignal<string | null>;
  inspectedFileChanges: WritableSignal<InspectedFileChange[]>;
  manualClearLogs: Mock<() => void>;
  appendSystemLog: Mock<(level: string, message: string) => void>;
}

interface MockCognitiveStore {
  activeWorkbench: WritableSignal<FileContextMetaData[]>;
  pendingContextReview: WritableSignal<PreviewContext | null>;
  pendingScaffold: WritableSignal<PendingScaffoldRequest | null>;
  pendingStrategy: WritableSignal<boolean>;
  pendingStrategyCanChallenge: WritableSignal<boolean>;
  pendingReviewBranch: WritableSignal<string | null>;
  pendingPhaseGate: WritableSignal<PhaseGateState | null>;
  pendingPlanReview: WritableSignal<PlanReviewRequest | null>;
  pendingEpicFinalResolution: WritableSignal<EpicFinalResolutionPrompt | null>;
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
  commands: WritableSignal<ComposerCommand[]>;
  hasChatRole: WritableSignal<boolean>;
  supportsChallenge: WritableSignal<boolean>;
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
  let mockWikiClient: { searchTitles: Mock };

  afterEach(() => {
    vi.useRealTimers();
  });

  beforeEach(async () => {
    mockWikiClient = {
      searchTitles: vi.fn(() =>
        of([
          {
            pageId: 101,
            title: 'Epic of Gilgamesh',
            url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
            retrievalUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
            description: 'Epic poem from ancient Mesopotamia',
          },
        ])
      ),
    };

    mockConnection = {
      connected: signal(true),
      clearSession: vi.fn(),
      submitContextApproval: vi.fn(),
      submitPrompt: vi.fn(),
      selectStrategy: vi.fn(),
      submitPlanReviewDecision: vi.fn(),
      submitPhaseGateDecision: vi.fn(),
      setPhaseGatePaused: vi.fn(),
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
      appendSystemLog: vi.fn(),
    };

    mockCognitive = {
      activeWorkbench: signal<FileContextMetaData[]>([]),
      pendingContextReview: signal<PreviewContext | null>(null),
      pendingScaffold: signal<PendingScaffoldRequest | null>(null),
      pendingStrategy: signal(false),
      pendingStrategyCanChallenge: signal(false),
      pendingReviewBranch: signal<string | null>(null),
      pendingPhaseGate: signal<PhaseGateState | null>(null),
      pendingPlanReview: signal<PlanReviewRequest | null>(null),
      pendingEpicFinalResolution: signal<EpicFinalResolutionPrompt | null>(null),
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
      commands: signal([
        {
          id: 'flow:guided_epic',
          slash: '/guided',
          label: 'Guided Epic',
          description: 'Timeline-paced DAG',
          kind: 'mode',
          flow: 'guided_epic',
        },
      ]),
      hasChatRole: signal(true),
      supportsChallenge: signal(true),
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
        { provide: WikipediaClientService, useValue: mockWikiClient },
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
    globalThis.localStorage?.removeItem('llm.shell.rightPanelOpen');
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('creates the chat surface, passes commands to ChatInputComponent, and forwards Desk file clicks to workbenchFileRequested', () => {
    expect(component).toBeTruthy();
    expect(mockWorkspace.loadSpaceSettings).toHaveBeenCalledWith('space-1');
    expect(mockWorkspace.loadShortcuts).toHaveBeenCalledWith({
      spaceId: 'space-1',
      chatId: 'chat-1',
    });

    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    expect((inputDebug.componentInstance as ChatInputComponent).commands()).toEqual(
      mockWorkspace.commands()
    );

    const fileSpy = vi.spyOn(component.workbenchFileRequested, 'emit');
    const deskDebug = fixture.debugElement.query(By.directive(MockDeskComponent));
    (deskDebug.componentInstance as MockDeskComponent).fileSelected.emit('docs/hymn.md');
    expect(fileSpy).toHaveBeenCalledWith('docs/hymn.md');
  });

  it('queries WikipediaClientService on !w input, populates bangSuggestions, and forwards contextSources with retrievalUrl on submit', () => {
    vi.useFakeTimers();

    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    const chatInput = inputDebug.componentInstance as ChatInputComponent;
    const textarea = inputDebug.nativeElement.querySelector('textarea') as HTMLTextAreaElement;

    textarea.value = '!w the epic of';
    chatInput.onAdditionalInput(textarea);
    fixture.detectChanges();

    vi.advanceTimersByTime(200);
    fixture.detectChanges();

    expect(mockWikiClient.searchTitles).toHaveBeenCalledWith('the epic of', { limit: 8 });
    expect(component.bangSuggestions()).toHaveLength(1);
    expect(component.bangSuggestions()[0].title).toBe('Epic of Gilgamesh');

    chatInput.onKeydown(new KeyboardEvent('keydown', { key: 'Enter', cancelable: true }), textarea);
    fixture.detectChanges();

    textarea.value = 'Summarize Tablet XI';
    chatInput.submitAndReset(textarea);
    fixture.detectChanges();

    expect(mockConnection.submitPrompt).toHaveBeenCalledWith({
      text: 'Summarize Tablet XI',
      roleOverride: undefined,
      contextSources: [
        {
          kind: 'wikipedia',
          title: 'Epic of Gilgamesh',
          url: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          retrievalUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
          description: 'Epic poem from ancient Mesopotamia',
        },
      ],
    });
  });

  it('toggles the right Workbench & Logs push panel on and off', () => {
    expect(component.isRightPanelOpen()).toBe(true);
    expect(fixture.debugElement.query(By.directive(MockDeskComponent))).toBeTruthy();

    const toggleBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Toggle Workbench and Logs panel"]'
    ) as HTMLButtonElement;
    toggleBtn.click();
    fixture.detectChanges();

    expect(component.isRightPanelOpen()).toBe(false);
    expect(fixture.debugElement.query(By.directive(MockDeskComponent))).toBeNull();

    toggleBtn.click();
    fixture.detectChanges();

    expect(component.isRightPanelOpen()).toBe(true);
    expect(fixture.debugElement.query(By.directive(MockDeskComponent))).toBeTruthy();
  });

  it('toggles Full Focus mode via Ctrl+\\ and exits cleanly on Escape without stealing Escape from inputs', () => {
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: '\\', ctrlKey: true, bubbles: true })
    );
    fixture.detectChanges();

    expect(component.isFocusMode()).toBe(true);
    expect(fixture.debugElement.query(By.directive(MockFocusHudComponent))).toBeNull();
    expect(fixture.debugElement.query(By.directive(MockDeskComponent))).toBeNull();

    const textarea = fixture.nativeElement.querySelector('textarea') as HTMLTextAreaElement;
    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    fixture.detectChanges();
    expect(component.isFocusMode()).toBe(true);

    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    fixture.detectChanges();
    expect(component.isFocusMode()).toBe(false);
  });

  it('mounts ContextInspector modal ONLY on ContextStage.MANAGER and suppresses modal on ContextStage.WORKER', () => {
    mockCognitive.pendingContextReview.set({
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
    expect(mockConnection.submitContextApproval).toHaveBeenCalledWith(
      true,
      ['src/main.go'],
      [0],
      undefined
    );

    inspector.reviewCancelled.emit();
    expect(mockConnection.submitContextApproval).toHaveBeenCalledWith(false);
  });

  it('opens EpicGraphManager on inspectedGraphId, routes Final Resolution to selectStrategy, and supports drilling into child sub-flows', () => {
    const completedPlan = {
      goal: 'Harden Parser',
      invariants: 'No panics',
      packages: [
        {
          id: 'wp-1',
          title: 'Parser',
          instruction: 'Implement parser',
          dependsOn: [],
          targetFiles: ['src/parser.go'],
          agentCount: 1,
          requireGate: false,
          status: 'completed',
          attempt: 1,
          subFlowId: 'flow-sub-1',
        },
      ],
    };

    mockFlow.inspectedLiveFlowItem.set({
      id: 'flow-ev-final',
      type: 'flow_execution',
      timestamp: { toString: () => '2026-10-23T12:00:00Z' } as unknown as Temporal.Instant,
      tombstoned: false,
      content: 'All waves staged on candidate/epic-final',
      flowId: 'epic-0017-guided',
      taskId: 'epic-0017',
      task: 'Harden Parser',
      status: 'RUNNING',
      error: '',
      agents: [],
      epicPlan: completedPlan,
    });
    mockFlow.inspectedGraphId.set('epic-0017-guided');
    mockCognitive.pendingEpicFinalResolution.set({
      epicFlowId: 'epic-0017-guided',
      goal: 'Harden Parser',
      branchName: 'candidate/epic-final',
      completedPackages: 1,
      totalPackages: 1,
      summary: 'All waves staged on candidate/epic-final',
      canChallenge: true,
    });
    fixture.detectChanges();

    const epicDebug = fixture.debugElement.query(By.directive(MockEpicGraphManagerComponent));
    const inst = epicDebug.componentInstance as MockEpicGraphManagerComponent;
    inst.finalResolutionDecided.emit('adversarial_audit');
    expect(mockConnection.selectStrategy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.CHALLENGE,
      autoAccept: false,
    });

    component.openChildSubGraph('flow-sub-1');
    fixture.detectChanges();
    expect(mockFlow.inspectedGraphId()).toBe('flow-sub-1');
    expect(component.parentEpicGraphId()).toBe('epic-0017-guided');

    component.returnToParentEpic();
    fixture.detectChanges();
    expect(mockFlow.inspectedGraphId()).toBe('epic-0017-guided');
    expect(component.parentEpicGraphId()).toBeNull();
  });

  it('pauses active phase gate timer when user interacts with ChatInputComponent', () => {
    const inputDebug = fixture.debugElement.query(By.directive(ChatInputComponent));
    (inputDebug.componentInstance as ChatInputComponent).userActivity.emit();
    expect(mockConnection.pausePhaseGateOnActivity).toHaveBeenCalled();
  });
});