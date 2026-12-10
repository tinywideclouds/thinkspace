import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { DEFAULT_SPACE_SETTINGS, ThinkspaceStateService } from './thinkspace-state.service';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';

describe('ThinkspaceStateService', () => {
  let service: ThinkspaceStateService;
  let httpTestingController: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        ThinkspaceStateService,
        provideHttpClient(),
        provideHttpClientTesting(),
      ],
    });

    service = TestBed.inject(ThinkspaceStateService);
    httpTestingController = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpTestingController.verify();
  });

  it('loads spaces and automatically selects the first one on instantiation', async () => {
    const spacesRequest = httpTestingController.expectOne('/api/spaces');
    expect(spacesRequest.request.method).toBe('GET');
    spacesRequest.flush({
      spaces: [
        { id: 'golang', name: 'Go Developer', isConfigured: true },
        { id: 'python', name: 'Python Developer', isConfigured: false },
      ],
    });

    await Promise.resolve();

    const chatsRequest = httpTestingController.expectOne('/api/spaces/golang/chats');
    expect(chatsRequest.request.method).toBe('GET');
    chatsRequest.flush({
      chats: [{ id: 'chat-1', name: 'Test Chat', createdAt: '2026-09-07T00:00:00Z' }],
    });

    await Promise.resolve();

    expect(service.spaces().length).toBe(2);
    expect(service.activeSpaceId()).toBe('golang');
    expect(service.chats().length).toBe(1);
    expect(service.activeChatId()).toBe('chat-1');
  });

  it('ignores stale out-of-order loadChats responses when switching spaces rapidly', async () => {
    httpTestingController.expectOne('/api/spaces').flush({ spaces: [] });
    await Promise.resolve();

    const pSlow = service.loadChats('space-slow');
    const pFast = service.loadChats('space-fast');

    const reqSlow = httpTestingController.expectOne('/api/spaces/space-slow/chats');
    const reqFast = httpTestingController.expectOne('/api/spaces/space-fast/chats');

    reqFast.flush({
      chats: [{ id: 'fast-chat', name: 'Fast Chat', createdAt: '2026-09-07T00:00:00Z' }],
    });
    await pFast;

    reqSlow.flush({
      chats: [{ id: 'slow-chat', name: 'Slow Chat', createdAt: '2026-09-07T00:00:00Z' }],
    });
    await pSlow;

    expect(service.activeSpaceId()).toBe('space-fast');
    expect(service.activeChatId()).toBe('fast-chat');
    expect(service.chats().map((c) => c.id)).toEqual(['fast-chat']);
  });

  it('clears active chat if space has no chats', async () => {
    httpTestingController.expectOne('/api/spaces').flush({ spaces: [] });
    await Promise.resolve();

    const loadPromise = service.loadChats('empty-space');
    httpTestingController.expectOne('/api/spaces/empty-space/chats').flush({ chats: [] });
    await loadPromise;

    expect(service.chats().length).toBe(0);
    expect(service.activeChatId()).toBeNull();
  });

  it('creates a chat and sets it as active', async () => {
    httpTestingController.expectOne('/api/spaces').flush({ spaces: [] });
    await Promise.resolve();

    service.activeSpaceId.set('golang');
    service.chats.set([{ id: 'chat-1', name: 'Old Chat', createdAt: '2026-09-06T00:00:00Z' }]);

    const createPromise = service.createChat('New Discussion');

    const request = httpTestingController.expectOne('/api/spaces/golang/chats');
    expect(request.request.method).toBe('POST');
    expect(request.request.body).toEqual({ name: 'New Discussion' });

    request.flush({ id: 'chat-2', name: 'New Discussion', createdAt: '2026-09-07T00:00:00Z' });
    await createPromise;

    const currentChats = service.chats();
    expect(currentChats.length).toBe(2);
    expect(currentChats[0].id).toBe('chat-2');
    expect(service.activeChatId()).toBe('chat-2');
  });

  it('loads and updates SpaceSettings via protojson and hydrates both server commands and fallback slash commands', async () => {
    httpTestingController.expectOne('/api/spaces').flush({ spaces: [] });
    await Promise.resolve();

    service.activeSpaceId.set('golang');
    service.activeChatId.set('chat-1');

    const loadSettingsPromise = service.loadSpaceSettings();
    const getReq = httpTestingController.expectOne('/api/spaces/golang/settings');
    expect(getReq.request.method).toBe('GET');
    getReq.flush({
      reviewPolicy: { active: true, minTokens: 200, includePersona: false },
      workerReviewPolicy: { active: true, minTokens: 200, includePersona: false },
      allowGuidedEpic: true,
      allowAgenticEpic: false,
      guidedAutoContinueSeconds: 300,
      challengeTrigger: 'on_demand',
      challengeRetention: 'keep_on_fix',
    });
    const loadedSettings = await loadSettingsPromise;
    expect(loadedSettings.allowGuidedEpic).toBe(true);
    expect(loadedSettings.challengeTrigger).toBe('on_demand');
    expect(loadedSettings.challengeRetention).toBe('keep_on_fix');

    const updatePromise = service.updateSpaceSettings({
      ...DEFAULT_SPACE_SETTINGS,
      allowAgenticEpic: true,
      guidedAutoContinueSeconds: 120,
      challengeTrigger: 'auto_before_review',
      challengeRetention: 'ephemeral',
    });
    const putReq = httpTestingController.expectOne('/api/spaces/golang/settings');
    expect(putReq.request.method).toBe('PUT');
    putReq.flush(putReq.request.body);
    await updatePromise;
    expect(service.spaceSettings().guidedAutoContinueSeconds).toBe(120);

    const shortcutsPromise = service.loadShortcuts();
    const scReq = httpTestingController.expectOne(
      (r) => r.url === '/api/spaces/golang/shortcuts' && r.params.get('chat_id') === 'chat-1'
    );
    scReq.flush({
      thinkState: 'golang',
      hasChatRole: true,
      supportsChallenge: true,
      defaultChallengeTrigger: 'on_demand',
      defaultChallengeRetention: 'keep_on_fix',
      shortcuts: [
        {
          id: 'review_tests',
          label: 'Review Tests',
          role: 'manager',
          flow: 'guided_epic',
          prompt: 'Audit and expand unit tests.',
        },
      ],
      commands: [
        {
          id: 'flow:guided_epic',
          slash: '/guided',
          label: 'Guided Epic',
          description: 'Timeline-paced DAG',
          kind: 'mode',
          flow: 'guided_epic',
        },
      ],
    });
    await shortcutsPromise;
    expect(service.commands().map((c) => c.slash)).toEqual(['/guided']);

    const fallbackPromise = service.loadShortcuts({ thinkState: 'golang' });
    const fbReq = httpTestingController.expectOne(
      (r) =>
        r.url === '/api/spaces/golang/shortcuts' && r.params.get('think_state') === 'golang'
    );
    fbReq.flush({
      thinkState: 'golang',
      hasChatRole: true,
      shortcuts: [
        {
          id: 'review_tests',
          label: 'Review Tests',
          role: 'manager',
          flow: 'guided_epic',
          prompt: 'Audit and expand unit tests.',
        },
      ],
    });
    await fallbackPromise;
    expect(service.commands().map((c) => c.slash)).toEqual([
      '/guided',
      '/epic',
      '/architect',
      '/chat',
      '/review-tests',
    ]);
  });
});