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
    vi.useRealTimers();
  });

  it('should fetch status and sync branch and preview state', async () => {
    const promise = service.fetchStatus('main');

    const req = httpTestingController.expectOne(
      (r) =>
        r.url === '/api/spaces/golang/workbench/status' && r.params.get('base_branch') === 'main'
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

  it('should fetch tree entries for the target ref', async () => {
    const promise = service.fetchTree('proposal-cand-1', 'main');

    const req = httpTestingController.expectOne(
      (r) =>
        r.url === '/api/spaces/golang/workbench/tree' &&
        r.params.get('base_branch') === 'main' &&
        r.params.get('ref') === 'proposal-cand-1'
    );
    expect(req.request.method).toBe('GET');

    req.flush([
      { path: 'src', name: 'src', isDir: true },
      { path: 'src/main.go', name: 'main.go', isDir: false, sizeBytes: 32 },
    ]);

    const entries = await promise;
    expect(entries).toHaveLength(2);
    expect(service.entries()[1].path).toBe('src/main.go');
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
      sizeBytes: 28,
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

  it('should select a file at the active candidate ref and update preview and content signals', async () => {
    const promise = service.inspectCandidateFile('candidate/cand-9', 'src/handler.go');

    const req = httpTestingController.expectOne(
      (r) =>
        r.url === '/api/spaces/golang/workbench/file' &&
        r.params.get('base_branch') === 'main' &&
        r.params.get('ref') === 'candidate/cand-9' &&
        r.params.get('path') === 'src/handler.go'
    );
    expect(req.request.method).toBe('GET');
    req.flush({
      path: 'src/handler.go',
      ref: 'candidate/cand-9',
      content: 'package handler\n',
      sizeBytes: 16,
      truncated: false,
      isBinary: false,
      language: 'go',
    });

    const content = await promise;
    expect(content).toBe('package handler\n');
    expect(service.selectedRef()).toBe('candidate/cand-9');
    expect(service.selectedFilePath()).toBe('src/handler.go');
    expect(service.fileContent()).toBe('package handler\n');
    expect(service.filePreview()?.language).toBe('go');
    expect(service.isLoadingFile()).toBe(false);
  });

  it('should lazily materialize candidate diffs, deduplicate concurrent requests, and expire after TTL', async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-11-25T12:00:00Z'));
    service.configureDiffCache({ ttlMs: 5_000, maxEntries: 2 });

    // Concurrent calls for `candidate/cand-42` and `proposal-cand-42` share one normalized HTTP request
    const p1 = service.materializeCandidateDiff('candidate/cand-42');
    const p2 = service.materializeCandidateDiff('proposal-cand-42');
    expect(service.isCandidateDiffLoading('cand-42')).toBe(true);

    const req = httpTestingController.expectOne(
      (r) =>
        r.url === '/api/spaces/golang/workbench/diff' &&
        r.params.get('base_branch') === 'main' &&
        r.params.get('candidate_id') === 'cand-42'
    );
    req.flush({
      candidate_id: 'cand-42',
      base_branch: 'main',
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

    const [res1, res2] = await Promise.all([p1, p2]);
    expect(service.isCandidateDiffLoading('cand-42')).toBe(false);
    expect(res1).toEqual(res2);
    expect(res1).toHaveLength(1);
    expect(res1[0].path).toBe('src/auth.go');
    expect(res1[0].additions).toBe(2);
    expect(service.getCachedCandidateDiff('cand-42')).toHaveLength(1);

    // Subsequent call within TTL returns cached blocks without HTTP traffic
    const cachedHit = await service.materializeCandidateDiff('cand-42');
    expect(cachedHit).toEqual(res1);
    httpTestingController.expectNone('/api/spaces/golang/workbench/diff');

    // Advance past 5s TTL -> getCachedCandidateDiff returns null and next materialize re-fetches
    vi.advanceTimersByTime(6_000);
    expect(service.getCachedCandidateDiff('cand-42')).toBeNull();

    const pRefetch = service.materializeCandidateDiff('cand-42');
    const refetchReq = httpTestingController.expectOne(
      (r) =>
        r.url === '/api/spaces/golang/workbench/diff' && r.params.get('candidate_id') === 'cand-42'
    );
    refetchReq.flush({ candidate_id: 'cand-42', base_branch: 'main', diff: '' });
    expect(await pRefetch).toEqual([]);
  });

  it('should enforce LRU maxEntries bound and evict cache on chat switch', async () => {
    service.configureDiffCache({ ttlMs: 60_000, maxEntries: 2 });

    for (const id of ['cand-1', 'cand-2', 'cand-3']) {
      const p = service.materializeCandidateDiff(id);
      const req = httpTestingController.expectOne(
        (r) => r.url === '/api/spaces/golang/workbench/diff' && r.params.get('candidate_id') === id
      );
      req.flush({
        candidate_id: id,
        base_branch: 'main',
        diff: `diff --git a/${id}.go b/${id}.go\n--- /dev/null\n+++ b/${id}.go\n@@ -0,0 +1,1 @@\n+package main`,
      });
      await p;
    }

    // maxEntries=2 -> cand-1 was evicted, cand-2 and cand-3 remain
    expect(service.getCachedCandidateDiff('cand-1')).toBeNull();
    expect(service.getCachedCandidateDiff('cand-2')).toHaveLength(1);
    expect(service.getCachedCandidateDiff('cand-3')).toHaveLength(1);

    // Switching chat triggers reset() and clears materialized diffs
    mockThinkspace.activeChatId.set('chat-2');
    TestBed.flushEffects();
    expect(service.getCachedCandidateDiff('cand-2')).toBeNull();
  });
});