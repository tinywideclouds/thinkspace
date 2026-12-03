import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { CognitiveStore } from './cognitive.store';
import { DEFAULT_SPACE_SETTINGS, ThinkspaceStateService } from './thinkspace-state.service';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import {
  AttentionFocus,
  DigestMeta,
  FileContextMetaData,
  PreviewContext,
} from '@org/llm-core-facade';

describe('CognitiveStore', () => {
  let store: CognitiveStore;
  let httpTestingController: HttpTestingController;
  let mockThinkspace: {
    activeSpaceId: ReturnType<typeof signal<string | null>>;
    activeChatId: ReturnType<typeof signal<string | null>>;
    supportsChallenge: ReturnType<typeof signal<boolean>>;
    defaultChallengeRetention: ReturnType<
      typeof signal<'ephemeral' | 'keep_on_fix' | 'keep_always' | ''>
    >;
    spaceSettings: ReturnType<typeof signal<typeof DEFAULT_SPACE_SETTINGS>>;
  };

  beforeEach(() => {
    mockThinkspace = {
      activeSpaceId: signal<string | null>('golang'),
      activeChatId: signal<string | null>('chat-1'),
      supportsChallenge: signal<boolean>(true),
      defaultChallengeRetention: signal<'ephemeral' | 'keep_on_fix' | 'keep_always' | ''>(
        'keep_on_fix'
      ),
      spaceSettings: signal(DEFAULT_SPACE_SETTINGS),
    };

    TestBed.configureTestingModule({
      providers: [
        CognitiveStore,
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: ThinkspaceStateService, useValue: mockThinkspace },
      ],
    });
    store = TestBed.inject(CognitiveStore);
    httpTestingController = TestBed.inject(HttpTestingController);

    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockImplementation(() => Promise.resolve()),
      },
    });
  });

  afterEach(() => {
    httpTestingController.verify();
    vi.restoreAllMocks();
  });

  it('should initialize with default empty state', () => {
    expect(store.activeFocus()).toBeNull();
    expect(store.activeDigests()).toEqual({});
    expect(store.digestChapters()).toEqual([]);
    expect(store.activeWorkbench()).toEqual([]);
    expect(store.pendingContextReview()).toBeNull();
    expect(store.pendingStrategy()).toBe(false);
    expect(store.pendingReview()).toBeNull();
    expect(store.pendingReviewBranch()).toBeNull();
    expect(store.pendingScaffold()).toBeNull();
    expect(store.pendingPhaseGate()).toBeNull();
    expect(store.pendingPlanReview()).toBeNull();
    expect(store.pendingEpicFinalResolution()).toBeNull();
    expect(store.activeFlowStagePlan()).toBeNull();
    expect(store.autoApproveContext()).toBe(false);
  });

  it('sorts digestChapters chronologically and unions tags across multiple digests sharing an event window', () => {
    store.activeDigests.set({
      '01a2-fables': {
        id: '01a2-fables',
        title: 'Song of Release Fables',
        summary: 'Parables from Hurrian-Hittite bilingual.',
        isSticky: false,
        tags: ['hittites', 'literature'],
        summarizedEvents: ['ev-10', 'ev-11'],
      },
      '01a2-nesili': {
        id: '01a2-nesili',
        title: 'Nesili & PIE Cognates',
        summary: 'Hrozny 1915 decipherment.',
        isSticky: false,
        tags: ['hittites', 'linguistics'],
        summarizedEvents: ['ev-10', 'ev-11'],
      },
    });

    expect(store.digestChapters().map((d) => d.id)).toEqual(['01a2-fables', '01a2-nesili']);
    expect(store.oldestDigestCursor()).toBe('01a2-fables');
    expect(store.eventInheritedTags().get('ev-10')).toEqual([
      'hittites',
      'literature',
      'linguistics',
    ]);

    expect(store.toggleDigestExpanded('01a2-fables')).toBe(true);
    expect(store.isDigestExpanded('01a2-fables')).toBe(true);
    expect(store.toggleDigestExpanded('01a2-fables')).toBe(false);
    expect(store.isDigestExpanded('01a2-fables')).toBe(false);

    expect(store.toggleDigestUiPin('01a2-fables')).toBe(true);
    expect(store.pinnedDigestUiIds().has('01a2-fables')).toBe(true);

    store.setTurnUiPin(['ev-10'], true);
    expect(store.pinnedTurnUiIds().has('ev-10')).toBe(true);
  });

  it('should update FlowStagePlanConfig and per-branch instructions and clear them on resetTurn()', () => {
    store.updateFlowStagePlan({
      fanInPreset: 'refine',
      autoAccept: true,
      challengePreset: 'auto',
      challengeRetention: 'ephemeral',
      retainedFilePaths: ['src/server.go'],
    });
    store.updateBranchInstruction('agent-1', 'Use RWMutex for read-heavy cache');

    expect(store.activeFlowStagePlan()).toEqual({
      fanInPreset: 'refine',
      autoAccept: true,
      challengePreset: 'auto',
      challengeRetention: 'ephemeral',
      retainedFilePaths: ['src/server.go'],
      branchInstructions: { 'agent-1': 'Use RWMutex for read-heavy cache' },
    });

    store.pendingContextReview.set({ spaceId: 'golang' } as PreviewContext);
    store.pendingStrategy.set(true);
    store.pendingReview.set({
      branch: 'candidate/123',
      prompt: 'Select candidate',
      candidates: [],
    });
    store.pendingScaffold.set({
      targetThinkState: 'golang',
      reasoning: 'Initialize Go module',
      runtime: 'container',
      image: 'thinkspace/golang-plugin:latest',
      scaffoldDirectories: ['src'],
    });
    store.pendingPhaseGate.set({
      phaseIndex: 1,
      totalPackages: 3,
      completedPackages: 1,
      completedPackageIds: ['wp-1'],
      nextPackageIds: ['wp-2'],
      prompt: 'Phase 1 complete.',
      autoContinueAt: null,
      remainingSeconds: 300,
      paused: false,
    });
    store.pendingPlanReview.set({
      prompt: 'Review Epic Plan',
      plan: { goal: 'Refactor', invariants: '', packages: [] },
    });
    store.pendingEpicFinalResolution.set({
      epicFlowId: 'epic-1',
      goal: 'Refactor',
      branchName: 'candidate/epic-1-final',
      completedPackages: 2,
      totalPackages: 2,
      summary: 'Ready',
      canChallenge: true,
    });

    expect(store.pendingReviewBranch()).toBe('candidate/123');

    store.resetTurn();

    expect(store.pendingContextReview()).toBeNull();
    expect(store.pendingStrategy()).toBe(false);
    expect(store.pendingReview()).toBeNull();
    expect(store.pendingReviewBranch()).toBeNull();
    expect(store.pendingScaffold()).toBeNull();
    expect(store.pendingPhaseGate()).toBeNull();
    expect(store.pendingPlanReview()).toBeNull();
    expect(store.pendingEpicFinalResolution()).toBeNull();
    expect(store.activeFlowStagePlan()).toBeNull();
    expect(store.activeTurnAutoChallenged()).toBe(false);
  });

  it('should clear all session state including pins and digest expansions on clearSession()', () => {
    store.activeFocus.set({ primaryFocus: ['auth'] } as AttentionFocus);
    store.activeDigests.set({
      'digest-1': {
        id: 'digest-1',
        summary: 'Summary',
        isSticky: false,
        tags: ['auth'],
        summarizedEvents: ['ev-1'],
      },
    });
    store.toggleDigestExpanded('digest-1');
    store.toggleDigestUiPin('digest-1');
    store.setTurnUiPin(['ev-1'], true);
    store.activeWorkbench.set([{ path: 'src/main.go' } as FileContextMetaData]);
    store.pendingStrategy.set(true);

    store.clearSession();

    expect(store.activeFocus()).toBeNull();
    expect(store.activeDigests()).toEqual({});
    expect(store.expandedDigestIds().size).toBe(0);
    expect(store.pinnedDigestUiIds().size).toBe(0);
    expect(store.pinnedTurnUiIds().size).toBe(0);
    expect(store.activeWorkbench()).toEqual([]);
    expect(store.pendingStrategy()).toBe(false);
  });

  it('should fetch the persisted preview markdown from backend and copy it to clipboard', async () => {
    const clipboardSpy = vi.spyOn(navigator.clipboard, 'writeText');

    const copyPromise = store.copyFullContextPreview('preview-123');

    const req = httpTestingController.expectOne(
      (r) => r.url === '/api/previews/chat-1/preview-123' && r.params.get('space') === 'golang'
    );
    expect(req.request.method).toBe('GET');
    expect(req.request.responseType).toBe('text');
    req.flush('# Full Context Preview\n\nRendered markdown');

    await copyPromise;

    expect(clipboardSpy).toHaveBeenCalledWith('# Full Context Preview\n\nRendered markdown');
  });
});