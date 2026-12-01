import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal, WritableSignal } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import {
  CandidateReviewRequest,
  ContextStage,
  DelegationStrategy,
  FlowStagePlanConfig,
  PreviewContext,
} from '@org/llm-core-facade';
import { FlowGraphManagerComponent } from './flow-graph-manager.component';
import {
  CachedCandidateDiff,
  CachedFilePreview,
  ChatConnectionService,
  ChatItem,
  CognitiveStore,
  DEFAULT_SPACE_SETTINGS,
  FlowStore,
  GraphStore,
  ThinkspaceStateService,
  WorkbenchFilePreview,
  WorkbenchService,
} from '@org/llm-state-chat';

type ChatItemMap = Map<string, ChatItem>;
type ProjectionMap = Map<string, string[]>;

describe('FlowGraphManagerComponent', () => {
  let component: FlowGraphManagerComponent;
  let fixture: ComponentFixture<FlowGraphManagerComponent>;
  let nodesSignal: WritableSignal<ChatItemMap>;
  let projectionsSignal: WritableSignal<ProjectionMap>;
  let pendingContextReviewSignal: WritableSignal<PreviewContext | null>;
  let pendingStrategySignal: WritableSignal<boolean>;
  let pendingStrategyCanChallengeSignal: WritableSignal<boolean>;
  let pendingReviewSignal: WritableSignal<CandidateReviewRequest | null>;
  let pendingTransitionSignal: WritableSignal<{
    targetThinkState: string;
    reasoning: string;
  } | null>;
  let inspectedParentGraphIdSignal: WritableSignal<string | null>;
  let activeFlowStagePlanSignal: WritableSignal<FlowStagePlanConfig | null>;
  let materializeDiffSpy: Mock;
  let inspectFileSpy: Mock;
  let selectStrategySpy: Mock;
  let submitReviewSpy: Mock;
  let submitContextApprovalSpy: Mock;
  let submitTransitionSpy: Mock;
  let returnToParentGraphSpy: Mock;
  let cachedPreviews: Map<string, WorkbenchFilePreview>;

  beforeEach(async () => {
    vi.stubGlobal('Temporal', {
      Now: { instant: () => ({ toString: () => '2026-10-23T12:00:00Z' }) },
      Instant: { from: (value: string) => ({ toString: () => value }) },
    });

    nodesSignal = signal(new Map<string, ChatItem>());
    projectionsSignal = signal(new Map<string, string[]>());
    pendingContextReviewSignal = signal<PreviewContext | null>(null);
    pendingStrategySignal = signal<boolean>(false);
    pendingStrategyCanChallengeSignal = signal<boolean>(false);
    pendingReviewSignal = signal<CandidateReviewRequest | null>(null);
    pendingTransitionSignal = signal<{ targetThinkState: string; reasoning: string } | null>(null);
    inspectedParentGraphIdSignal = signal<string | null>(null);
    activeFlowStagePlanSignal = signal<FlowStagePlanConfig | null>(null);
    cachedPreviews = new Map<string, WorkbenchFilePreview>();

    materializeDiffSpy = vi.fn().mockResolvedValue([]);
    inspectFileSpy = vi.fn().mockImplementation(async (path: string, ref: string) => {
      const preview: WorkbenchFilePreview = {
        path,
        ref,
        content: `package auth\n// ${path} @ ${ref}\n`,
        sizeBytes: 32,
        truncated: false,
        isBinary: false,
        language: 'go',
      };
      cachedPreviews.set(`${ref}:${path}`, preview);
      return preview;
    });
    selectStrategySpy = vi.fn();
    submitReviewSpy = vi.fn();
    submitContextApprovalSpy = vi.fn();
    submitTransitionSpy = vi.fn();
    returnToParentGraphSpy = vi.fn();

    await TestBed.configureTestingModule({
      imports: [FlowGraphManagerComponent],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        {
          provide: GraphStore,
          useValue: {
            nodes: nodesSignal,
            projections: projectionsSignal,
            getProjectionItems: (coordinate: {
              spaceId: string;
              chatId: string;
              projectionId: string;
            }) => {
              const ids =
                projectionsSignal().get(
                  `${coordinate.spaceId}:${coordinate.chatId}:${coordinate.projectionId}`
                ) || [];
              return ids
                .map((id) => nodesSignal().get(id))
                .filter((item): item is ChatItem => Boolean(item));
            },
          },
        },
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('golang'),
            activeChatId: signal('chat-1'),
            supportsChallenge: signal(true),
            defaultChallengeTrigger: signal('on_demand'),
            defaultChallengeRetention: signal('keep_on_fix'),
            spaceSettings: signal(DEFAULT_SPACE_SETTINGS),
          },
        },
        {
          provide: CognitiveStore,
          useValue: {
            pendingContextReview: pendingContextReviewSignal,
            pendingStrategy: pendingStrategySignal,
            pendingStrategyCanChallenge: pendingStrategyCanChallengeSignal,
            pendingReview: pendingReviewSignal,
            pendingTransition: pendingTransitionSignal,
            activeFlowStagePlan: activeFlowStagePlanSignal,
            setFlowStagePlan: vi.fn((plan: FlowStagePlanConfig | null) =>
              activeFlowStagePlanSignal.set(plan)
            ),
          },
        },
        {
          provide: FlowStore,
          useValue: {
            inspectedParentGraphId: inspectedParentGraphIdSignal,
            returnToParentGraph: returnToParentGraphSpy,
          },
        },
        {
          provide: ChatConnectionService,
          useValue: {
            loadSubGraph: vi.fn(),
            selectStrategy: selectStrategySpy,
            submitReview: submitReviewSpy,
            submitContextApproval: submitContextApprovalSpy,
            submitTransitionDecision: submitTransitionSpy,
          },
        },
        {
          provide: WorkbenchService,
          useValue: {
            baseRef: signal('main'),
            selectFile: vi.fn().mockResolvedValue(''),
            materializeCandidateDiff: materializeDiffSpy,
            inspectFile: inspectFileSpy,
            getCachedCandidateDiff: vi.fn(() => null),
            getCachedFilePreview: vi.fn((path: string, ref: string) =>
              cachedPreviews.get(`${ref}:${path}`) ?? null
            ),
            materializedDiffs: signal(new Map<string, CachedCandidateDiff>()),
            materializedFiles: signal(new Map<string, CachedFilePreview>()),
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowGraphManagerComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('flowId', 'flow-1');
    fixture.detectChanges();
  });

  it('opens with the left sidebar activated on Flow Overview, switches to NodeInspector on node click, and returns to Overview via semantic toolbar', async () => {
    expect(component.isOverviewActive()).toBe(true);
    expect(fixture.nativeElement.querySelector('llm-flow-overview-panel')).toBeTruthy();
    expect(fixture.nativeElement.querySelector('llm-node-inspector')).toBeNull();

    const outcomeNode: ChatItem = {
      id: 'outcome-node-1',
      type: 'candidate_resolution',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Candidate verified (2 files changed)',
      candidateId: 'cand-1',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      baseRef: 'main',
      targetRef: 'candidate/cand-1',
      reason: 'ok',
      files: [
        { path: 'src/auth.go', status: 'added', additions: 10, deletions: 0 },
        { path: 'src/server.go', status: 'modified', additions: 2, deletions: 1 },
      ],
    };

    nodesSignal.set(new Map([[outcomeNode.id, outcomeNode]]));
    projectionsSignal.set(new Map([['golang:chat-1:flow-1', [outcomeNode.id]]]));

    component.onNodeSelected(outcomeNode);
    fixture.detectChanges();
    await fixture.whenStable();

    expect(component.isOverviewActive()).toBe(false);
    expect(fixture.nativeElement.querySelector('llm-node-inspector')).toBeTruthy();
    expect(materializeDiffSpy).toHaveBeenCalledWith('cand-1', 'main');

    await component.onInspectFile({
      path: 'src/server.go',
      status: 'modified',
      additions: 2,
      deletions: 1,
      ref: 'candidate/cand-1',
      baseRef: 'main',
      candidateId: 'cand-1',
    });
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('llm-file-viewer')).toBeTruthy();
    expect(inspectFileSpy).toHaveBeenCalledWith('src/server.go', 'candidate/cand-1', 'main');
    expect(inspectFileSpy).toHaveBeenCalledWith('src/server.go', 'candidate/cand-1~1', 'main');
    expect(component.openedBaselineContent()).toContain('candidate/cand-1~1');

    component.closeFileViewer();
    component.selectOverview(false);
    fixture.detectChanges();

    expect(component.isOverviewActive()).toBe(true);
    expect(fixture.nativeElement.querySelector('llm-flow-overview-panel')).toBeTruthy();
  });

  it('activates Flow Blueprint mode, forwards edited branchInstructions & stagePlanConfig on launch, and supports Back to Epic navigation', () => {
    const flowCard: ChatItem = {
      id: 'flow-card-1',
      type: 'flow_execution',
      flowId: 'flow-1',
      taskId: 'chat-1',
      task: 'Explore caching strategies',
      status: 'RUNNING',
      error: '',
      content: 'Awaiting blueprint review...',
      agents: [],
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
    };
    nodesSignal.set(new Map([[flowCard.id, flowCard]]));

    pendingContextReviewSignal.set({
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Worker rules',
      longTermMemory: ['Digest'],
      recentHistory: ['[agent-1] LRU cache', '[agent-2] LFU cache'],
      fileContexts: [
        { path: 'src/cache.go', level: 'injected', tokenCount: 140 },
        { path: 'src/legacy.go', level: 'injected', tokenCount: 60 },
      ],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    TestBed.flushEffects();
    fixture.detectChanges();

    expect(component.isBlueprintReviewActive()).toBe(true);
    expect(component.isOverviewActive()).toBe(true);
    expect(fixture.nativeElement.textContent).toContain('Flow Blueprint');

    const nextPlan: FlowStagePlanConfig = {
      ...component.stagePlanConfig(),
      retainedFilePaths: ['src/cache.go'],
      fanInPreset: 'refine',
      autoAccept: true,
      branchInstructions: {
        ...component.stagePlanConfig().branchInstructions,
        'agent-1': 'Thread-safe sharded LRU cache',
      },
    };
    component.onStagePlanConfigChange(nextPlan);
    fixture.detectChanges();
    expect(component.isPlanModified()).toBe(true);
    expect(activeFlowStagePlanSignal()).toEqual(nextPlan);

    component.submitBlueprintLaunch(true);
    expect(submitContextApprovalSpy).toHaveBeenCalledWith(
      true,
      ['src/cache.go'],
      [0, 1],
      { 'agent-1': 'Thread-safe sharded LRU cache' },
      nextPlan
    );

    pendingContextReviewSignal.set(null);
    pendingStrategySignal.set(true);
    TestBed.flushEffects();

    expect(selectStrategySpy).toHaveBeenCalledWith(
      expect.objectContaining({
        strategy: DelegationStrategy.REFINE,
        autoAccept: true,
      })
    );

    // Drill-down parent navigation back to Epic
    inspectedParentGraphIdSignal.set('epic-parent-1');
    fixture.detectChanges();

    const returnEmitSpy = vi.spyOn(component.returnToParent, 'emit');
    const backBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((btn: any) => btn.textContent?.includes('Back to Epic')) as HTMLButtonElement;
    expect(backBtn).toBeTruthy();
    backBtn.click();

    expect(returnToParentGraphSpy).toHaveBeenCalledTimes(1);
    expect(returnEmitSpy).toHaveBeenCalledTimes(1);
  });

  it('auto-pans to the deepest newly added node even when cross-boundary parent appears later in array', () => {
    component.followBehavior.set('pan');
    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-1',
          x: 0,
          y: 196,
          isPlanned: false,
          data: {
            id: 'n-1',
            type: 'prompt',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
            tombstoned: false,
            content: 'Task',
          },
        },
        {
          id: 'mgr-root',
          x: 0,
          y: 0,
          isPlanned: false,
          data: {
            id: 'mgr-root',
            type: 'model',
            timestamp: Temporal.Instant.from('2026-10-23T11:59:00Z'),
            tombstoned: false,
            content: 'Root manager plan',
          },
        },
      ],
      edges: [],
    });

    const canvas = component.graphView()?.canvasRef();
    if (!canvas) {
      throw new Error('Expected graphView canvasRef to be initialized');
    }
    const initialPanY = canvas.panY();

    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-1',
          x: 0,
          y: 196,
          isPlanned: false,
          data: {
            id: 'n-1',
            type: 'prompt',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
            tombstoned: false,
            content: 'Task',
          },
        },
        {
          id: 'n-2',
          x: 330,
          y: 392,
          isPlanned: false,
          data: {
            id: 'n-2',
            type: 'candidate_resolution',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:01Z'),
            tombstoned: false,
            content: 'Candidate verified',
            candidateId: 'cand-1',
            accepted: false,
            passed: true,
            verificationStatus: 'verified',
            resolutionStatus: 'pending',
            reason: 'ok',
          },
        },
        {
          id: 'mgr-root',
          x: 165,
          y: 0,
          isPlanned: false,
          data: {
            id: 'mgr-root',
            type: 'model',
            timestamp: Temporal.Instant.from('2026-10-23T11:59:00Z'),
            tombstoned: false,
            content: 'Root manager plan',
          },
        },
      ],
      edges: [],
    });

    expect(canvas.panY()).toBeLessThan(initialPanY);

    component.followBehavior.set('zoom-to-show');
    TestBed.flushEffects();
    expect(canvas.zoom()).toBeLessThanOrEqual(1);

    component.onUserViewportMoved();
    expect(component.followMode()).toBe('manual');

    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-3',
          x: 330,
          y: 588,
          isPlanned: false,
          data: {
            id: 'n-3',
            type: 'system',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:02Z'),
            tombstoned: false,
            content: 'Joined',
          },
        },
      ],
      edges: [],
    });
    expect(component.hasUnseenNewNodes()).toBe(true);
    expect(component.unseenCount()).toBe(1);

    component.jumpToLatestNodes();
    expect(component.followMode()).toBe('auto');
    expect(component.hasUnseenNewNodes()).toBe(false);
  });

  it('auto-selects action-required gate nodes in Auto follow mode and submits choices directly from the inspector', async () => {
    const strategyGateNode: ChatItem = {
      id: 'gate-strategy-1',
      type: 'system',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:05Z'),
      tombstoned: false,
      content: 'Awaiting delegation strategy selection...',
    };

    nodesSignal.set(new Map([[strategyGateNode.id, strategyGateNode]]));
    projectionsSignal.set(new Map([['golang:chat-1:flow-1', [strategyGateNode.id]]]));
    component.onLayoutChanged({
      nodes: [{ id: strategyGateNode.id, x: 0, y: 200, isPlanned: false, data: strategyGateNode }],
      edges: [],
    });

    pendingStrategySignal.set(true);
    TestBed.flushEffects();
    fixture.detectChanges();
    await fixture.whenStable();

    expect(component.selectedNodeId()).toBe('gate-strategy-1');
    expect(component.sidebarFocus()).toBe('node');
    expect(component.actionRequiredNodeIds().has('gate-strategy-1')).toBe(true);

    const inspectorEl = fixture.nativeElement.querySelector('llm-node-inspector') as HTMLElement;
    expect(inspectorEl).toBeTruthy();

    const refineBtn = Array.from(inspectorEl.querySelectorAll('button')).find((button) =>
      button.textContent?.includes('Auto-Refine')
    );
    if (!refineBtn) {
      throw new Error('Expected Auto-Refine button in inspector gate panel');
    }
    refineBtn.click();

    expect(selectStrategySpy).toHaveBeenCalledWith({
      strategy: DelegationStrategy.REFINE,
      autoAccept: false,
    });

    pendingStrategySignal.set(false);
    pendingReviewSignal.set({
      branch: 'candidate/cand-1',
      prompt: 'Choose winner',
      candidates: [
        {
          candidateId: 'cand-1',
          branchRef: 'candidate/cand-1',
          agentId: 'agent-1',
          passed: true,
          isSynthesis: false,
          verificationTrace: '',
          files: [],
        },
      ],
    });
    fixture.detectChanges();

    const mergeBtn = Array.from(inspectorEl.querySelectorAll('button')).find((button) =>
      button.textContent?.includes('Merge Selected')
    );
    if (!mergeBtn) {
      throw new Error('Expected Merge Selected button in inspector gate panel');
    }
    mergeBtn.click();

    expect(submitReviewSpy).toHaveBeenCalledWith({
      selectedBranch: 'candidate/cand-1',
      accepted: true,
      reason: '',
    });
  });
});