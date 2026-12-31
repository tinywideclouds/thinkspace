import { ComponentFixture, TestBed } from '@angular/core/testing';
import { computed, signal, Signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import {
  ChatMeta,
  ContainerReadinessStatus,
  Space,
} from '@org/llm-domain-thinkspace';
import {
  BatchUpdateEventTagsInput,
  CandidateReviewRequest,
  ChatItem,
  ContextStage,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  FlowExecutionChatItem,
  FlowRecoveryDecision,
  FlowRecoveryRequest,
  ModelFallbackRequest,
  PendingScaffoldRequest,
  PhaseGateAction,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
  ScaffoldDecisionInput,
  TimelineGapItem,
  TocDigestEntry,
  Turn,
  VisibleTimelineBlock,
} from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  ChatConnectionService,
  ChatSessionCoordinator,
  FlowState,
  TimelineFacade,
} from '@org/llm-state-chat';
import { LinearFeedComponent } from './linear-feed.component';

type StringSet = Set<string>;
type FlowStateMap = Map<string, FlowState>;

interface MockTimelineFacade {
  viewMode: WritableSignal<'linear' | 'cognitive'>;
  isDebugMode: WritableSignal<boolean>;
  isEditMode: WritableSignal<boolean>;
  isFocusMode: WritableSignal<boolean>;
  isTocOpen: WritableSignal<boolean>;
  externalLeftDrawerOpen: WritableSignal<boolean>;
  unansweredTailPromptId: WritableSignal<string | null>;
  hoveredTag: WritableSignal<string | null>;
  selectedTag: WritableSignal<string | null>;
  selectedTurnIds: WritableSignal<StringSet>;
  activeTagFilters: WritableSignal<StringSet>;
  pinnedTocEntries: WritableSignal<TocDigestEntry[]>;
  hudRelevantTocEntries: WritableSignal<TocDigestEntry[]>;
  otherTocEntries: WritableSignal<TocDigestEntry[]>;
  hasMoreDigests: WritableSignal<boolean>;
  isLoadingMoreDigests: WritableSignal<boolean>;
  rawFeed: WritableSignal<ChatItem[]>;
  visibleFeed: WritableSignal<Turn[]>;
  visibleEntries: Signal<VisibleTimelineBlock[]>;

  flowStates: WritableSignal<FlowStateMap>;
  isLoadingHistory: WritableSignal<boolean>;
  paginationSettings: WritableSignal<{ size: number; prefetchIndex: number }>;
  uiSettings: {
    tagFilterMode: WritableSignal<'visual' | 'context'>;
    bulkActionBarPosition: WritableSignal<'top' | 'bottom'>;
    tocFollowHud: WritableSignal<boolean>;
    showNewSpaceGuide: WritableSignal<boolean>;
    setShowNewSpaceGuide: Mock<(show: boolean) => void>;
  };

  fontScale: WritableSignal<number>;
  minFontScale: number;
  maxFontScale: number;
  increaseFontScale: Mock<() => void>;
  decreaseFontScale: Mock<() => void>;
  resetFontScale: Mock<() => void>;

  pendingContextReview: WritableSignal<PreviewContext | null>;
  activeFlowStagePlan: WritableSignal<null>;
  pendingStrategy: WritableSignal<boolean>;
  pendingStrategyCanChallenge: WritableSignal<boolean>;
  pendingStrategyCanMerge: WritableSignal<boolean>;
  pendingReview: WritableSignal<CandidateReviewRequest | null>;
  pendingReviewBranch: WritableSignal<string | null>;
  pendingScaffold: WritableSignal<PendingScaffoldRequest | null>;
  pendingPhaseGate: WritableSignal<PhaseGateState | null>;
  pendingPlanReview: WritableSignal<PlanReviewRequest | null>;
  pendingEpicFinalResolution: WritableSignal<EpicFinalResolutionPrompt | null>;
  pendingModelFallback: WritableSignal<ModelFallbackRequest | null>;
  pendingFlowRecovery: WritableSignal<FlowRecoveryRequest | null>;
  inspectedFlow: WritableSignal<FlowExecutionChatItem | null>;
  inspectedGraphId: WritableSignal<string | null>;

