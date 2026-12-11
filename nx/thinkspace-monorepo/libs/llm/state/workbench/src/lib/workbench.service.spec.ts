import { TestBed } from '@angular/core/testing';
import { signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, afterEach, it, expect, vi } from 'vitest';
import {
  CandidateDiffResult,
  WorkbenchFilePreview,
} from '@org/llm-domain-workbench';
import { WorkbenchApiService } from '@org/llm-data-access-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from './workbench.service';

describe('WorkbenchService', () => {
  let service: WorkbenchService;
  let activeSpaceIdSig: WritableSignal<string | null>;
  let activeChatIdSig: WritableSignal<string | null>;
  let apiMock: {
    getStatus: ReturnType<typeof vi.fn>;
    getTree: ReturnType<typeof vi.fn>;
    getFilePreview: ReturnType<typeof vi.fn>;
    getCandidateDiff: ReturnType<typeof vi.fn>;
  };

  beforeEach(() => {
    activeSpaceIdSig = signal<string | null>('golang');
    activeChatIdSig = signal<string | null>('chat-1');

    apiMock = {
      getStatus: vi.fn().mockResolvedValue({
        baseBranch: 'main',
        currentRef: 'candidate/cand-1',
        isPreview: true,
        previewCandidateId: 'cand-1',
        branches: ['main', 'develop'],
        activeCandidates: ['cand-1'],
      }),
      getTree: vi.fn().mockResolvedValue([
        {
          path: 'src/main.go',
          name: 'main.go',
          isDir: false,
          sizeBytes: 32,
          ref: 'proposal-cand-1',
        },
      ]),
      getFilePreview: vi.fn().mockImplementation(
        async (_spaceId: string, path: string, ref: string): Promise<WorkbenchFilePreview> => ({
          path,
          ref,
          content: `package main // ${path}@${ref}\n`,
          sizeBytes: 30,
          truncated: false,
          isBinary: false,
          language: 'go',
        })
      ),
      getCandidateDiff: vi.fn().mockImplementation(
        async (
          _spaceId: string,
          candidateId: string,
          baseBranch: string
        ): Promise<CandidateDiffResult> => ({
          candidateId,
          baseBranch,
          diff: [
            `diff --git a/src/${candidateId}.go b/src/${candidateId}.go`,
            'new file mode 100644',
            '--- /dev/null',
            `+++ b/src/${candidateId}.go`,
            '@@ -0,0 +1,1 @@',
            '+package a',
          ].join('\n'),
          files: [],
        })
      ),
    };

    TestBed.configureTestingModule({
      providers: [
        WorkbenchService,
        { provide: WorkbenchApiService, useValue: apiMock },
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: activeSpaceIdSig,
            activeChatId: activeChatIdSig,
          },
        },
      ],
    });

    service = TestBed.inject(WorkbenchService);
    TestBed.flushEffects();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('fetches status and syncs activeBranch, baseRef, branches, and previewCandidateId', async () => {
    const status = await service.fetchStatus('main');

    expect(apiMock.getStatus).toHaveBeenCalledWith('golang', 'main');
    expect(status.currentRef).toBe('candidate/cand-1');
    expect(service.activeBranch()).toBe('main');
    expect(service.baseRef()).toBe('main');
    expect(service.branches()).toEqual(['main', 'develop']);
    expect(service.previewCandidateId()).toBe('cand-1');
    expect(service.isPreviewing()).toBe(true);
    expect(service.effectiveRef()).toBe('cand-1');
  });

  it('fetches tree entries, selects files, caches file previews with in-flight deduplication, and captures load errors', async () => {
    const entries = await service.fetchTree('proposal-cand-1', 'main');
    expect(apiMock.getTree).toHaveBeenCalledWith('golang', 'proposal-cand-1', 'main');
    expect(entries).toHaveLength(1);
    expect(service.entries()).toEqual(entries);

    let resolveFile!: (preview: WorkbenchFilePreview) => void;
    apiMock.getFilePreview.mockImplementationOnce(
      () =>
        new Promise<WorkbenchFilePreview>((res) => {
          resolveFile = res;
        })
    );

    const p1 = service.selectFile('src/main.go', 'candidate/cand-1', 'main');
    const p2 = service.inspectFile('src/main.go', 'proposal-cand-1', 'main');
    expect(service.isLoadingFile()).toBe(true);
    expect(apiMock.getFilePreview).toHaveBeenCalledTimes(1);

    resolveFile({
      path: 'src/main.go',
      ref: 'candidate/cand-1',
      content: 'package main\n',
      sizeBytes: 13,
      truncated: false,
      isBinary: false,
      language: 'go',
    });

    const [body, preview] = await Promise.all([p1, p2]);
    expect(body).toBe('package main\n');
    expect(preview.content).toBe('package main\n');
    expect(service.isLoadingFile()).toBe(false);
    expect(service.fileContent()).toBe('package main\n');
    expect(service.getCachedFilePreview('src/main.go', 'cand-1', 'main')?.content).toBe(
      'package main\n'
    );

    apiMock.getFilePreview.mockRejectedValueOnce(new Error('404 Not Found'));
    await expect(service.selectFile('src/missing.go', 'main', 'main')).rejects.toThrow();
    expect(service.fileError()).toBe('Failed to load src/missing.go');
    expect(service.isLoadingFile()).toBe(false);
  });

  it('lazily materializes candidate diffs, deduplicates concurrent calls, and enforces both maxEntries LRU and TTL expiry', async () => {
    let fakeNow = Temporal.Instant.fromEpochMilliseconds(1_764_072_000_000);
    vi.spyOn(Temporal.Now, 'instant').mockImplementation(() => fakeNow);

    service.configureDiffCache({ ttlMs: 5_000, maxEntries: 2 });

    let resolveCand42!: (diff: CandidateDiffResult) => void;
    apiMock.getCandidateDiff.mockImplementationOnce(
      () =>
        new Promise<CandidateDiffResult>((res) => {
          resolveCand42 = res;
        })
    );

    const p1 = service.materializeCandidateDiff('candidate/cand-42');
    const p2 = service.materializeCandidateDiff('proposal-cand-42');
    expect(service.isCandidateDiffLoading('cand-42')).toBe(true);
    expect(apiMock.getCandidateDiff).toHaveBeenCalledTimes(1);

    resolveCand42({
      candidateId: 'cand-42',
      baseBranch: 'main',
      diff: 'diff --git a/src/a.go b/src/a.go\n--- /dev/null\n+++ b/src/a.go\n@@ -0,0 +1,1 @@\n+package a',
      files: [],
    });

    const [r1, r2] = await Promise.all([p1, p2]);
    expect(service.isCandidateDiffLoading('cand-42')).toBe(false);
    expect(r1).toEqual(r2);
    expect(r1[0].path).toBe('src/a.go');

    // Populate second entry (cache has [cand-42, cand-43])
    await service.materializeCandidateDiff('cand-43');
    expect(service.getCachedCandidateDiff('cand-42')).not.toBeNull();
    expect(service.getCachedCandidateDiff('cand-43')).not.toBeNull();

    // Touch cand-42 so it becomes most-recently-used ([cand-43, cand-42])
    await service.materializeCandidateDiff('cand-42');
    expect(apiMock.getCandidateDiff).toHaveBeenCalledTimes(2);

    // Adding cand-44 must evict oldest LRU entry (cand-43) while keeping cand-42
    await service.materializeCandidateDiff('cand-44');
    expect(service.getCachedCandidateDiff('cand-43')).toBeNull();
    expect(service.getCachedCandidateDiff('cand-42')).not.toBeNull();
    expect(service.getCachedCandidateDiff('cand-44')).not.toBeNull();

    // Advance past TTL: both remaining entries expire
    fakeNow = fakeNow.add({ milliseconds: 6_000 });
    expect(service.getCachedCandidateDiff('cand-42')).toBeNull();
    expect(service.getCachedCandidateDiff('cand-44')).toBeNull();
  });

  it('automatically resets selected file, tree entries, and materialized caches when activeSpaceId or activeChatId changes', async () => {
    await service.fetchTree('main', 'main');
    await service.selectFile('src/main.go', 'main', 'main');
    await service.materializeCandidateDiff('cand-1');

    expect(service.entries()).toHaveLength(1);
    expect(service.selectedFilePath()).toBe('src/main.go');
    expect(service.materializedDiffs().size).toBe(1);

    activeSpaceIdSig.set('python');
    TestBed.flushEffects();

    expect(service.entries()).toEqual([]);
    expect(service.selectedFilePath()).toBeNull();
    expect(service.fileContent()).toBe('');
    expect(service.materializedDiffs().size).toBe(0);
    expect(service.materializedFiles().size).toBe(0);
  });
});