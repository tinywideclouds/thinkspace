import { TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import {
  AttentionFocus,
  ContextRecipeComparison,
  FileContextMetaData,
  PreviewContext,
} from '@org/llm-domain-chat';
import { DEFAULT_SPACE_SETTINGS } from '@org/llm-domain-thinkspace';
import { ChatApiService } from '@org/llm-data-access-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { CognitiveStore } from './cognitive.store';

describe('CognitiveStore', () => {
  let store: CognitiveStore;
  let mockChatApi: {
    getContextPreviewMarkdown: ReturnType<typeof vi.fn>;
    inspectContextRecipe: ReturnType<typeof vi.fn>;
    listNodeRecipes: ReturnType<typeof vi.fn>;
  };
  let mockThinkspace: {
    activeSpaceId: ReturnType<typeof signal<string | null>>;
    activeChatId: ReturnType<typeof signal<string | null>>;
    supportsChallenge: ReturnType<typeof signal<boolean>>;
    defaultChallengeRetention: ReturnType<
      typeof signal<'ephemeral' | 'keep_on_fix' | 'keep_always' | ''>
    >;
    spaceSettings: ReturnType<typeof signal<typeof DEFAULT_SPACE_SETTINGS>>;
  };

  const makeComparison = (id: string, totalTokens = 320): ContextRecipeComparison => ({
    mode: 'compare',
    recipe: {
      id,
      targetNodeId: 'node-1',
      subGraphName: 'main',
      role: 'manager',
      model: 'gemini-4-carbon',
      thinkState: 'golang',
      iteration: 1,
      createdAt: '2026-10-23T12:00:00Z',
      workbenchHeads: {},
      primaryFocus: [],
      relatedContext: [],
      dormantLenses: [],
      droppedNodeIds: [],
      droppedFilePaths: [],
      tokenSummary: {
        rulesTokens: 50,
        mapbookTokens: 50,
        longTermTokens: 50,
        workingMemTokens: 50,
        catalystTokens: 20,
        workbenchTokens: 100,
        totalTokens,
      },
    },
    asSent: {
      persona: 'Go Architect',
      formattingConstraints: '',
      mapbookLayers: [],
      longTermMemory: [],
      workingMemory: [],
      catalyst: { role: 'user', content: 'Audit' },
      workbench: [],
      activeTags: [],
    },
  });

  beforeEach(() => {
    mockChatApi = {
      getContextPreviewMarkdown: vi
        .fn()
        .mockResolvedValue('# Full Context Preview\n\nRendered markdown'),
      inspectContextRecipe: vi
        .fn()
        .mockImplementation(async (_spaceId: string, _chatId: string, recipeId: string) =>
          makeComparison(recipeId)
        ),
      listNodeRecipes: vi.fn().mockResolvedValue([]),
    };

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
        { provide: ChatApiService, useValue: mockChatApi },
        { provide: ThinkspaceStateService, useValue: mockThinkspace },
      ],
    });
    store = TestBed.inject(CognitiveStore);

    Object.assign(navigator, {
      clipboard: {
        writeText: vi.fn().mockImplementation(() => Promise.resolve()),
      },
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('initializes with default empty state', () => {
    expect(store.activeFocus()).toBeNull();
    expect(store.activeDigests()).toEqual({});
    expect(store.digestChapters()).toEqual([]);
    expect(store.activeWorkbench()).toEqual([]);
    expect(store.materializedRecipes().size).toBe(0);
    expect(store.pendingContextReview()).toBeNull();
    expect(store.pendingStrategy()).toBe(false);
    expect(store.pendingReview()).toBeNull();
    expect(store.pendingReviewBranch()).toBeNull();
    expect(store.pendingScaffold()).toBeNull();
    expect(store.pendingPhaseGate()).toBeNull();
    expect(store.pendingPlanReview()).toBeNull();
    expect(store.pendingEpicFinalResolution()).toBeNull();
    expect(store.pendingModelFallback()).toBeNull();
    expect(store.activeFlowStagePlan()).toBeNull();
    expect(store.autoApproveContext()).toBe(false);
  });

  it('sorts main digestChapters chronologically, excludes aside digests from chapters while retaining inherited tags, and tracks UI expansion and pins', () => {
    store.activeDigests.set({
      '01a2-fables': {
        id: '01a2-fables',
        kind: 'main',
        title: 'Song of Release Fables',
        summary: 'Parables from Hurrian-Hittite bilingual.',
        isSticky: false,
        tags: ['hittites', 'literature'],
        summarizedEvents: ['ev-10', 'ev-11'],
      },
      '01a2-nesili': {
        id: '01a2-nesili',
        kind: 'main',
        title: 'Nesili & PIE Cognates',
        summary: 'Hrozny 1915 decipherment.',
        isSticky: false,
        tags: ['hittites', 'linguistics'],
        summarizedEvents: ['ev-10', 'ev-11'],
      },
    });

    store.upsertDigests([
      {
        id: '01a0-aside',
        kind: 'aside',
        title: 'Aside Nineveh Note',
        summary: 'Modern Mosul.',
        isSticky: false,
        tags: ['geography'],
        summarizedEvents: ['ev-aside-1'],
      },
    ]);

    expect(store.digestChapters().map((d) => d.id)).toEqual(['01a2-fables', '01a2-nesili']);
    expect(store.oldestDigestCursor()).toBe('01a2-fables');
    expect(store.eventInheritedTags().get('ev-10')).toEqual([
      'hittites',
      'literature',
      'linguistics',
    ]);
    expect(store.eventInheritedTags().get('ev-aside-1')).toEqual(['geography']);

    expect(store.toggleDigestExpanded('01a2-fables')).toBe(true);
    expect(store.isDigestExpanded('01a2-fables')).toBe(true);
    expect(store.toggleDigestExpanded('01a2-fables')).toBe(false);
    expect(store.isDigestExpanded('01a2-fables')).toBe(false);

    expect(store.toggleDigestUiPin('01a2-fables')).toBe(true);
    expect(store.pinnedDigestUiIds().has('01a2-fables')).toBe(true);

    store.setTurnUiPin(['ev-10'], true);
    expect(store.pinnedTurnUiIds().has('ev-10')).toBe(true);
    store.setTurnUiPin(['ev-10'], false);
    expect(store.pinnedTurnUiIds().has('ev-10')).toBe(false);
  });

  it('updates FlowStagePlanConfig, per-branch instructions, and all pending gate signals, clearing them on resetTurn()', () => {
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
    store.pendingStrategyCanChallenge.set(true);
    store.pendingReview.set({
      branch: 'candidate/123',
      prompt: 'Select candidate',
      candidates: [],
    });
    store.pendingScaffold.set({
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
    store.pendingModelFallback.set({
      spaceId: 'golang',
      chatId: 'chat-1',
      role: 'manager',
      primaryModel: 'gemini-4-carbon',
      fallbackModel: 'gemini-4-helium',
      reason: '503 overloaded',
    });
    store.activeTurnAutoChallenged.set(true);

    expect(store.pendingReviewBranch()).toBe('candidate/123');

    store.resetTurn();

    expect(store.pendingContextReview()).toBeNull();
    expect(store.pendingStrategy()).toBe(false);
    expect(store.pendingStrategyCanChallenge()).toBe(false);
    expect(store.pendingReview()).toBeNull();
    expect(store.pendingReviewBranch()).toBeNull();
    expect(store.pendingScaffold()).toBeNull();
    expect(store.pendingPhaseGate()).toBeNull();
    expect(store.pendingPlanReview()).toBeNull();
    expect(store.pendingEpicFinalResolution()).toBeNull();
    expect(store.pendingModelFallback()).toBeNull();
    expect(store.activeFlowStagePlan()).toBeNull();
    expect(store.activeTurnAutoChallenged()).toBe(false);
  });

  it('caches inspectContextRecipe with in-flight deduplication, supports forceRefresh and TTL expiry, and clears recipes on clearSession()', async () => {
    let fakeNow = Temporal.Instant.fromEpochMilliseconds(1_764_072_000_000);
    vi.spyOn(Temporal.Now, 'instant').mockImplementation(() => fakeNow);

    let resolveInFlight!: (cmp: ContextRecipeComparison) => void;
    mockChatApi.inspectContextRecipe.mockImplementationOnce(
      () =>
        new Promise<ContextRecipeComparison>((res) => {
          resolveInFlight = res;
        })
    );

    const p1 = store.inspectContextRecipe('rec-1');
    const p2 = store.inspectContextRecipe('rec-1');
    expect(mockChatApi.inspectContextRecipe).toHaveBeenCalledTimes(1);

    resolveInFlight(makeComparison('rec-1', 512));
    const [cmp1, cmp2] = await Promise.all([p1, p2]);
    expect(cmp1).toEqual(cmp2);
    expect(store.getCachedContextRecipe('rec-1')?.recipe.tokenSummary.totalTokens).toBe(512);

    await store.inspectContextRecipe('rec-1');
    expect(mockChatApi.inspectContextRecipe).toHaveBeenCalledTimes(1);

    mockChatApi.inspectContextRecipe.mockResolvedValueOnce(makeComparison('rec-1', 640));
    const refreshed = await store.inspectContextRecipe('rec-1', { forceRefresh: true });
    expect(mockChatApi.inspectContextRecipe).toHaveBeenCalledTimes(2);
    expect(refreshed.recipe.tokenSummary.totalTokens).toBe(640);

    fakeNow = fakeNow.add({ minutes: 11 });
    expect(store.getCachedContextRecipe('rec-1')).toBeNull();

    await store.listNodeRecipes('node-9');
    expect(mockChatApi.listNodeRecipes).toHaveBeenCalledWith('golang', 'chat-1', 'node-9');

    await store.inspectContextRecipe('rec-2');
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
    expect(store.materializedRecipes().size).toBe(0);
    expect(store.pendingStrategy()).toBe(false);
  });

  it('delegates context preview fetch to ChatApiService and copies markdown to clipboard', async () => {
    const clipboardSpy = vi.spyOn(navigator.clipboard, 'writeText');

    const ok = await store.copyFullContextPreview('preview-123');

    expect(ok).toBe(true);
    expect(mockChatApi.getContextPreviewMarkdown).toHaveBeenCalledWith(
      'golang',
      'chat-1',
      'preview-123'
    );
    expect(clipboardSpy).toHaveBeenCalledWith('# Full Context Preview\n\nRendered markdown');
  });
});