  isItemDimmed: Mock<(item: ChatItem) => boolean>;
  isItemCollapsed: Mock<(item: ChatItem) => boolean>;
  isTurnHighlighted: Mock<(turn: Turn) => boolean>;
  setHoveredTag: Mock<(tag: string | null) => void>;
  toggleSelectedTag: Mock<(tag: string) => void>;
  toggleTagFilter: Mock<(tag: string) => void>;
  toggleTurnSelection: Mock<(id: string) => void>;
  toggleToc: Mock<() => void>;
  toggleTocFollowHud: Mock<() => void>;
  toggleFocusMode: Mock<() => void>;
  toggleDigestExpanded: Mock<(id: string) => boolean>;
  resolveSelectedEventIds: Mock<() => string[]>;
  switchToConversationTrack: Mock<(targetTrack: string) => void>;
  switchToAsideTrack: Mock<(asideBranch: string) => void>;
  switchToMainTrack: Mock<(asideBranch?: string) => void>;
  promoteAsideTrack: Mock<(asideBranch: string, mode: string) => void>;
  cancelAsideTrackTurn: Mock<(asideBranch: string) => void>;
  inspectFlow: Mock<(flow: FlowExecutionChatItem) => void>;
  viewGraph: Mock<(flowId: string) => void>;
  copyFullContextPreview: Mock<(previewId: string) => void>;
  getFileContent: Mock<(path: string, ref: string) => Promise<string>>;
  getCachedContextRecipe: Mock;
  inspectContextRecipe: Mock;
  openRecipeModal: Mock;
  requestOpenInWorkbench: Mock<(path: string, ref?: string) => void>;
  toggleDebugMode: Mock<() => void>;
  toggleEditMode: Mock<() => void>;
}

interface MockConnectionService {
  sessionPhase: WritableSignal<
    'connecting' | 'resolving_chat' | 'hydrating' | 'no_chat' | 'ready'
  >;
  hydrationStatusMessage: WritableSignal<string>;
  submitPrompt: Mock<(text: string) => void>;
  retryTurn: Mock<(targetEventId: string) => void>;
  inlineEdit: Mock<(targetEventId: string, newText: string) => void>;
  forkChat: Mock<(targetEventId: string) => void>;
  cancelTurn: Mock<() => void>;
  loadInitialHistory: Mock<() => void>;
  loadHistoryPage: Mock<() => void>;
  submitContextApproval: Mock<(approved: boolean, paths?: string[], indices?: number[]) => void>;
  submitPlanReviewDecision: Mock<(decision: unknown) => void>;
  selectStrategy: Mock<(decision: unknown) => void>;
  submitEpicFinalResolution: Mock<(action: EpicFinalAction) => void>;
  submitReview: Mock<
    (decision: {
      selectedBranch?: string;
      selectedBranches?: string[];
      accepted: boolean;
      reason: string;
    }) => void
  >;
  submitScaffoldDecision: Mock<(decision: ScaffoldDecisionInput) => void>;
  submitPhaseGateDecision: Mock<(decision: { action: PhaseGateAction; guidance?: string }) => void>;
  submitModelFallbackDecision: Mock<(decision: unknown) => void>;
  submitFlowRecoveryDecision: Mock<(decision: FlowRecoveryDecision) => void>;
  setPhaseGatePaused: Mock<(paused: boolean) => void>;
}

interface MockSessionCoordinator {
  loadPreviousDigests: Mock<() => Promise<unknown>>;
  jumpToDigest: Mock<(digestId: string) => Promise<boolean>>;
  fillTimelineGap: Mock<(gap: TimelineGapItem) => Promise<void>>;
  tombstoneTurns: Mock<(ids: string[]) => Promise<void>>;
  detachTurns: Mock<(ids: string[]) => Promise<void>>;
  setTurnPin: Mock<(ids: string[], opts: unknown) => Promise<void>>;
  setDigestPin: Mock<(id: string, opts: unknown) => Promise<void>>;
  updateDigestTags: Mock<(id: string, tags: string[], replaceTags?: boolean) => Promise<unknown>>;
  batchUpdateTurnTags: Mock<(input: BatchUpdateEventTagsInput) => Promise<unknown>>;
}

interface MockThinkspaceState {
  activeSpaceId: WritableSignal<string | null>;
  spaces: WritableSignal<Space[]>;
  chats: WritableSignal<ChatMeta[]>;
  activeChatId: WritableSignal<string | null>;
  activeChat: Signal<ChatMeta | null>;
  activeThinkState: WritableSignal<string>;
  activeChatSourceRoot: WritableSignal<string>;
  isPreparingContainer: WritableSignal<boolean>;
  containerReadiness: WritableSignal<ContainerReadinessStatus | null>;
  loadScaffoldSpec: Mock<
    (thinkState?: string, spaceId?: string, sourceRoot?: string) => Promise<unknown>
  >;
  activatePreparedContainer: Mock<() => Promise<unknown>>;
  dismissContainerReadiness: Mock<() => void>;
}

