import { ComponentFixture, TestBed } from '@angular/core/testing';
import { LinearFeedComponent } from './linear-feed.component';
import {
  TimelineFacade,
  TocDigestEntry,
  Turn,
  VisibleTimelineBlock,
} from '../timeline.facade';
import {
  ChatConnectionService,
  ChatItem,
  FlowState,
  FlowExecutionChatItem,
  PendingScaffoldRequest,
  TimelineGapItem,
} from '@org/llm-state-chat';
import {
  CandidateReviewRequest,
  PreviewContext,
  ContextStage,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  PhaseGateAction,
  PhaseGateState,
  PlanReviewRequest,
} from '@org/llm-core-facade';
import { computed, signal, Signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';

type StringSet = Set<string>;

interface MockTimelineFacade {
  viewMode: WritableSignal<'linear' | 'cognitive'>;
  isDebugMode: WritableSignal<boolean>;
  isEditMode: WritableSignal<boolean>;
  isFocusMode: WritableSignal<boolean>;
  isTocOpen: WritableSignal<boolean>;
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
  visibleFeed: WritableSignal<Turn[]>;
  visibleEntries: Signal<VisibleTimelineBlock[]>;

  flowStates: WritableSignal<Map<string, FlowState>>;
  isLoadingHistory: WritableSignal<boolean>;
  paginationSettings: WritableSignal<{ size: number; prefetchIndex: number }>;
  uiSettings: {
    tagFilterMode: WritableSignal<'visual' | 'context'>;
    bulkActionBarPosition: WritableSignal<'top' | 'bottom'>;
    tocFollowHud: WritableSignal<boolean>;
  };

  fontScale: WritableSignal<number>;
  minFontScale: number;
  maxFontScale: number;
  increaseFontScale: Mock<() => void>;
  decreaseFontScale: Mock<() => void>;
  resetFontScale: Mock<() => void>;

  pendingContextReview: WritableSignal<PreviewContext | null>;
  pendingStrategy: WritableSignal<boolean>;
  pendingStrategyCanChallenge: WritableSignal<boolean>;
  pendingReview: WritableSignal<CandidateReviewRequest | null>;
  pendingReviewBranch: WritableSignal<string | null>;
  pendingScaffold: WritableSignal<PendingScaffoldRequest | null>;
  pendingPhaseGate: WritableSignal<PhaseGateState | null>;
  pendingPlanReview: WritableSignal<PlanReviewRequest | null>;
  pendingEpicFinalResolution: WritableSignal<EpicFinalResolutionPrompt | null>;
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
  inspectFlow: Mock<(flowId: string) => void>;
  viewGraph: Mock<(flowId: string) => void>;
  copyFullContextPreview: Mock<(previewId: string) => void>;
  toggleDebugMode: Mock<() => void>;
  toggleEditMode: Mock<() => void>;
}

interface MockConnectionService {
  submitPrompt: Mock<(text: string) => void>;
  retryTurn: Mock<(targetEventId: string) => void>;
  loadHistoryPage: Mock<() => void>;
  loadPreviousDigests: Mock<() => Promise<unknown>>;
  jumpToDigest: Mock<(digestId: string) => Promise<boolean>>;
  fillTimelineGap: Mock<(gap: TimelineGapItem) => Promise<void>>;
  tombstoneTurns: Mock<(ids: string[]) => Promise<void>>;
  detachTurns: Mock<(ids: string[]) => Promise<void>>;
  setTurnPin: Mock<(ids: string[], opts: unknown) => Promise<void>>;
  setDigestPin: Mock<(id: string, opts: unknown) => Promise<void>>;
  submitContextApproval: Mock<(approved: boolean, paths?: string[], indices?: number[]) => void>;
  selectStrategy: Mock<(decision: unknown) => void>;
  submitEpicFinalResolution: Mock<(action: EpicFinalAction) => void>;
  submitReview: Mock<
    (decision: { selectedBranch?: string; accepted: boolean; reason: string }) => void
  >;
  submitScaffoldDecision: Mock<(approved: boolean) => void>;
  submitPhaseGateDecision: Mock<(decision: { action: PhaseGateAction; guidance?: string }) => void>;
  setPhaseGatePaused: Mock<(paused: boolean) => void>;
}

describe('LinearFeedComponent', () => {
  let component: LinearFeedComponent;
  let fixture: ComponentFixture<LinearFeedComponent>;
  let mockFacade: MockTimelineFacade;
  let mockConnection: MockConnectionService;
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
        tags: [],
      },
    ]);
    customVisibleEntries = signal<VisibleTimelineBlock[] | null>(null);

    mockFacade = {
      viewMode: signal('linear'),
      isDebugMode: signal(false),
      isEditMode: signal(false),
      isFocusMode: signal(false),
      isTocOpen: signal(false),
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
      visibleFeed: visibleFeedSig,
      visibleEntries: computed(
        () =>
          customVisibleEntries() ??
          visibleFeedSig().map((turn) => ({ kind: 'turn' as const, turn }))
      ),
      flowStates: signal(new Map()),
      isLoadingHistory: signal(false),
      paginationSettings: signal({ size: 20, prefetchIndex: 4 }),
      uiSettings: {
        tagFilterMode: signal('visual'),
        bulkActionBarPosition: signal('top'),
        tocFollowHud: signal(true),
      },

      fontScale: signal(100),
      minFontScale: 80,
      maxFontScale: 150,
      increaseFontScale: vi.fn(),
      decreaseFontScale: vi.fn(),
      resetFontScale: vi.fn(),

      pendingContextReview: signal(null),
      pendingStrategy: signal(false),
      pendingStrategyCanChallenge: signal(false),
      pendingReview: signal(null),
      pendingReviewBranch: signal(null),
      pendingScaffold: signal(null),
      pendingPhaseGate: signal(null),
      pendingPlanReview: signal(null),
      pendingEpicFinalResolution: signal(null),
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
      inspectFlow: vi.fn(),
      viewGraph: vi.fn(),
      copyFullContextPreview: vi.fn(),
      toggleDebugMode: vi.fn(),
      toggleEditMode: vi.fn(),
    };

    mockConnection = {
      submitPrompt: vi.fn(),
      retryTurn: vi.fn(),
      loadHistoryPage: vi.fn(),
      loadPreviousDigests: vi.fn().mockResolvedValue([]),
      jumpToDigest: vi.fn().mockResolvedValue(true),
      fillTimelineGap: vi.fn().mockResolvedValue(undefined),
      tombstoneTurns: vi.fn().mockResolvedValue(undefined),
      detachTurns: vi.fn().mockResolvedValue(undefined),
      setTurnPin: vi.fn().mockResolvedValue(undefined),
      setDigestPin: vi.fn().mockResolvedValue(undefined),
      submitContextApproval: vi.fn(),
      selectStrategy: vi.fn(),
      submitEpicFinalResolution: vi.fn(),
      submitReview: vi.fn(),
      submitScaffoldDecision: vi.fn(),
      submitPhaseGateDecision: vi.fn(),
      setPhaseGatePaused: vi.fn(),
    };

    await TestBed.configureTestingModule({
      imports: [LinearFeedComponent],
      providers: [
        { provide: TimelineFacade, useValue: mockFacade },
        { provide: ChatConnectionService, useValue: mockConnection },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(LinearFeedComponent);
    component = fixture.componentInstance;

    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('should create the component', () => {
    expect(component).toBeTruthy();
  });

  it('mounts Left Slide-Over DigestTocDrawer, triggers jumpToDigest, renders (...) gap blocks, and wires ActionBar pin/detach actions', async () => {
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
    ]);

    fixture.detectChanges();
    await fixture.whenStable();

    const tocEl = fixture.nativeElement.querySelector('llm-digest-toc-drawer') as HTMLElement;
    expect(tocEl.textContent).toContain('Hittite Archives');

    const jumpBtn = Array.from(tocEl.querySelectorAll('button')).find(
      (b) =>
        b.textContent?.includes('Show in timeline') ||
        b.textContent?.includes('Jump to chat turns')
    ) as HTMLButtonElement;
    jumpBtn.click();
    expect(mockConnection.jumpToDigest).toHaveBeenCalledWith('d-hittites');

    const gapEl = fixture.nativeElement.querySelector('llm-timeline-gap-block') as HTMLElement;
    expect(gapEl).toBeTruthy();
    (gapEl.querySelector('button') as HTMLButtonElement).click();
    expect(mockConnection.fillTimelineGap).toHaveBeenCalledWith(
      expect.objectContaining({ beforeEventId: '1', afterEventId: 'ev-2' })
    );

    mockFacade.isEditMode.set(true);
    mockFacade.selectedTurnIds.set(new Set(['turn-1']));
    fixture.detectChanges();

    const actionBarEl = fixture.nativeElement.querySelector('llm-action-bar') as HTMLElement;
    const pinLlmBtn = Array.from(actionBarEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Pin LLM')
    ) as HTMLButtonElement;
    pinLlmBtn.click();
    expect(mockConnection.setTurnPin).toHaveBeenCalledWith(['1'], {
      pinUI: true,
      pinContext: true,
    });

    const detachBtn = Array.from(actionBarEl.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Detach')
    ) as HTMLButtonElement;
    detachBtn.click();
    expect(mockConnection.detachTurns).toHaveBeenCalledWith(['1']);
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

    // Clicking viewport when NOT overlapping keeps TOC open
    const viewportHost = fixture.nativeElement.querySelector('llm-scroll-viewport') as HTMLElement;
    viewportHost.click();
    expect(mockFacade.isTocOpen()).toBe(true);

    // Narrower viewport: 900px container, 760px text, 352px TOC -> 140px nudge, overlapping = true
    component.tocNudgePx.set(0);
    Object.defineProperty(containerEl, 'clientWidth', { value: 900, configurable: true });
    component.recomputeTocGeometry();
    expect(component.tocNudgePx()).toBe(140);
    expect(component.isTocOverlappingChat()).toBe(true);

    // Clicking inside the TOC drawer itself must NOT close the TOC
    tocAsideEl.click();
    expect(mockFacade.isTocOpen()).toBe(true);

    // Clicking on the scroll viewport outside the TOC closes it when overlapping
    viewportHost.click();
    expect(mockFacade.isTocOpen()).toBe(false);
    });

  it('renders ChatScaffoldPromptComponent when pendingScaffold is active and forwards submitScaffoldDecision', async () => {
    mockFacade.pendingScaffold.set({
      targetThinkState: 'golang',
      reasoning: 'Initialize Go module',
      runtime: 'container',
      image: 'thinkspace/golang-plugin:latest',
      scaffoldDirectories: ['src'],
    });

    fixture.detectChanges();
    await fixture.whenStable();

    const promptEl = fixture.nativeElement.querySelector('llm-chat-scaffold-prompt') as HTMLElement;
    expect(promptEl).toBeTruthy();
    expect(promptEl.textContent).toContain('thinkspace/golang-plugin:latest');

    const buttons = Array.from(promptEl.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('Approve'))?.click();
    expect(mockConnection.submitScaffoldDecision).toHaveBeenCalledWith(true);
  });

  it('should bind --llm-font-scale on the feed wrapper and wire the settings menu to facade font actions', () => {
    const rootDiv = fixture.nativeElement.firstElementChild as HTMLElement;
    expect(rootDiv.style.getPropertyValue('--llm-font-scale')).toBe('1');

    mockFacade.fontScale.set(120);
    fixture.detectChanges();
    expect(rootDiv.style.getPropertyValue('--llm-font-scale')).toBe('1.2');

    const settingsBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Timeline display settings"]'
    ) as HTMLButtonElement;
    expect(settingsBtn).toBeTruthy();
    settingsBtn.click();
    fixture.detectChanges();

    const increaseBtn = fixture.nativeElement.querySelector(
      'button[aria-label="Increase chat font size"]'
    ) as HTMLButtonElement;
    increaseBtn.click();
    expect(mockFacade.increaseFontScale).toHaveBeenCalled();
  });

  it('should continue anchoring the latest prompt turn as model response content grows, until user scrolls', async () => {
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

  it('should not render shell-scoped context or flow inspector modals inside the linear feed', async () => {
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

  it('should display simple back-to-bottom arrow when in manual scroll state but no new messages exist', async () => {
    const viewport = component.viewport();
    if (viewport) {
      viewport.scrollState.set('manual');
    }

    fixture.detectChanges();
    await fixture.whenStable();

    expect(component.hasNewMessages()).toBe(false);

    const button = fixture.nativeElement.querySelector('button.absolute.bottom-6');
    expect(button.textContent.trim()).toBe('↓');
    expect(button.className).toContain('bg-white');
  });

  it('should upgrade to New Messages pill if feed tail changes while in manual state', async () => {
    const viewport = component.viewport();

    if (viewport) viewport.scrollState.set('auto');
    fixture.detectChanges();

    if (viewport) viewport.scrollState.set('manual');
    fixture.detectChanges();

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

    const button = fixture.nativeElement.querySelector('button.absolute.bottom-6');
    expect(button.textContent.trim()).toContain('New Messages');
    expect(button.className).toContain('bg-blue-600');
  });

  it('should display the loading skeleton when history is being fetched', () => {
    mockFacade.isLoadingHistory.set(true);
    fixture.detectChanges();

    const skeletonBlock = fixture.nativeElement.querySelector('llm-skeleton-block');
    expect(skeletonBlock).toBeTruthy();
  });

  it('should display the empty state message when visual filters yield no results', () => {
    mockFacade.activeTagFilters.set(new Set(['nonexistent']));
    mockFacade.visibleFeed.set([]);
    fixture.detectChanges();

    const emptyState = fixture.nativeElement.textContent;
    expect(emptyState).toContain('No context matches the active visual filters');
  });

  it('should render candidate roster picker when pendingReview is active and forward submitReview', async () => {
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
    expect(promptEl).toBeTruthy();
    expect(promptEl.textContent).toContain('candidate/cand-w1');

    const buttons = Array.from(promptEl.querySelectorAll('button')) as HTMLButtonElement[];
    const mergeBtn = buttons.find((b) => b.textContent?.includes('Merge Selected'));
    mergeBtn?.click();

    expect(mockConnection.submitReview).toHaveBeenCalledWith({
      selectedBranch: 'candidate/cand-w1',
      accepted: true,
      reason: '',
    });
  });

  it('should render phase gate prompt when pendingPhaseGate is active and forward decisions and pause toggles', async () => {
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
    expect(gateEl).toBeTruthy();
    expect(gateEl.textContent).toContain('Phase 1 Complete');

    const buttons = Array.from(gateEl.querySelectorAll('button')) as HTMLButtonElement[];
    buttons.find((b) => b.textContent?.includes('Continue Now'))?.click();
    expect(mockConnection.submitPhaseGateDecision).toHaveBeenCalledWith({
      action: PhaseGateAction.CONTINUE,
    });

    buttons.find((b) => b.textContent?.includes('Resume Timer'))?.click();
    expect(mockConnection.setPhaseGatePaused).toHaveBeenCalledWith(false);
  });

  it('should render inline Epic Final Resolution card when pendingEpicFinalResolution is active and forward resolution actions', async () => {
    mockFacade.pendingEpicFinalResolution.set({
      epicFlowId: 'epic-99',
      goal: 'Modularize session layer',
      branchName: 'candidate/epic-99-final',
      completedPackages: 4,
      totalPackages: 4,
      summary: 'All 4 packages verified on candidate/epic-99-final.',
      canChallenge: true,
    });

    fixture.detectChanges();
    await fixture.whenStable();

    expect(fixture.nativeElement.textContent).toContain('Epic Ready for Final Resolution');
    expect(fixture.nativeElement.textContent).toContain('candidate/epic-99-final');

    const buttons = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ) as HTMLButtonElement[];
    const auditBtn = buttons.find((b) => b.textContent?.includes('Adversarial Audit'));
    expect(auditBtn).toBeTruthy();
    if (!auditBtn) throw new Error('Expected to find Adversarial Audit button');
    auditBtn.click();

    expect(mockConnection.submitEpicFinalResolution).toHaveBeenCalledWith('adversarial_audit');
  });
});