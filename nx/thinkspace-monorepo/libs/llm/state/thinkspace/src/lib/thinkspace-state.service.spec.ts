import { TestBed } from '@angular/core/testing';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatMeta, DEFAULT_SPACE_SETTINGS } from '@org/llm-domain-thinkspace';
import { ThinkspaceApiService } from '@org/llm-data-access-thinkspace';
import { ThinkspaceStateService } from './thinkspace-state.service';

const flushAsync = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));

describe('ThinkspaceStateService', () => {
  let service: ThinkspaceStateService;
  let apiMock: {
    getSpaces: ReturnType<typeof vi.fn>;
    getChats: ReturnType<typeof vi.fn>;
    createChat: ReturnType<typeof vi.fn>;
    getSpaceSettings: ReturnType<typeof vi.fn>;
    updateSpaceSettings: ReturnType<typeof vi.fn>;
    getShortcuts: ReturnType<typeof vi.fn>;
    getScaffoldPreview: ReturnType<typeof vi.fn>;
    saveScaffoldConfig: ReturnType<typeof vi.fn>;
    checkContainerReadiness: ReturnType<typeof vi.fn>;
  };

  beforeEach(() => {
    apiMock = {
      getSpaces: vi.fn().mockResolvedValue([
        { id: 'golang', name: 'Go Developer', isConfigured: true },
        { id: 'python', name: 'Python Developer', isConfigured: false },
      ]),
      getChats: vi.fn().mockResolvedValue([
        { id: 'chat-1', name: 'Test Chat', createdAt: '2026-09-07T00:00:00Z' },
        { id: 'chat-2', name: 'Second Chat', createdAt: '2026-09-08T00:00:00Z' },
      ]),
      createChat: vi.fn(),
      getSpaceSettings: vi.fn().mockResolvedValue(DEFAULT_SPACE_SETTINGS),
      updateSpaceSettings: vi.fn().mockImplementation(async (_spaceId, settings) => settings),
      getShortcuts: vi.fn().mockResolvedValue({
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
      getScaffoldPreview: vi.fn().mockResolvedValue({
        spaceId: 'golang',
        thinkState: 'typescript',
        defaultRuntime: 'container',
        localSafeMode: true,
        scaffoldDirectories: ['src', 'docs'],
        configTargetPath: '/root/golang/chats/configs/typescript.yaml',
        configExistsOnDisk: false,
        configYaml: 'typescript:\n  version: 2\n',
        defaultConfigYaml: 'typescript:\n  version: 2\n',
        verifyCommands: ['npx tsc --noEmit', 'npx vitest run'],
        localSafeVerifyCommands: ['npx tsc --noEmit'],
        skippedInLocalSafeCommands: ['npx vitest run'],
        dockerAvailable: true,
      }),
      saveScaffoldConfig: vi.fn().mockImplementation(async (spaceId, thinkState, req) => ({
        spaceId,
        thinkState,
        defaultRuntime: 'container',
        spaceRuntime: req.selectedRuntime ?? 'container',
        localSafeMode: Boolean(req.localSafeMode),
        scaffoldDirectories: ['src', 'docs'],
        configTargetPath: `/root/${spaceId}/chats/configs/${thinkState}.yaml`,
        configExistsOnDisk: true,
        configYaml: req.configYaml || 'typescript:\n  version: 2\n',
        defaultConfigYaml: 'typescript:\n  version: 2\n',
        verifyCommands: ['npx tsc --noEmit', 'npx vitest run'],
        localSafeVerifyCommands: ['npx tsc --noEmit'],
        skippedInLocalSafeCommands: ['npx vitest run'],
        dockerAvailable: true,
      })),
      checkContainerReadiness: vi.fn().mockResolvedValue({
        spaceId: 'golang',
        thinkState: 'typescript',
        ready: true,
        endpoint: '127.0.0.1:50051',
        message: 'Workbench container is ready.',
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

  it('loads spaces and automatically selects the first one on instantiation, while honoring explicit loadChats(spaceId, preferredChatId)', async () => {
    await flushAsync();
    expect(service.spaces().length).toBe(2);
    expect(service.activeSpaceId()).toBe('golang');
    expect(service.activeChatId()).toBe('chat-1');

    await service.loadChats('python', 'chat-2');
    expect(service.activeSpaceId()).toBe('python');
    expect(service.activeChatId()).toBe('chat-2');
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

  it('updates SpaceSettings, builds fallback slash commands, and prepares + activates a background container', async () => {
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

    const readiness = await service.prepareContainerInBackground('typescript');
    expect(readiness?.ready).toBe(true);
    expect(service.containerReadiness()?.endpoint).toBe('127.0.0.1:50051');
    expect(service.isPreparingContainer()).toBe(false);

    const switched = await service.activatePreparedContainer();
    expect(apiMock.saveScaffoldConfig).toHaveBeenCalledWith('golang', 'typescript', {
      selectedRuntime: 'container',
      localSafeMode: false,
    });
    expect(switched?.spaceRuntime).toBe('container');
    expect(service.containerReadiness()).toBeNull();
  });
});