describe('LinearFeedComponent', () => {
  let component: LinearFeedComponent;
  let fixture: ComponentFixture<LinearFeedComponent>;
  let mockFacade: MockTimelineFacade;
  let mockConnection: MockConnectionService;
  let mockCoordinator: MockSessionCoordinator;
  let mockWorkspaceState: MockThinkspaceState;
  let customVisibleEntries: WritableSignal<VisibleTimelineBlock[] | null>;

  beforeEach(async () => {
    const visibleFeedSig = signal<Turn[]>([
      {
        id: 'turn-1',
        leader: {
          id: '1',
          type: 'prompt',
          content: 'test',
          timestamp: Temporal.Now.instant(),
          tombstoned: false,
        } as ChatItem,
        blocks: [],
        tags: ['noir'],
      },
    ]);
    customVisibleEntries = signal<VisibleTimelineBlock[] | null>(null);
    const showNewSpaceGuideSig = signal<boolean>(true);

    mockFacade = {
      viewMode: signal('linear'),
      isDebugMode: signal(false),
      isEditMode: signal(false),
      isFocusMode: signal(false),
      isTocOpen: signal(false),
      externalLeftDrawerOpen: signal(false),
      unansweredTailPromptId: signal<string | null>(null),
      hoveredTag: signal<string | null>(null),
      selectedTag: signal<string | null>(null),
      selectedTurnIds: signal(new Set<string>()),
      activeTagFilters: signal(new Set<string>()),
      pinnedTocEntries: signal([]),
      hudRelevantTocEntries: signal([]),
      otherTocEntries: signal([]),
      hasMoreDigests: signal(false),
      isLoadingMoreDigests: signal(false),
      rawFeed: signal([]),
      visibleFeed: visibleFeedSig,
      visibleEntries: computed(
        () =>
          customVisibleEntries() ??
          visibleFeedSig().map((turn) => ({ kind: 'turn' as const, turn }))
      ),
      flowStates: signal(new Map<string, FlowState>()),
      isLoadingHistory: signal(false),
      paginationSettings: signal({ size: 20, prefetchIndex: 4 }),
      uiSettings: {
        tagFilterMode: signal('visual'),
        bulkActionBarPosition: signal('top'),
        tocFollowHud: signal(true),
        showNewSpaceGuide: showNewSpaceGuideSig,
        setShowNewSpaceGuide: vi.fn((val: boolean) => showNewSpaceGuideSig.set(val)),
      },

      fontScale: signal(100),
      minFontScale: 80,
      maxFontScale: 150,
      increaseFontScale: vi.fn(),
      decreaseFontScale: vi.fn(),
      resetFontScale: vi.fn(),

      pendingContextReview: signal(null),
      activeFlowStagePlan: signal(null),
      pendingStrategy: signal(false),
      pendingStrategyCanChallenge: signal(false),
      pendingStrategyCanMerge: signal(false),
      pendingReview: signal(null),
      pendingReviewBranch: signal(null),
      pendingScaffold: signal(null),
      pendingPhaseGate: signal(null),
      pendingPlanReview: signal(null),
      pendingEpicFinalResolution: signal(null),
      pendingModelFallback: signal(null),
      pendingFlowRecovery: signal(null),
      inspectedFlow: signal(null),
      inspectedGraphId: signal(null),

      isItemDimmed: vi.fn(() => false),
      isItemCollapsed: vi.fn(() => false),
      isTurnHighlighted: vi.fn(() => false),
      setHoveredTag: vi.fn(),
      toggleSelectedTag: vi.fn(),
      toggleTagFilter: vi.fn(),
      toggleTurnSelection: vi.fn(),
      toggleToc: vi.fn(),
      toggleTocFollowHud: vi.fn(),
      toggleFocusMode: vi.fn(),
      toggleDigestExpanded: vi.fn(() => true),
      resolveSelectedEventIds: vi.fn(() => ['1']),
      switchToConversationTrack: vi.fn(),
      switchToAsideTrack: vi.fn(),
      switchToMainTrack: vi.fn(),
      promoteAsideTrack: vi.fn(),
      cancelAsideTrackTurn: vi.fn(),
      inspectFlow: vi.fn(),
      viewGraph: vi.fn(),
      copyFullContextPreview: vi.fn(),
      getFileContent: vi.fn().mockResolvedValue(''),
      getCachedContextRecipe: vi.fn(() => null),
      inspectContextRecipe: vi.fn().mockResolvedValue(null),
      openRecipeModal: vi.fn(),
      requestOpenInWorkbench: vi.fn(),
      toggleDebugMode: vi.fn(),
      toggleEditMode: vi.fn(),
    };

    mockConnection = {
      sessionPhase: signal('ready'),
      hydrationStatusMessage: signal(''),
      submitPrompt: vi.fn(),
      retryTurn: vi.fn(),
      inlineEdit: vi.fn(),
      forkChat: vi.fn(),
      cancelTurn: vi.fn(),
      loadInitialHistory: vi.fn(),
      loadHistoryPage: vi.fn(),
      submitContextApproval: vi.fn(),
      submitPlanReviewDecision: vi.fn(),
      selectStrategy: vi.fn(),
      submitEpicFinalResolution: vi.fn(),
      submitReview: vi.fn(),
      submitScaffoldDecision: vi.fn(),
      submitPhaseGateDecision: vi.fn(),
      submitModelFallbackDecision: vi.fn(),
      submitFlowRecoveryDecision: vi.fn(),
      setPhaseGatePaused: vi.fn(),
    };

    mockCoordinator = {
      loadPreviousDigests: vi.fn().mockResolvedValue([]),
      jumpToDigest: vi.fn().mockResolvedValue(true),
      fillTimelineGap: vi.fn().mockResolvedValue(undefined),
      tombstoneTurns: vi.fn().mockResolvedValue(undefined),
      detachTurns: vi.fn().mockResolvedValue(undefined),
      setTurnPin: vi.fn().mockResolvedValue(undefined),
      setDigestPin: vi.fn().mockResolvedValue(undefined),
      updateDigestTags: vi.fn().mockResolvedValue(null),
      batchUpdateTurnTags: vi.fn().mockResolvedValue([]),
    };

    const wsChatsSig = signal<ChatMeta[]>([
      { id: 'chat-1', name: 'thoughts', createdAt: '2026-12-26T10:00:00Z' },
    ]);
    const wsActiveChatIdSig = signal<string | null>('chat-1');

    mockWorkspaceState = {
      activeSpaceId: signal('golang'),
      spaces: signal([{ id: 'golang', name: 'Go Backend', isConfigured: true }]),
      chats: wsChatsSig,
      activeChatId: wsActiveChatIdSig,
      activeChat: computed(
        () => wsChatsSig().find((c) => c.id === wsActiveChatIdSig()) ?? null
      ),
      activeThinkState: signal('golang'),
      activeChatSourceRoot: signal('main'),
      isPreparingContainer: signal(false),
      containerReadiness: signal<ContainerReadinessStatus | null>(null),
      loadScaffoldSpec: vi.fn().mockResolvedValue(null),
      activatePreparedContainer: vi.fn().mockResolvedValue(null),
      dismissContainerReadiness: vi.fn(() => mockWorkspaceState.containerReadiness.set(null)),
    };

    await TestBed.configureTestingModule({
      imports: [LinearFeedComponent],
      providers: [
        { provide: TimelineFacade, useValue: mockFacade },
        { provide: ChatConnectionService, useValue: mockConnection },
        { provide: ChatSessionCoordinator, useValue: mockCoordinator },
        { provide: ThinkspaceStateService, useValue: mockWorkspaceState },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(LinearFeedComponent);
    component = fixture.componentInstance;

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('creates the component', () => {
    expect(component).toBeTruthy();
  });

  it('mounts Left Slide-Over DigestTocDrawer, renders (...) gap and track_fork blocks, routes trailing gaps to loadInitialHistory, and wires ActionBar tag/pin/detach actions + TOC tag edits to ChatSessionCoordinator', async () => {
    mockFacade.isTocOpen.set(true);
    mockFacade.hudRelevantTocEntries.set([
      {
        digest: {
          id: 'd-hittites',
          title: 'Hittite Archives',
          summary: 'Tapikka and Sapinuwa.',
          isSticky: false,
          tags: ['hittites'],
          summarizedEvents: ['ev-1', 'ev-2'],
        },
        heading: 'Hittite Archives',
        chapterNumber: 1,
        expanded: true,
        loading: false,
        pinnedUI: false,
        pinnedContext: false,
        matchesHud: true,
        hoverMatch: false,
        turnCount: 1,
      },
    ]);
    customVisibleEntries.set([
      {
        kind: 'gap',
        gap: {
          kind: 'timeline_gap',
          id: 'gap:ev-2:1',
          afterEventId: 'ev-2',
          beforeEventId: '1',
        },
      },
      { kind: 'turn', turn: mockFacade.visibleFeed()[0] },
      {
        kind: 'track_fork',
        fork: {
          id: 'track-fork:bf-1',
          direction: 'outbound',
          targetTrack: 'main-01a2370e',
          currentTrack: 'main',
          forkPointId: '1',
          label: 'Forked conversation track main-01a2370e',
        },
      },
      {
        kind: 'gap',
        gap: {
          kind: 'timeline_gap',
          id: 'gap:1:tail',
          afterEventId: '1',
          beforeEventId: '',
          isTrailing: true,
        },
      },
    ]);

    fixture.detectChanges();
    await fixture.whenStable();

    const tocEl = fixture.nativeElement.querySelector('llm-digest-toc-drawer') as HTMLElement;
    expect(tocEl.textContent).toContain('Hittite Archives');

    // Edit chapter tags inside builtin TOC drawer
    const editTocTagsBtn = tocEl.querySelector(
      'button[aria-label="Edit tags for Hittite Archives"]'
    ) as HTMLButtonElement;
    editTocTagsBtn.click();
    fixture.detectChanges();

    const tocTagInput = tocEl.querySelector(
      'input[aria-label="Edit chapter tags"]'
    ) as HTMLInputElement;
    tocTagInput.value = 'hittites, diplomacy';
    tocTagInput.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const saveTocTagBtn = Array.from(tocEl.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === 'Save'
    ) as HTMLButtonElement;
    saveTocTagBtn.click();
    expect(mockCoordinator.updateDigestTags).toHaveBeenCalledWith(
      'd-hittites',
      ['hittites', 'diplomacy'],
      true
    );

    const jumpBtn = Array.from(tocEl.querySelectorAll('button')).find(
      (b) =>
        b.textContent?.includes('Show in timeline') ||
        b.textContent?.includes('Jump to chat turns')
    ) as HTMLButtonElement;
    jumpBtn.click();
    expect(mockCoordinator.jumpToDigest).toHaveBeenCalledWith('d-hittites');

    const gapEls = fixture.nativeElement.querySelectorAll(
      'llm-timeline-gap-block'
    ) as NodeListOf<HTMLElement>;
    expect(gapEls.length).toBe(2);
    (gapEls[0].querySelector('button') as HTMLButtonElement).click();
    expect(mockCoordinator.fillTimelineGap).toHaveBeenCalledWith(
      expect.objectContaining({ beforeEventId: '1', afterEventId: 'ev-2' })
    );

    (gapEls[1].querySelector('button') as HTMLButtonElement).click();
    expect(mockConnection.loadInitialHistory).toHaveBeenCalledTimes(1);

    const forkBlockEl = fixture.nativeElement.querySelector('llm-track-fork-block') as HTMLElement;
    expect(forkBlockEl).toBeTruthy();
    expect(forkBlockEl.textContent).toContain('main-01a2370e');
    (forkBlockEl.querySelector('button') as HTMLButtonElement).click();
    expect(mockFacade.switchToConversationTrack).toHaveBeenCalledWith('main-01a2370e');

    mockFacade.isEditMode.set(true);
    mockFacade.selectedTurnIds.set(new Set(['turn-1']));
    fixture.detectChanges();

    const actionBarEl = fixture.nativeElement.querySelector('llm-action-bar') as HTMLElement;

    // Clicking 'Tag Context' keeps edit mode open so the user can submit batch tag edits
    mockFacade.toggleEditMode.mockClear();
    const tagCtxBtn = Array.from(actionBarEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Tag Context')
    ) as HTMLButtonElement;
    tagCtxBtn.click();
    fixture.detectChanges();
    expect(mockFacade.toggleEditMode).not.toHaveBeenCalled();

    const removeExistingBtn = Array.from(actionBarEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('#noir')
    ) as HTMLButtonElement;
    removeExistingBtn.click();

    const batchTagInput = actionBarEl.querySelector(
      'input[aria-label="Batch tags to add or replace"]'
    ) as HTMLInputElement;
    batchTagInput.value = 'sinners, blues';
    batchTagInput.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const applyBatchTagsBtn = Array.from(actionBarEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Apply Tags')
    ) as HTMLButtonElement;
    applyBatchTagsBtn.click();

    expect(mockCoordinator.batchUpdateTurnTags).toHaveBeenCalledWith({
      eventIds: ['1'],
      addTags: ['sinners', 'blues'],
      removeTags: ['noir'],
    });
    expect(mockFacade.toggleEditMode).toHaveBeenCalledTimes(1);

    const pinLlmBtn = Array.from(actionBarEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Pin LLM')
    ) as HTMLButtonElement;
    pinLlmBtn.click();
    expect(mockCoordinator.setTurnPin).toHaveBeenCalledWith(['1'], {
      pinUI: true,
      pinContext: true,
    });

    const detachBtn = Array.from(actionBarEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Detach')
    ) as HTMLButtonElement;
    detachBtn.click();
    expect(mockCoordinator.detachTurns).toHaveBeenCalledWith(['1']);
  });

  it('nudges chat into available right-side margin, never closes on TOC clicks, and closes on viewport click only when overlapping', () => {
    const vp = component.viewport();
    if (!vp) {
      throw new Error('Expected the viewport to be initialized');
    }
    const containerEl = vp.containerRef().nativeElement;
    const wrapperEl = vp.contentWrapperRef().nativeElement;
    const tocAsideEl = fixture.nativeElement.querySelector(
      'llm-digest-toc-drawer aside'
    ) as HTMLElement;

    Object.defineProperty(containerEl, 'clientWidth', { value: 1400, configurable: true });
    Object.defineProperty(wrapperEl, 'offsetWidth', { value: 760, configurable: true });
    Object.defineProperty(tocAsideEl, 'offsetWidth', { value: 352, configurable: true });

    mockFacade.isTocOpen.set(true);
    fixture.detectChanges();
    component.recomputeTocGeometry();
    expect(component.tocNudgePx()).toBe(352);
    expect(component.isTocOverlappingChat()).toBe(false);

    const viewportHost = containerEl.closest('llm-scroll-viewport') as HTMLElement;
    viewportHost.click();
    expect(mockFacade.isTocOpen()).toBe(true);

    component.tocNudgePx.set(0);
    Object.defineProperty(containerEl, 'clientWidth', { value: 900, configurable: true });
    component.recomputeTocGeometry();
    expect(component.tocNudgePx()).toBe(140);
    expect(component.isTocOverlappingChat()).toBe(true);

    tocAsideEl.click();
    expect(mockFacade.isTocOpen()).toBe(true);

    viewportHost.click();
    expect(mockFacade.isTocOpen()).toBe(false);
  });

  it('renders ChatScaffoldPromptComponent when pendingScaffold is active, forwards rich ScaffoldDecisionPayload, and renders background container readiness switchover banner', async () => {
    mockFacade.pendingScaffold.set({
      reasoning: 'Initialize Go module',
      spec: {
        spaceId: 'golang',
        sourceRoot: 'main',
        thinkState: 'golang',
        hasToolchain: true,
        recommendedRuntime: 'container',
        recommendedLocalVerify: 'safe',
        scaffoldDirectories: ['src'],
        configTargetPath: '/space/chats/configs/golang.yaml',
        configExistsOnDisk: false,
        configYaml: '',
        defaultConfigYaml: '',
        container: {
          supported: true,
          state: 'needs_provision',
          ready: true,
          image: 'thinkspace/golang-plugin:latest',
          supportsChallenge: true,
          requirements: [],
          activeCommands: ['go build ./...', 'go test ./...'],
        },
        localProfiles: [],
      },
    });

    fixture.detectChanges();
    await fixture.whenStable();

    const promptEl = fixture.nativeElement.querySelector('llm-chat-scaffold-prompt') as HTMLElement;
    expect(promptEl).toBeTruthy();
    expect(promptEl.textContent).toContain('thinkspace/golang-plugin:latest');

    const buttons = Array.from(promptEl.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('Approve'))?.click();
    expect(mockConnection.submitScaffoldDecision).toHaveBeenCalledWith({
      approved: true,
      selectedRuntime: 'container',
    });

    buttons.find((b) => b.textContent?.includes('Configure'))?.click();
    expect(mockWorkspaceState.loadScaffoldSpec).toHaveBeenCalledWith('golang', undefined, 'main');

    mockFacade.pendingScaffold.set(null);
    mockWorkspaceState.isPreparingContainer.set(true);
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain(
      'Preparing containerized workbench in the background'
    );

    mockWorkspaceState.isPreparingContainer.set(false);
    mockWorkspaceState.containerReadiness.set({
      spaceId: 'golang',
      thinkState: 'typescript',
      ready: true,
      state: 'ready',
      endpoint: '127.0.0.1:50051',
      message: 'Workbench container is ready.',
      requirements: [],
    });
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('127.0.0.1:50051');
    const switchBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button') as NodeListOf<HTMLButtonElement>
    ).find((b) => b.textContent?.includes('Switch to Container'));
    expect(switchBtn).toBeTruthy();
    switchBtn?.click();
    expect(mockWorkspaceState.activatePreparedContainer).toHaveBeenCalledTimes(1);

    const dismissBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button') as NodeListOf<HTMLButtonElement>
    ).find((b) => b.textContent?.includes('Dismiss'));
    dismissBtn?.click();
    fixture.detectChanges();
    expect(mockWorkspaceState.dismissContainerReadiness).toHaveBeenCalledTimes(1);
  });

  it('renders ChatFlowRecoveryPromptComponent when pendingFlowRecovery is active and forwards submitFlowRecoveryDecision', async () => {
    mockFacade.pendingFlowRecovery.set({
      prompt: 'Automatic retry failed: 429 RESOURCE_EXHAUSTED',
      failedPackages: [
        {
          id: 'agent-1',
          title: 'agent-1',
          instruction: 'Create Ur-Nammu',
          dependsOn: [],
          targetFiles: ['sumerian/ur-3/code-of-ur-nammu.md'],
          agentCount: 1,
          requireGate: false,
          status: 'failed',
          failureTrace: '429 RESOURCE_EXHAUSTED',
          attempt: 2,
        },
      ],
    });

    fixture.detectChanges();
    await fixture.whenStable();

    const promptEl = fixture.nativeElement.querySelector(
      'llm-chat-flow-recovery-prompt'
    ) as HTMLElement;
    expect(promptEl).toBeTruthy();
    expect(promptEl.textContent).toContain('429 RESOURCE_EXHAUSTED');

    const buttons = Array.from(promptEl.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('Retry Flow Tasks'))?.click();
    expect(mockConnection.submitFlowRecoveryDecision).toHaveBeenCalledWith({
      action: 'retry',
      targetPackageIds: ['agent-1'],
    });
  });

  it('binds --llm-font-scale on the feed wrapper and wires the settings menu to facade font actions', () => {
    const rootDiv = fixture.nativeElement.firstElementChild as HTMLElement;
    expect(rootDiv.style.getPropertyValue('--llm-font-scale')).toBe('1');

    mockFacade.fontScale.set(120);
    fixture.detectChanges();
    expect(rootDiv.style.getPropertyValue('--llm-font-scale')).toBe('1.2');

    const settingsBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Timeline display settings"]'
    ) as HTMLButtonElement;
    settingsBtn.click();
    fixture.detectChanges();

    const increaseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Increase chat font size"]'
    ) as HTMLButtonElement;
    increaseBtn.click();
    expect(mockFacade.increaseFontScale).toHaveBeenCalled();
  });

  it('continues anchoring the latest prompt turn as model response content grows, until user scrolls', async () => {
    const vp = component.viewport();
    if (!vp) {
      throw new Error('Expected the viewport to be initialized');
    }
    const scrollToTopSpy = vi.spyOn(vp, 'scrollElementToTop');

    mockFacade.visibleFeed.set([
      ...mockFacade.visibleFeed(),
      {
        id: 'turn-2',
        leader: {
          id: 'prompt-2',
          type: 'prompt',
          content: 'Explain streaming',
          timestamp: Temporal.Now.instant(),
          tombstoned: false,
        } as ChatItem,
        blocks: [],
        tags: [],
      },
    ]);
    fixture.detectChanges();
    await fixture.whenStable();

    component.onContentGrowth();
    expect(scrollToTopSpy).toHaveBeenCalledWith(expect.any(HTMLElement), 'instant');

    scrollToTopSpy.mockClear();
    component.onUserScrolled();
    component.onContentGrowth();
    expect(scrollToTopSpy).not.toHaveBeenCalled();
  });

  it('does not render shell-scoped context or flow inspector modals inside the linear feed', async () => {
    mockFacade.pendingContextReview.set({
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.MANAGER,
      managerSystemPrompt: 'System rules',
      longTermMemory: [],
      recentHistory: ['[user] hello'],
      fileContexts: [],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    mockFacade.inspectedFlow.set({
      id: 'flow-ev-1',
      type: 'flow_execution',
      flowId: 'flow-1',
      taskId: 'chat-1',
      task: 'Task',
      status: 'COMPLETED',
      error: '',
      content: 'Done',
      agents: [],
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
    });

    fixture.detectChanges();
    await fixture.whenStable();

    expect(fixture.nativeElement.querySelector('llm-context-inspector')).toBeNull();
    expect(fixture.nativeElement.querySelector('llm-flow-inspector')).toBeNull();
  });

  it('displays simple back-to-bottom arrow when in manual scroll state and upgrades to New Messages pill when tail changes', async () => {
    const viewport = component.viewport();
    if (viewport) viewport.scrollState.set('auto');
    fixture.detectChanges();

    if (viewport) viewport.scrollState.set('manual');
    fixture.detectChanges();
    await fixture.whenStable();

    expect(component.hasNewMessages()).toBe(false);
    let button = fixture.nativeElement.querySelector('button.absolute.bottom-6') as HTMLButtonElement;
    expect(button.textContent?.trim()).toBe('↓');

    mockFacade.visibleFeed.set([
      {
        id: 'turn-1',
        leader: {
          id: '1',
          type: 'prompt',
          content: 'test',
          timestamp: Temporal.Now.instant(),
          tombstoned: false,
        } as ChatItem,
        blocks: [
          {
            id: '2',
            type: 'model',
            content: 'new message',
            timestamp: Temporal.Now.instant(),
            tombstoned: false,
          } as ChatItem,
        ],
        tags: [],
      },
    ]);
    fixture.detectChanges();
    await fixture.whenStable();

    expect(component.hasNewMessages()).toBe(true);
    button = fixture.nativeElement.querySelector('button.absolute.bottom-6') as HTMLButtonElement;
    expect(button.textContent?.trim()).toContain('New Messages');
  });

  it('renders skeleton on empty feed and live hydration status banner during connecting/hydrating phases, and routes thinkstate_transition pill clicks to loadScaffoldSpec', () => {
    mockFacade.visibleFeed.set([]);
    mockConnection.sessionPhase.set('connecting');
    mockConnection.hydrationStatusMessage.set('');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-skeleton-block')).toBeTruthy();
    expect(fixture.nativeElement.textContent).toContain('Connecting to ThinkSpace...');

    mockConnection.sessionPhase.set('hydrating');
    mockConnection.hydrationStatusMessage.set('Hydrating chat history from ledger...');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-skeleton-block')).toBeTruthy();
    expect(fixture.nativeElement.textContent).toContain('Hydrating chat history from ledger...');

    mockConnection.sessionPhase.set('ready');
    mockConnection.hydrationStatusMessage.set('');
    mockFacade.visibleFeed.set([
      {
        id: 'turn-ts',
        leader: {
          id: 'p-1',
          type: 'prompt',
          content: 'Create a ring buffer in TypeScript',
          timestamp: Temporal.Now.instant(),
          tombstoned: false,
        } as ChatItem,
        blocks: [
          {
            id: 'pill-1',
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
          } as ChatItem,
        ],
        tags: [],
      },
    ]);
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-skeleton-block')).toBeNull();
    const pillEl = fixture.nativeElement.querySelector(
      'llm-thinkstate-transition-block button'
    ) as HTMLButtonElement;
    expect(pillEl).toBeTruthy();
    pillEl.click();

    expect(mockWorkspaceState.loadScaffoldSpec).toHaveBeenCalledWith(
      'typescript',
      undefined,
      'main'
    );
  });

  it('renders candidate roster picker, phase gate prompt, and Epic Final Resolution card when active', async () => {
    mockFacade.pendingReview.set({
      branch: 'candidate/cand-synth',
      prompt: 'Synthesis failed tests. Pick a surviving candidate.',
      candidates: [
        {
          candidateId: 'cand-synth',
          branchRef: 'candidate/cand-synth',
          agentId: 'synthesis',
          passed: false,
          isSynthesis: true,
          verificationTrace: 'test failed',
          files: [],
        },
        {
          candidateId: 'cand-w1',
          branchRef: 'candidate/cand-w1',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [],
        },
      ],
    });
    fixture.detectChanges();
    await fixture.whenStable();

    const promptEl = fixture.nativeElement.querySelector('llm-chat-review-prompt') as HTMLElement;
    Array.from(promptEl.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('Merge Selected'))
      ?.click();
    expect(mockConnection.submitReview).toHaveBeenCalledWith({
      selectedBranch: 'candidate/cand-w1',
      accepted: true,
      reason: '',
    });

    mockFacade.pendingPhaseGate.set({
      phaseIndex: 1,
      totalPackages: 3,
      completedPackages: 1,
      completedPackageIds: ['wp-1'],
      nextPackageIds: ['wp-2'],
      prompt: 'Phase 1 merged and verified.',
      autoContinueAt: null,
      remainingSeconds: 180,
      paused: true,
    });
    fixture.detectChanges();
    await fixture.whenStable();

    const gateEl = fixture.nativeElement.querySelector('llm-chat-phase-gate-prompt') as HTMLElement;
    Array.from(gateEl.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('Continue Now'))
      ?.click();
    expect(mockConnection.submitPhaseGateDecision).toHaveBeenCalledWith({
      action: PhaseGateAction.CONTINUE,
    });

    mockFacade.pendingEpicFinalResolution.set({
      epicFlowId: 'epic-99',
      goal: 'Modularize session layer',
      branchName: 'candidate/epic-99-final',
      completedPackages: 4,
      totalPackages: 4,
      summary: 'All 4 packages verified.',
      canChallenge: true,
    });
    fixture.detectChanges();
    await fixture.whenStable();

    Array.from(fixture.nativeElement.querySelectorAll('button') as NodeListOf<HTMLButtonElement>)
      .find((b) => b.textContent?.includes('Adversarial Audit'))
      ?.click();
    expect(mockConnection.submitEpicFinalResolution).toHaveBeenCalledWith('adversarial_audit');
  });

  it('shows full-turn skeletons only when the feed is empty, uses a compact pagination pill when turns already exist, and renders visual filter empty state', () => {
    mockFacade.isLoadingHistory.set(true);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('llm-skeleton-block')).toBeNull();
    expect(fixture.nativeElement.textContent).toContain('Loading earlier turns');

    mockFacade.visibleFeed.set([]);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('llm-skeleton-block')).toBeTruthy();

    mockFacade.isLoadingHistory.set(false);
    mockFacade.activeTagFilters.set(new Set(['nonexistent']));
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain(
      'No context matches the active visual filters'
    );
  });

  it('renders ChatWelcomeGuideComponent in full mode on an empty first chat, collapses on close, and persists dontShowAgain', () => {
    mockWorkspaceState.activeSpaceId.set('early-med');
    mockWorkspaceState.spaces.set([
      { id: 'early-med', name: 'Early Mediterranean', isConfigured: true },
    ]);
    mockWorkspaceState.chats.set([
      { id: 'c-1', name: 'thoughts', createdAt: '2026-12-26T10:00:00Z' },
    ]);
    mockWorkspaceState.activeChatId.set('c-1');
    mockWorkspaceState.activeThinkState.set('concept');
    mockWorkspaceState.activeChatSourceRoot.set('main');
    mockFacade.visibleFeed.set([]);
    fixture.detectChanges();

    const guideEl = fixture.nativeElement.querySelector('llm-chat-welcome-guide') as HTMLElement;
    expect(guideEl).toBeTruthy();
    expect(guideEl.textContent).toContain('Welcome to Early Mediterranean');
    expect(guideEl.textContent).toContain('Flows, Operation Graphs & Decision Gates');

    const closeBtn = guideEl.querySelector('button[aria-label="Close guide"]') as HTMLButtonElement;
    closeBtn.click();
    fixture.detectChanges();

    expect(guideEl.querySelector('button[aria-label="Close guide"]')).toBeNull();

    const collapsedToggleBtn = guideEl.querySelector('button') as HTMLButtonElement;
    expect(collapsedToggleBtn).toBeTruthy();
    collapsedToggleBtn.click();
    fixture.detectChanges();

    const hideBtn = Array.from(guideEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes("Don't show automatically on new ThinkSpaces")
    ) as HTMLButtonElement;
    hideBtn.click();
    fixture.detectChanges();

    expect(mockFacade.uiSettings.setShowNewSpaceGuide).toHaveBeenCalledWith(false);
  });
});