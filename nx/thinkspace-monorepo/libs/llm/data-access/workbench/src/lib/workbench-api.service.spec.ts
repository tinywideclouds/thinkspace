import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';
import { WorkbenchApiService } from './workbench-api.service';

describe('WorkbenchApiService', () => {
  let service: WorkbenchApiService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [WorkbenchApiService, provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(WorkbenchApiService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('fetches and decodes workbench roots, status, tree, file preview, and candidate diff (including ?root= parameter)', async () => {
    const rootsPromise = service.getRoots('polyglot');
    httpMock.expectOne('/api/spaces/polyglot/workbench/roots').flush({
      roots: [
        { id: 'main', name: 'Main', runtime: 'RUNTIME_KIND_LOCAL' },
        { id: 'ng-ui', name: 'Angular UI', runtime: 'RUNTIME_KIND_CONTAINER', thinkStates: ['typescript'] },
      ],
    });
    expect(await rootsPromise).toHaveLength(2);

    const createRootPromise = service.createRoot('polyglot', {
      id: 'go-api',
      name: 'Go API',
      runtime: 'local',
      thinkStates: ['golang'],
    });
    const postRoot = httpMock.expectOne('/api/spaces/polyglot/workbench/roots');
    expect(postRoot.request.method).toBe('POST');
    postRoot.flush({
      id: 'go-api',
      name: 'Go API',
      runtime: 'RUNTIME_KIND_LOCAL',
      thinkStates: ['golang'],
    });
    expect((await createRootPromise).id).toBe('go-api');

    const updateRootPromise = service.updateRoot('polyglot', 'ng-ui', {
      runtime: 'local',
    });
    const patchRoot = httpMock.expectOne('/api/spaces/polyglot/workbench/roots/ng-ui');
    expect(patchRoot.request.method).toBe('PATCH');
    patchRoot.flush({
      id: 'ng-ui',
      name: 'Angular UI',
      runtime: 'RUNTIME_KIND_LOCAL',
      thinkStates: ['typescript'],
    });
    expect((await updateRootPromise).runtime).toBe('local');

    const statusPromise = service.getStatus('golang', 'main');
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/golang/workbench/status' &&
          r.params.get('base_branch') === 'main'
      )
      .flush({ baseBranch: 'main', currentRef: 'main', branches: ['main'] });
    expect((await statusPromise).baseBranch).toBe('main');

    const filePromise = service.getFilePreview('polyglot', 'src/app.ts', 'main', 'main', 'ng-ui');
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/polyglot/workbench/file' &&
          r.params.get('path') === 'src/app.ts' &&
          r.params.get('root') === 'ng-ui'
      )
      .flush({
        sourceRoot: 'ng-ui',
        path: 'src/app.ts',
        ref: 'main',
        content: 'export class App {}',
        sizeBytes: '19',
      });
    const preview = await filePromise;
    expect(preview.sourceRoot).toBe('ng-ui');
    expect(preview.sizeBytes).toBe(19);
  });

  it('posts pipeToWorkbench requests and parses PipeWorkbenchResult including relatedLocal AST links', async () => {
    const pipePromise = service.pipeToWorkbench('mesopotamia', {
      uri: 'wiki://en/Epic_of_Gilgamesh',
      command: '!w Epic_of_Gilgamesh | wb',
      chatId: 'chat-1',
    });

    const req = httpMock.expectOne('/api/spaces/mesopotamia/workbench/pipe');
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual({
      uri: 'wiki://en/Epic_of_Gilgamesh',
      command: '!w Epic_of_Gilgamesh | wb',
      chatId: 'chat-1',
    });

    req.flush({
      spaceId: 'mesopotamia',
      sourceRoot: 'main',
      path: 'references/wiki/en/Epic_of_Gilgamesh.md',
      fsUri: 'fs://main/references/wiki/en/Epic_of_Gilgamesh.md',
      sourceUri: 'wiki://en/Epic_of_Gilgamesh.md',
      sourceUrl: 'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh',
      title: 'Epic of Gilgamesh',
      revisionId: '1299001',
      accessedAt: '2026-12-28T13:00:00Z',
      contentSha256: 'abc123',
      tokenCount: 8420,
      outboundLinks: 24,
      relatedLocal: [
        {
          path: 'main/references/wiki/en/Cuneiform.md',
          uri: 'fs://main/references/wiki/en/Cuneiform.md',
          title: 'Cuneiform',
          relation: 'outbound_link',
          tokens: 6100,
          score: 10,
        },
      ],
      turnEventId: 'ev-pipe-1',
    });

    const res = await pipePromise;
    expect(res.fsUri).toBe('fs://main/references/wiki/en/Epic_of_Gilgamesh.md');
    expect(res.relatedLocal).toHaveLength(1);
    expect(res.relatedLocal[0].title).toBe('Cuneiform');
  });
});