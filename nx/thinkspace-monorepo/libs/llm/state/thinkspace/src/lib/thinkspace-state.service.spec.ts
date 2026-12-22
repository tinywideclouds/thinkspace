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

  it('loads appConfig + spaces on instantiation, computes activeChatSourceRoot, and supports createSpace + configured createChat', async () => {
    await flushAsync();
    expect(service.supportedThinkStates()).toEqual(['concept', 'golang', 'typescript']);
    expect(service.spaces().length).toBe(2);
    expect(service.activeSpaceId()).toBe('golang');
    expect(service.activeChatId()).toBe('chat-1');
    expect(service.activeChatSourceRoot()).toBe('main');

    await service.loadChats('python', 'chat-2');
    expect(service.activeSpaceId()).toBe('python');
    expect(service.activeChatId()).toBe('chat-2');
    expect(service.activeChatSourceRoot()).toBe('ng-ui');

    const created = await service.createSpace(
      { name: 'Early Mediterranean', thinkState: 'concept' },
      { createInitialChat: true }
    );
    expect(created?.space.id).toBe('early-med');
    expect(created?.initialChat?.id).toBe('new-chat-1');
    expect(service.activeSpaceId()).toBe('early-med');
    expect(service.activeChatId()).toBe('new-chat-1');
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

  it('updates SpaceSettings, builds fallback slash commands, and prepares + activates a root-scoped background container', async () => {
    await flushAsync();

    await service.updateSpaceSettings({
      ...DEFAULT_SPACE_SETTINGS,
      allowAgenticEpic: true,
      guidedAutoContinueSeconds: 120,
    });
    expect(service.spaceSettings().guidedAutoContinueSeconds).toBe(120);

    await service.loadShortcuts({ thinkState: 'golang' });
    expect(service.commands().map((c) => c.slash)).toEqual([
      '/guided',
      '/epic',
      '/architect',
      '/chat',
      '/review-tests',
    ]);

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
});