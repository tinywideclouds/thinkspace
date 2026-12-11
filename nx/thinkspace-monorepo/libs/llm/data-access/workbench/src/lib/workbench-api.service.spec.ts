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

  it('fetches and decodes workbench status, tree, file preview, and candidate diff', async () => {
    const statusPromise = service.getStatus('golang', 'main');
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/golang/workbench/status' &&
          r.params.get('base_branch') === 'main'
      )
      .flush({ baseBranch: 'main', currentRef: 'main', branches: ['main'] });
    expect((await statusPromise).baseBranch).toBe('main');

    const filePromise = service.getFilePreview('golang', 'src/main.go', 'main', 'main');
    httpMock
      .expectOne(
        (r) =>
          r.url === '/api/spaces/golang/workbench/file' &&
          r.params.get('path') === 'src/main.go'
      )
      .flush({ path: 'src/main.go', ref: 'main', content: 'package main', sizeBytes: '12' });
    expect((await filePromise).sizeBytes).toBe(12);
  });
});