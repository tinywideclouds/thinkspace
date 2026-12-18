import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';
import { DEFAULT_SPACE_SETTINGS } from '@org/llm-domain-thinkspace';
import { ThinkspaceApiService } from './thinkspace-api.service';

describe('ThinkspaceApiService', () => {
  let service: ThinkspaceApiService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [ThinkspaceApiService, provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(ThinkspaceApiService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('decodes app config, spaces, createSpace, chats (simple and configured), settings, shortcuts, and root-scoped scaffold preview/readiness', async () => {
    const cfgPromise = service.getAppConfig();
    httpMock.expectOne('/api/config').flush({
      supportedThinkStates: ['concept', 'golang', 'typescript'],
    });
    expect((await cfgPromise).supportedThinkStates).toEqual([
      'concept',
      'golang',
      'typescript',
    ]);

    const spacesPromise = service.getSpaces();
    httpMock.expectOne('/api/spaces').flush({
      spaces: [{ id: 'golang', name: 'Go', isConfigured: true }],
    });
    expect(await spacesPromise).toEqual([{ id: 'golang', name: 'Go', isConfigured: true }]);

    const createSpacePromise = service.createSpace({
      name: '  Bronze Age Trade  ',
      thinkState: 'concept',
    });
    const postSpaceReq = httpMock.expectOne('/api/spaces');
    expect(postSpaceReq.request.method).toBe('POST');
    expect(postSpaceReq.request.body).toEqual({
      name: 'Bronze Age Trade',
      thinkState: 'concept',
    });
    postSpaceReq.flush({
      id: 'bronze-age-trade',
      name: 'Bronze Age Trade',
      isConfigured: true,
    });
    expect((await createSpacePromise).id).toBe('bronze-age-trade');

    const createPromise = service.createChat('golang', '  New Thread  ');
    const postReq = httpMock.expectOne('/api/spaces/golang/chats');
    expect(postReq.request.body).toEqual({ name: 'New Thread' });
    postReq.flush({
      id: 'c-1',
      name: 'New Thread',
      createdAt: '2026-12-11T10:00:00Z',
      sourceRoot: 'main',
    });
    expect((await createPromise).id).toBe('c-1');

    const createConfiguredPromise = service.createChat('golang', {
      name: 'Angular Frontend',
      sourceRoot: 'ng-ui',
      activeThinkState: 'typescript',
      focusPrompt: 'Use standalone components.',
    });
    const postConfiguredReq = httpMock.expectOne('/api/spaces/golang/chats');
    expect(postConfiguredReq.request.body).toEqual({
      name: 'Angular Frontend',
      sourceRoot: 'ng-ui',
      activeThinkState: 'typescript',
      focusPrompt: 'Use standalone components.',
    });
    postConfiguredReq.flush({
      id: 'angular-frontend',
      name: 'Angular Frontend',
      createdAt: '2026-12-18T10:00:00Z',
      sourceRoot: 'ng-ui',
      activeThinkState: 'typescript',
    });
    expect((await createConfiguredPromise).sourceRoot).toBe('ng-ui');

    const updatePromise = service.updateSpaceSettings('golang', {
      ...DEFAULT_SPACE_SETTINGS,
      guidedAutoContinueSeconds: 180,
    });
    const putReq = httpMock.expectOne('/api/spaces/golang/settings');
    putReq.flush(putReq.request.body);
    expect((await updatePromise).guidedAutoContinueSeconds).toBe(180);

    const previewPromise = service.getScaffoldPreview('ts-space', 'typescript', 'ng-ui');
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/ts-space/scaffold/typescript' &&
          r.params.get('root') === 'ng-ui'
      )
      .flush({
        spaceId: 'ts-space',
        sourceRoot: 'ng-ui',
        thinkState: 'typescript',
        defaultRuntime: 'RUNTIME_KIND_CONTAINER',
        localSafeMode: true,
        skippedInLocalSafeCommands: ['npx vitest run'],
      });
    const preview = await previewPromise;
    expect(preview.sourceRoot).toBe('ng-ui');
    expect(preview.defaultRuntime).toBe('container');
    expect(preview.skippedInLocalSafeCommands).toEqual(['npx vitest run']);

    const readinessPromise = service.checkContainerReadiness(
      'ts-space',
      'typescript',
      'ng-ui'
    );
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/ts-space/scaffold/typescript/readiness' &&
          r.params.get('root') === 'ng-ui'
      )
      .flush({
        spaceId: 'ts-space',
        sourceRoot: 'ng-ui',
        thinkState: 'typescript',
        ready: true,
        endpoint: '127.0.0.1:50051',
        message: 'Workbench container is ready.',
      });
    expect((await readinessPromise).ready).toBe(true);
  });
});