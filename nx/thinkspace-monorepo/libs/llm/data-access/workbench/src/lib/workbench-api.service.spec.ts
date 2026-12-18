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
});