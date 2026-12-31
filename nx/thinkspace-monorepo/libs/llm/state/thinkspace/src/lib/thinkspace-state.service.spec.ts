import { TestBed } from '@angular/core/testing';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatMeta, DEFAULT_SPACE_SETTINGS } from '@org/llm-domain-thinkspace';
import { ThinkspaceApiService } from '@org/llm-data-access-thinkspace';
import { ThinkspaceStateService } from './thinkspace-state.service';

const flushAsync = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));

describe('ThinkspaceStateService', () => {
  let service: ThinkspaceStateService;
  let apiMock: {
    getAppConfig: ReturnType<typeof vi.fn>;
    getSpaces: ReturnType<typeof vi.fn>;
    createSpace: ReturnType<typeof vi.fn>;
    getChats: ReturnType<typeof vi.fn>;
    createChat: ReturnType<typeof vi.fn>;
    getSpaceSettings: ReturnType<typeof vi.fn>;
    updateSpaceSettings: ReturnType<typeof vi.fn>;
    getSpaceModels: ReturnType<typeof vi.fn>;
    getStrategies: ReturnType<typeof vi.fn>;
    applyStrategy: ReturnType<typeof vi.fn>;
    getShortcuts: ReturnType<typeof vi.fn>;
    getScaffoldSpec: ReturnType<typeof vi.fn>;
    saveScaffoldConfig: ReturnType<typeof vi.fn>;
    checkContainerReadiness: ReturnType<typeof vi.fn>;
  };

  beforeEach(() => {
    apiMock = {
      getAppConfig: vi.fn().mockResolvedValue({
        supportedThinkStates: ['concept', 'golang', 'typescript'],
      }),
      getSpaces: vi.fn().mockResolvedValue([
        { id: 'golang', name: 'Go Developer', isConfigured: true },
        { id: 'python', name: 'Python Developer', isConfigured: false },
      ]),
      createSpace: vi.fn().mockImplementation(async (input) => ({
        id: 'early-med',
        name: input.name,
        isConfigured: Boolean(input.thinkState),
      })),
      getChats: vi.fn().mockResolvedValue([
        { id: 'chat-1', name: 'Test Chat', createdAt: '2026-09-07T00:00:00Z', sourceRoot: 'main' },
        { id: 'chat-2', name: 'Second Chat', createdAt: '2026-09-08T00:00:00Z', sourceRoot: 'ng-ui' },
      ]),
      createChat: vi.fn().mockImplementation(async (_spaceId, input) => ({
        id: 'new-chat-1',
        name: typeof input === 'string' ? input || 'New Conversation' : input.name || 'New Conversation',
        createdAt: '2026-12-18T10:00:00Z',
        sourceRoot: typeof input === 'string' ? 'main' : input.sourceRoot || 'main',
        activeThinkState: typeof input === 'string' ? undefined : input.activeThinkState,
      })),
      getSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
      updateSpaceSettings: vi.fn().mockImplementation(async (_spaceId, settings) => settings),
      getSpaceModels: vi.fn().mockImplementation(async (spaceId: string) => ({
        defaultRouter: spaceId === 'python' ? 'deterministic' : 'off',
        availableModels: [
          {
            id: 'chat',
            family: 'gemini',
            name: 'gemini-4-neon',
            description: 'Balanced conversational reasoning',
          },
          {
            id: 'deep',
            family: 'gemini',
            name: 'gemini-4-carbon',
            description: 'Deep architectural synthesis',
          },
          {
            id: 'fast',
            family: 'gemini',
            name: 'gemini-4-helium',
            description: 'Fast generation',
          },
        ],
      })),
      getStrategies: vi.fn().mockResolvedValue({
        spaceStrategy: {
          taggingProfile: 'cohesive',
          digestProfile: 'continuous',
          cadence: 'on_action',
          autoStampEpoch: true,
          fastDepth: 2,
        },
        effectiveStrategy: {
          taggingProfile: 'cohesive',
          digestProfile: 'continuous',
          cadence: 'on_action',
          autoStampEpoch: true,
          fastDepth: 2,
        },
        presets: [
          {
            id: 'episodic_salon',
            label: 'Episodic Salon & Reviews',
            description: 'Clean work/subject epochs.',
            taggingProfile: 'episodic',
            digestProfile: 'episodic',
            cadence: 'on_turn',
            autoStampEpoch: false,
            fastDepth: 1,
          },
        ],
      }),
      applyStrategy: vi.fn().mockResolvedValue({
        scope: 'chat',
        presetId: 'episodic_salon',
        taggingProfile: 'episodic',
        digestProfile: 'episodic',
        pinnedTags: ['film'],
        writtenFiles: ['movies/chats/noir/configs/graph.yaml'],
        summary: 'Configured strategy: Episodic Salon & Reviews',
        tailored: false,
      }),
      getShortcuts: vi.fn().mockResolvedValue({
        sourceRoot: 'main',
        thinkState: 'golang',
        hasChatRole: true,
        supportsChallenge: true,
        shortcuts: [
          {
            id: 'review_tests',
            label: 'Review Tests',
            role: 'manager',
            flow: 'guided_epic',
            prompt: 'Audit and expand unit tests.',
          },
        ],
      }),
      getScaffoldSpec: vi.fn().mockResolvedValue({
        spaceId: 'golang',
        sourceRoot: 'main',
        thinkState: 'typescript',
        hasToolchain: true,
        recommendedRuntime: 'container',
        recommendedLocalVerify: 'safe',
        scaffoldDirectories: ['src', 'docs'],
        configTargetPath: '/root/golang/chats/configs/typescript.yaml',
        configExistsOnDisk: false,
        configYaml: 'typescript:\n  version: 3\n',
        defaultConfigYaml: 'typescript:\n  version: 3\n',
        container: {
          supported: true,
          state: 'needs_provision',
          ready: true,
          image: 'thinkspace/typescript-plugin:latest',
          supportsChallenge: true,
          requirements: [],
          activeCommands: ['npx tsc --noEmit', 'npx vitest run'],
        },
        localProfiles: [
          {
            level: 'safe',
            ready: true,
            supportsChallenge: false,
            requirements: [],
            activeCommands: ['npx tsc --noEmit'],
            skippedCommands: ['npx vitest run'],
          },
        ],
      }),
      saveScaffoldConfig: vi.fn().mockImplementation(async (spaceId, thinkState, req) => ({
        spaceId,
        sourceRoot: req.sourceRoot ?? 'main',
        thinkState,
        hasToolchain: true,
        recommendedRuntime: 'container',
        currentRootRuntime: req.selectedRuntime ?? 'container',
        recommendedLocalVerify: 'safe',
        currentLocalVerify: req.localVerify,
        scaffoldDirectories: ['src', 'docs'],
        configTargetPath: `/root/${spaceId}/chats/configs/${thinkState}.yaml`,
        configExistsOnDisk: true,
        configYaml: req.configYaml || 'typescript:\n  version: 3\n',
        defaultConfigYaml: 'typescript:\n  version: 3\n',
        container: {
          supported: true,
          state: 'ready',
          ready: true,
          image: 'thinkspace/typescript-plugin:latest',
          supportsChallenge: true,
          requirements: [],
          activeCommands: ['npx tsc --noEmit', 'npx vitest run'],
        },
        localProfiles: [],
      })),
      checkContainerReadiness: vi.fn().mockResolvedValue({
        spaceId: 'golang',
        sourceRoot: 'ng-ui',
        thinkState: 'typescript',
        ready: true,
        state: 'ready',
        endpoint: '127.0.0.1:50051',
        message: 'Workbench container is ready.',
        requirements: [],
      }),
    };

    TestBed.configureTestingModule({
      providers: [
        ThinkspaceStateService,
        { provide: ThinkspaceApiService, useValue: apiMock },
      ],
    });

    service = TestBed.inject(ThinkspaceStateService);
  });

  it('loads appConfig + spaces + space models on instantiation, updates models when switching spaces, and supports createSpace + configured createChat', async () => {
    await flushAsync();
    expect(service.supportedThinkStates()).toEqual(['concept', 'golang', 'typescript']);
    expect(service.spaces().length).toBe(2);
    expect(service.activeSpaceId()).toBe('golang');
    expect(service.activeChatId()).toBe('chat-1');
    expect(service.activeChatSourceRoot()).toBe('main');
    expect(service.availableModels().map((m) => m.id)).toEqual(['chat', 'deep', 'fast']);
    expect(service.defaultRouter()).toBe('off');

    await service.loadChats('python', 'chat-2');
    await flushAsync();
    expect(service.activeSpaceId()).toBe('python');
    expect(service.activeChatId()).toBe('chat-2');
    expect(service.activeChatSourceRoot()).toBe('ng-ui');
    expect(service.defaultRouter()).toBe('deterministic');

    const created = await service.createSpace(
      { name: 'Early Mediterranean', thinkState: 'concept' },
      { createInitialChat: true }
    );
    await flushAsync();
    expect(created?.space.id).toBe('early-med');
    expect(created?.initialChat?.id).toBe('new-chat-1');
    expect(service.activeSpaceId()).toBe('early-med');
    expect(service.activeChatId()).toBe('new-chat-1');
    expect(apiMock.getSpaceModels).toHaveBeenCalledWith('early-med');
  });

  it('ignores stale out-of-order loadChats responses when switching spaces rapidly', async () => {
    await flushAsync();

    let resolveSlow!: (chats: ChatMeta[]) => void;
    apiMock.getChats.mockImplementation((spaceId: string) => {
      if (spaceId === 'space-slow') {
        return new Promise<ChatMeta[]>((res) => {
          resolveSlow = res;
        });
      }
      return Promise.resolve([
        { id: 'fast-chat', name: 'Fast Chat', createdAt: '2026-09-07T00:00:00Z' },
      ]);
    });

    const pSlow = service.loadChats('space-slow');
    const pFast = service.loadChats('space-fast');
    await pFast;

    resolveSlow([{ id: 'slow-chat', name: 'Slow Chat', createdAt: '2026-09-07T00:00:00Z' }]);
    await pSlow;

    expect(service.activeSpaceId()).toBe('space-fast');
    expect(service.activeChatId()).toBe('fast-chat');
    expect(service.chats().map((c) => c.id)).toEqual(['fast-chat']);
  });

  it('updates SpaceSettings, builds fallback slash commands (including /tag), loads & applies 3-speed graph strategies, and prepares + activates a root-scoped background container', async () => {
    await flushAsync();

    await service.updateSpaceSettings({
      ...DEFAULT_SPACE_SETTINGS,
      allowAgenticEpic: true,
      guidedAutoContinueSeconds: 120,
    });
    expect(service.spaceSettings().guidedAutoContinueSeconds).toBe(120);

    await service.loadShortcuts({ thinkState: 'golang' });
    expect(service.commands().map((c) => c.slash)).toEqual([
      '/tag',
      '/guided',
      '/epic',
      '/architect',
      '/chat',
      '/review-tests',
    ]);

    const stratCat = await service.loadStrategies();
    expect(stratCat?.presets[0].id).toBe('episodic_salon');
    expect(service.strategiesCatalog()?.effectiveStrategy.taggingProfile).toBe('cohesive');

    const applied = await service.applyStrategy({
      scope: 'chat',
      presetId: 'episodic_salon',
      pinnedTags: ['film'],
    });
    expect(applied?.taggingProfile).toBe('episodic');
    expect(apiMock.applyStrategy).toHaveBeenCalledWith('golang', {
      chatId: 'chat-1',
      scope: 'chat',
      presetId: 'episodic_salon',
      pinnedTags: ['film'],
    });

    const readiness = await service.prepareContainerInBackground('typescript', undefined, 'ng-ui');
    expect(readiness?.ready).toBe(true);
    expect(service.containerReadiness()?.endpoint).toBe('127.0.0.1:50051');
    expect(service.isPreparingContainer()).toBe(false);

    const switched = await service.activatePreparedContainer();
    expect(apiMock.saveScaffoldConfig).toHaveBeenCalledWith('golang', 'typescript', {
      sourceRoot: 'ng-ui',
      selectedRuntime: 'container',
    });
    expect(switched?.currentRootRuntime).toBe('container');
    expect(service.containerReadiness()).toBeNull();
  });

  it('populates modePresets from shortcuts catalog and tracks sticky composer mode & context strategy', async () => {
    await flushAsync();

    apiMock.getShortcuts.mockResolvedValueOnce({
      sourceRoot: 'main',
      thinkState: 'golang',
      hasChatRole: true,
      shortcuts: [],
      modePresets: [
        { id: 'auto', label: 'Auto', defaultStrategy: 'medium' },
        {
          id: 'chat',
          label: 'Chat',
          role: 'chat',
          model: 'gemini-4-neon',
          thinking: 'low',
          defaultStrategy: 'medium',
        },
        {
          id: 'architect',
          label: 'Architect',
          role: 'manager',
          model: 'gemini-4-carbon',
          thinking: 'high',
          defaultStrategy: 'long',
        },
      ],
    });

    await service.loadShortcuts({ thinkState: 'golang' });
    expect(service.modePresets()).toHaveLength(3);
    expect(service.selectedModePresetId()).toBe('auto');
    expect(service.effectiveContextStrategy()).toBe('medium');

    service.setModePreset('architect');
    expect(service.activeModePreset().role).toBe('manager');
    expect(service.effectiveContextStrategy()).toBe('long');

    service.setContextStrategy('short');
    expect(service.selectedContextStrategy()).toBe('short');
    expect(service.effectiveContextStrategy()).toBe('short');
  });

  it('tracks isLoadingSpaces / isLoadingChats / isResolvingCatalog and clears stale activeChatId immediately when switching spaces', async () => {
    await flushAsync();
    expect(service.isLoadingSpaces()).toBe(false);
    expect(service.isLoadingChats()).toBe(false);
    expect(service.isResolvingCatalog()).toBe(false);
    expect(service.activeSpaceId()).toBe('golang');
    expect(service.activeChatId()).toBe('chat-1');

    let resolveNextChats!: (chats: ChatMeta[]) => void;
    apiMock.getChats.mockImplementationOnce(
      () =>
        new Promise<ChatMeta[]>((res) => {
          resolveNextChats = res;
        })
    );

    const switchPromise = service.loadChats('python');
    expect(service.activeSpaceId()).toBe('python');
    expect(service.activeChatId()).toBeNull();
    expect(service.chats()).toEqual([]);
    expect(service.isLoadingChats()).toBe(true);
    expect(service.isResolvingCatalog()).toBe(true);

    resolveNextChats([
      { id: 'py-chat-1', name: 'Python Chat', createdAt: '2026-12-18T10:00:00Z' },
    ]);
    await switchPromise;

    expect(service.isLoadingChats()).toBe(false);
    expect(service.isResolvingCatalog()).toBe(false);
    expect(service.activeChatId()).toBe('py-chat-1');
  });
});