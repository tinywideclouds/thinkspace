import { ComponentFixture, TestBed } from '@angular/core/testing';
import { LinearFeedComponent } from './linear-feed.component';
import { DigestChapterView, TimelineFacade, Turn } from '../timeline.facade';
import {
  ChatConnectionService,
  ChatItem,
  FlowState,
  FlowExecutionChatItem,
  PendingScaffoldRequest,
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
import { signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';

interface MockTimelineFacade {
  viewMode: WritableSignal<'linear' | 'cognitive'>;
  isDebugMode: WritableSignal<boolean>;
  isEditMode: WritableSignal<boolean>;
  hoveredTag: WritableSignal<string | null>;
  selectedTag: WritableSignal<string | null>;
  selectedTurnIds: WritableSignal<Set<string>>;
  activeTagFilters: WritableSignal<Set<string>>;
  visibleDigestChapters: WritableSignal<DigestChapterView[]>;
  visibleFeed: WritableSignal<Turn[]>;
  flowStates: WritableSignal<Map<string, FlowState>>;
  isLoadingHistory: WritableSignal<boolean>;
  paginationSettings: WritableSignal<{ size: number; prefetchIndex: number }>;
  uiSettings: {
    tagFilterMode: WritableSignal<'visual' | 'context'>;
    bulkActionBarPosition: WritableSignal<'top' | 'bottom'>;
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
  setHoveredTag: Mock<(tag: string | null) => void>;
  toggleSelectedTag: Mock<(tag: string) => void>;
  toggleTagFilter: Mock<(tag: string) => void>;
  toggleTurnSelection: Mock<(id: string) => void>;
  inspectFlow: Mock<(flowId: string) => void>;
  viewGraph: Mock<(flowId: string) => void>;
  copyFullContextPreview: Mock<(previewId: string) => void>;
  toggleDebugMode: Mock<() => void>;
  toggleEditMode: Mock<() => void>;
}

interface MockConnectionService {
  submitPrompt: Mock<(text: string) => void>;
  loadHistoryPage: Mock<() => void>;
  toggleDigestChapter: Mock<(digestId: string) => Promise<ChatItem[]>>;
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

  beforeEach(async () => {
    mockFacade = {
      viewMode: signal('linear'),
      isDebugMode: signal(false),
      isEditMode: signal(false),
      hoveredTag: signal<string | null>(null),
      selectedTag: signal<string | null>(null),
      selectedTurnIds: signal(new Set<string>()),
      activeTagFilters: signal(new Set<string>()),
      visibleDigestChapters: signal([]),
      visibleFeed: signal([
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
      ]),
      flowStates: signal(new Map()),
      isLoadingHistory: signal(false),
      paginationSettings: signal({ size: 20, prefetchIndex: 4 }),
      uiSettings: {
        tagFilterMode: signal('visual'),
        bulkActionBarPosition: signal('top'),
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
      setHoveredTag: vi.fn(),
      toggleSelectedTag: vi.fn(),
      toggleTagFilter: vi.fn(),
      toggleTurnSelection: vi.fn(),
      inspectFlow: vi.fn(),
      viewGraph: vi.fn(),
      copyFullContextPreview: vi.fn(),
      toggleDebugMode: vi.fn(),
      toggleEditMode: vi.fn(),
    };

    mockConnection = {
      submitPrompt: vi.fn(),
      loadHistoryPage: vi.fn(),
      toggleDigestChapter: vi.fn().mockResolvedValue([]),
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

  it('renders collapsible Digest TOC chapters and triggers lazy turn hydration on toggle', async () => {
    mockFacade.visibleDigestChapters.set([
      {
        digest: {
          id: 'd-hittites',
          summary: 'Explored Hittite tablet archives outside Hattusa.',
          isSticky: false,
          tags: ['hittites', 'archives'],
          summarizedEvents: ['ev-1', 'ev-2'],
        },
        chapterNumber: 1,
        expanded: false,
        loading: false,
        turns: [],
      },
    ]);

    fixture.detectChanges();
    await fixture.whenStable();

    const chapterEl = fixture.nativeElement.querySelector('llm-chat-digest-chapter') as HTMLElement;
    expect(chapterEl).toBeTruthy();
    expect(chapterEl.textContent).toContain('Chapter 1');
    expect(chapterEl.textContent).toContain('Explored Hittite tablet archives');

    const buttons = Array.from(chapterEl.querySelectorAll('button')) as HTMLButtonElement[];
    buttons[0].click();
    expect(mockConnection.toggleDigestChapter).toHaveBeenCalledWith('d-hittites');

    const tagBtn = buttons.find((b) => b.textContent?.includes('#archives'));
    tagBtn?.click();
    expect(mockFacade.toggleTagFilter).toHaveBeenCalledWith('archives');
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
    auditBtn!.click();

    expect(mockConnection.submitEpicFinalResolution).toHaveBeenCalledWith('adversarial_audit');
  });
});