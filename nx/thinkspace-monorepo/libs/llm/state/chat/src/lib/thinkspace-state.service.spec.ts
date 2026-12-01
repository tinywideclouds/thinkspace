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

  it('should load spaces and automatically select the first one on instantiation', async () => {
    const spacesRequest = httpTestingController.expectOne('/api/spaces');
    expect(spacesRequest.request.method).toBe('GET');
    spacesRequest.flush([
      { id: 'golang', name: 'Go Developer', isConfigured: true },
      { id: 'python', name: 'Python Developer', isConfigured: false },
    ]);

    await Promise.resolve();

    const chatsRequest = httpTestingController.expectOne('/api/spaces/golang/chats');
    expect(chatsRequest.request.method).toBe('GET');
    chatsRequest.flush([{ id: 'chat-1', name: 'Test Chat', createdAt: '2026-09-07T00:00:00Z' }]);

    await Promise.resolve();

    expect(service.spaces().length).toBe(2);
    expect(service.activeSpaceId()).toBe('golang');
    expect(service.chats().length).toBe(1);
    expect(service.activeChatId()).toBe('chat-1');
  });

  it('should load chats for a specific space manually', async () => {
    httpTestingController.expectOne('/api/spaces').flush([]);
    await Promise.resolve();

    const loadPromise = service.loadChats('angular');

    const request = httpTestingController.expectOne('/api/spaces/angular/chats');
    expect(request.request.method).toBe('GET');
    request.flush([{ id: 'chat-2', name: 'Angular Chat', createdAt: '2026-09-07T00:00:00Z' }]);

    await loadPromise;

    expect(service.activeSpaceId()).toBe('angular');
    expect(service.chats()[0].id).toBe('chat-2');
    expect(service.activeChatId()).toBe('chat-2');
  });

  it('should clear active chat if space has no chats', async () => {
    httpTestingController.expectOne('/api/spaces').flush([]);
    await Promise.resolve();

    const loadPromise = service.loadChats('empty-space');

    const request = httpTestingController.expectOne('/api/spaces/empty-space/chats');
    request.flush([]);

    await loadPromise;

    expect(service.chats().length).toBe(0);
    expect(service.activeChatId()).toBeNull();
  });

  it('should create a chat and set it as active', async () => {
    httpTestingController.expectOne('/api/spaces').flush([]);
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

  it('should load and update SpaceSettings and hydrate both server commands and fallback slash commands', async () => {
    httpTestingController.expectOne('/api/spaces').flush([]);
    await Promise.resolve();

    service.activeSpaceId.set('golang');
    service.activeChatId.set('chat-1');

    const loadSettingsPromise = service.loadSpaceSettings();
    const getReq = httpTestingController.expectOne('/api/spaces/golang/settings');
    expect(getReq.request.method).toBe('GET');
    getReq.flush({
      review_policy: { active: true, min_tokens: 200, include_persona: false },
      worker_review_policy: { active: true, min_tokens: 200, include_persona: false },
      allow_guided_epic: true,
      allow_agentic_epic: false,
      guided_auto_continue_seconds: 300,
      challenge_trigger: 'on_demand',
      challenge_retention: 'keep_on_fix',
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
    expect(putReq.request.body).toMatchObject({
      allow_guided_epic: true,
      allow_agentic_epic: true,
      guided_auto_continue_seconds: 120,
      challenge_trigger: 'auto_before_review',
      challenge_retention: 'ephemeral',
    });
    putReq.flush(putReq.request.body);
    await updatePromise;
    expect(service.spaceSettings().guidedAutoContinueSeconds).toBe(120);
    expect(service.spaceSettings().challengeTrigger).toBe('auto_before_review');
    expect(service.spaceSettings().challengeRetention).toBe('ephemeral');

    // 1. Server provides explicit unified commands array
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
        {
          id: 'flow:audit_race',
          slash: '/race-audit',
          label: 'Race Audit',
          description: 'Run black-box race pipeline',
          kind: 'mode',
          flow: 'audit_race',
          requireArg: true,
        },
        {
          id: 'shortcut:review_tests',
          slash: '/review-tests',
          label: 'Review Tests',
          description: 'Audit and expand unit tests.',
          kind: 'template',
          role: 'manager',
          flow: 'guided_epic',
          prompt: 'Audit and expand unit tests.',
        },
      ],
    });
    const shortcuts = await shortcutsPromise;
    expect(shortcuts).toHaveLength(1);
    expect(service.commands().map((c) => c.slash)).toEqual([
      '/guided',
      '/race-audit',
      '/review-tests',
    ]);
    expect(service.activeThinkState()).toBe('golang');
    expect(service.hasChatRole()).toBe(true);
    expect(service.supportsChallenge()).toBe(true);
    expect(service.defaultChallengeTrigger()).toBe('on_demand');
    expect(service.defaultChallengeRetention()).toBe('keep_on_fix');

    // 2. Fallback synthesis when commands is omitted in legacy response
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