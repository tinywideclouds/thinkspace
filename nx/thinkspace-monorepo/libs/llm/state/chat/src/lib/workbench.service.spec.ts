import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import { WorkbenchService } from './workbench.service';
import { ThinkspaceStateService } from './thinkspace-state.service';

describe('WorkbenchService', () => {
  let service: WorkbenchService;
  let httpTestingController: HttpTestingController;
  let mockThinkspace: {
    activeSpaceId: ReturnType<typeof signal<string | null>>;
    activeChatId: ReturnType<typeof signal<string | null>>;
  };

  beforeEach(() => {
    mockThinkspace = {
      activeSpaceId: signal<string | null>('golang'),
      activeChatId: signal<string | null>('chat-1'),
    };

    TestBed.configureTestingModule({
      providers: [
        WorkbenchService,
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: ThinkspaceStateService, useValue: mockThinkspace },
      ],
    });

    service = TestBed.inject(WorkbenchService);
    httpTestingController = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpTestingController.verify();
    vi.restoreAllMocks();
  });

  it('should fetch status and sync branch and preview state', async () => {
    const promise = service.fetchStatus('main');

    const req = httpTestingController.expectOne(
      (request) =>
        request.url === '/api/spaces/golang/workbench/status' &&
        request.params.get('base_branch') === 'main'
    );
    expect(req.request.method).toBe('GET');

    req.flush({
      baseBranch: 'main',
      currentRef: 'candidate/cand-1',
      isPreview: true,
      previewCandidateId: 'cand-1',
      branches: ['main', 'develop'],
      activeCandidates: ['cand-1'],
    });

    const status = await promise;
    expect(status.currentRef).toBe('candidate/cand-1');
    expect(service.activeBranch()).toBe('main');
    expect(service.baseRef()).toBe('main');
    expect(service.previewCandidateId()).toBe('cand-1');
    expect(service.isPreviewing()).toBe(true);
  });

  it('should fetch tree entries from protojson WorkbenchTree envelope for the target ref', async () => {
    const promise = service.fetchTree('proposal-cand-1', 'main');

    const req = httpTestingController.expectOne(
      (request) =>
        request.url === '/api/spaces/golang/workbench/tree' &&
        request.params.get('base_branch') === 'main' &&
        request.params.get('ref') === 'proposal-cand-1'
    );
    expect(req.request.method).toBe('GET');

    req.flush({
      ref: 'proposal-cand-1',
      entries: [
        { path: 'src', name: 'src', isDir: true, sizeBytes: '0' },
        { path: 'src/main.go', name: 'main.go', isDir: false, sizeBytes: '32' },
      ],
    });

    const entries = await promise;
    expect(entries).toHaveLength(2);
    expect(service.entries()[1].path).toBe('src/main.go');
    expect(service.entries()[1].sizeBytes).toBe(32);
  });

  it('should fetch file preview passing base_branch, ref, and path as query params', async () => {
    const promise = service.getFileContent('src/main.go', 'hash123');

    const request = httpTestingController.expectOne(
      (req) =>
        req.url === '/api/spaces/golang/workbench/file' &&
        req.params.get('base_branch') === 'main' &&
        req.params.get('ref') === 'hash123' &&
        req.params.get('path') === 'src/main.go'
    );
    expect(request.request.method).toBe('GET');

    request.flush({
      path: 'src/main.go',
      ref: 'hash123',
      content: 'package main\n\nfunc main() {}',
      sizeBytes: '28',
      truncated: false,
      isBinary: false,
      language: 'go',
    });

    const content = await promise;
    expect(content).toBe('package main\n\nfunc main() {}');
  });

  it('should throw an error if there is no active space', async () => {
    mockThinkspace.activeSpaceId.set(null);

    await expect(service.getFileContent('src/main.go', 'hash123')).rejects.toThrow(
      'No active space selected.'
    );
  });

  it('should select a file at the active candidate ref and forward custom Epic staging baseBranch when provided', async () => {
    const defaultBasePromise = service.inspectCandidateFile('candidate/cand-9', 'src/handler.go');

    const defaultReq = httpTestingController.expectOne(
      (request) =>
        request.url === '/api/spaces/golang/workbench/file' &&
        request.params.get('base_branch') === 'main' &&
        request.params.get('ref') === 'candidate/cand-9' &&
        request.params.get('path') === 'src/handler.go'
    );
    expect(defaultReq.request.method).toBe('GET');
    defaultReq.flush({
      path: 'src/handler.go',
      ref: 'candidate/cand-9',
      content: 'package handler\n',
      sizeBytes: '16',
      truncated: false,
      isBinary: false,
      language: 'go',
    });

    const defaultContent = await defaultBasePromise;
    expect(defaultContent).toBe('package handler\n');
    expect(service.selectedRef()).toBe('candidate/cand-9');
    expect(service.selectedFileBaseRef()).toBeNull();
    expect(service.selectedFilePath()).toBe('src/handler.go');
    expect(service.fileContent()).toBe('package handler\n');
    expect(service.filePreview()?.language).toBe('go');
    expect(service.isLoadingFile()).toBe(false);

    const stagingPromise = service.inspectCandidateFile(
      'candidate/cand-wp-2',
      'src/wave2.go',
      'candidate/epic-stage-99'
    );
    const stagingReq = httpTestingController.expectOne(
      (request) =>
        request.url === '/api/spaces/golang/workbench/file' &&
        request.params.get('base_branch') === 'candidate/epic-stage-99' &&
        request.params.get('ref') === 'candidate/cand-wp-2' &&
        request.params.get('path') === 'src/wave2.go'
    );
    stagingReq.flush({
      path: 'src/wave2.go',
      ref: 'candidate/cand-wp-2',
      content: 'package wave2\n',
      sizeBytes: '14',
      truncated: false,
      isBinary: false,
      language: 'go',
    });

    expect(await stagingPromise).toBe('package wave2\n');
    expect(service.selectedFileBaseRef()).toBe('candidate/epic-stage-99');
  });

  it('should lazily materialize candidate diffs, deduplicate concurrent requests, and expire after Temporal TTL', async () => {
    let fakeNow = Temporal.Instant.fromEpochMilliseconds(1_764_072_000_000);
    vi.spyOn(Temporal.Now, 'instant').mockImplementation(() => fakeNow);

    service.configureDiffCache({ ttlMs: 5_000, maxEntries: 2 });

    const firstPromise = service.materializeCandidateDiff('candidate/cand-42');
    const secondPromise = service.materializeCandidateDiff('proposal-cand-42');
    expect(service.isCandidateDiffLoading('cand-42')).toBe(true);

    const req = httpTestingController.expectOne(
      (request) =>
        request.url === '/api/spaces/golang/workbench/diff' &&
        request.params.get('base_branch') === 'main' &&
        request.params.get('candidate_id') === 'cand-42'
    );
    req.flush({
      candidateId: 'cand-42',
      baseBranch: 'main',
      diff: [
        'diff --git a/src/auth.go b/src/auth.go',
        'new file mode 100644',
        '--- /dev/null',
        '+++ b/src/auth.go',
        '@@ -0,0 +1,2 @@',
        '+package auth',
        '+func VerifyToken() bool { return true }',
      ].join('\n'),
    });

    const [res1, res2] = await Promise.all([firstPromise, secondPromise]);
    expect(service.isCandidateDiffLoading('cand-42')).toBe(false);
    expect(res1).toEqual(res2);
    expect(res1).toHaveLength(1);
    expect(res1[0].path).toBe('src/auth.go');
    expect(res1[0].additions).toBe(2);
    expect(service.getCachedCandidateDiff('cand-42')).toHaveLength(1);

    const cachedHit = await service.materializeCandidateDiff('cand-42');
    expect(cachedHit).toEqual(res1);
    httpTestingController.expectNone('/api/spaces/golang/workbench/diff');

    fakeNow = fakeNow.add({ milliseconds: 6_000 });
    expect(service.getCachedCandidateDiff('cand-42')).toBeNull();

    const refetchPromise = service.materializeCandidateDiff('cand-42');
    const refetchReq = httpTestingController.expectOne(
      (request) =>
        request.url === '/api/spaces/golang/workbench/diff' &&
        request.params.get('candidate_id') === 'cand-42'
    );
    refetchReq.flush({ candidateId: 'cand-42', baseBranch: 'main', diff: '' });
    expect(await refetchPromise).toEqual([]);
  });

  it('should enforce LRU maxEntries bound and evict cache on chat switch', async () => {
    service.configureDiffCache({ ttlMs: 60_000, maxEntries: 2 });

    for (const id of ['cand-1', 'cand-2', 'cand-3']) {
      const diffPromise = service.materializeCandidateDiff(id);
      const req = httpTestingController.expectOne(
        (request) =>
          request.url === '/api/spaces/golang/workbench/diff' &&
          request.params.get('candidate_id') === id
      );
      req.flush({
        candidateId: id,
        baseBranch: 'main',
        diff: `diff --git a/${id}.go b/${id}.go\n--- /dev/null\n+++ b/${id}.go\n@@ -0,0 +1,1 @@\n+package main`,
      });
      await diffPromise;
    }

    expect(service.getCachedCandidateDiff('cand-1')).toBeNull();
    expect(service.getCachedCandidateDiff('cand-2')).toHaveLength(1);
    expect(service.getCachedCandidateDiff('cand-3')).toHaveLength(1);

    mockThinkspace.activeChatId.set('chat-2');
    TestBed.flushEffects();
    expect(service.getCachedCandidateDiff('cand-2')).toBeNull();
  });
});