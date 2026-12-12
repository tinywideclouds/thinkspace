import { Injectable, computed, signal } from '@angular/core';
import {
  ChangeBlock,
  FileChangeRecord,
  createFileChangeRecord,
} from '@org/core-file-utils';
import {
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchStatus,
  normalizeCandidateId,
} from '@org/llm-domain-workbench';
import {
  CachedFilePreview,
  CandidateDiffCacheMap,
  CandidateLoadingSet,
  DEFAULT_CANDIDATE_DIFF_TTL_MS,
  FilePreviewCacheMap,
  MAX_CACHED_CANDIDATE_DIFFS,
} from '@org/llm-state-workbench';
import rawMockGraph from './mock-graph.json';

interface MockGraphWithFiles {
  files?: Record<string, string>;
}

const mockGraphData = rawMockGraph as unknown as MockGraphWithFiles;

function isBeforeExpiry(now: Temporal.Instant, expiresAt: Temporal.Instant): boolean {
  return Temporal.Instant.compare(now, expiresAt) < 0;
}

function splitNormalizedLines(content: string): string[] {
  const normalized = content.replace(/\r\n/g, '\n');
  if (!normalized) return [];
  const lines = normalized.split('\n');
  if (lines.length > 0 && lines[lines.length - 1] === '') {
    lines.pop();
  }
  return lines;
}

function computeBlocksFromSnapshots(
  oldContent: string | undefined,
  newContent: string
): ChangeBlock[] {
  const newLines = splitNormalizedLines(newContent);
  if (oldContent === undefined) {
    return newLines.length > 0
      ? [
          {
            kind: 'added',
            oldStart: 1,
            oldCount: 0,
            newStart: 1,
            newCount: newLines.length,
            newLines,
          },
        ]
      : [];
  }

  const oldLines = splitNormalizedLines(oldContent);
  let prefix = 0;
  while (
    prefix < oldLines.length &&
    prefix < newLines.length &&
    oldLines[prefix] === newLines[prefix]
  ) {
    prefix++;
  }

  let oldEnd = oldLines.length - 1;
  let newEnd = newLines.length - 1;
  while (oldEnd >= prefix && newEnd >= prefix && oldLines[oldEnd] === newLines[newEnd]) {
    oldEnd--;
    newEnd--;
  }

  const removedSlice = oldLines.slice(prefix, oldEnd + 1);
  const addedSlice = newLines.slice(prefix, newEnd + 1);
  if (removedSlice.length === 0 && addedSlice.length === 0) {
    return [];
  }

  const kind: ChangeBlock['kind'] =
    removedSlice.length === 0 ? 'added' : addedSlice.length === 0 ? 'removed' : 'replaced';

  return [
    {
      kind,
      oldStart: prefix + 1,
      oldCount: removedSlice.length,
      newStart: prefix + 1,
      newCount: addedSlice.length,
      oldLines: removedSlice.length > 0 ? removedSlice : undefined,
      newLines: addedSlice.length > 0 ? addedSlice : undefined,
    },
  ];
}

@Injectable({ providedIn: 'root' })
export class MockWorkbenchService {
  private diffTtlMs = DEFAULT_CANDIDATE_DIFF_TTL_MS;
  private maxCachedDiffs = MAX_CACHED_CANDIDATE_DIFFS;

  public activeBranch = signal<string>('main');
  public branches = signal<string[]>(['main', 'feature/auth']);
  public baseRef = signal<string>('main');
  public selectedRef = signal<string>('');
  public selectedFileBaseRef = signal<string | null>(null);
  public previewCandidateId = signal<string | null>(null);

  public currentDirectory = signal<string>('');
  public entries = signal<WorkbenchEntry[]>([
    { path: 'src', name: 'src', isDir: true },
    { path: 'src/main.go', name: 'main.go', isDir: false, sizeBytes: 240, ref: 'ref-123.go' },
    { path: 'src/user.go', name: 'user.go', isDir: false, sizeBytes: 310, ref: 'ref-124.go' },
  ]);

  public selectedFilePath = signal<string | null>(null);
  public fileContent = signal<string>('');
  public filePreview = signal<WorkbenchFilePreview | null>(null);
  public isLoadingFile = signal<boolean>(false);
  public fileError = signal<string | null>(null);

  public materializedDiffs = signal<CandidateDiffCacheMap>(new Map());
  public materializedFiles = signal<FilePreviewCacheMap>(new Map());
  public loadingCandidateDiffs = signal<CandidateLoadingSet>(new Set());

  public effectiveRef = computed<string>(
    () => this.selectedRef() || this.previewCandidateId() || this.activeBranch() || 'main'
  );

  public isPreviewing = computed<boolean>(() => this.previewCandidateId() !== null);

  public configureDiffCache(options: { ttlMs?: number; maxEntries?: number }): void {
    if (options.ttlMs !== undefined && options.ttlMs > 0) {
      this.diffTtlMs = options.ttlMs;
    }
    if (options.maxEntries !== undefined && options.maxEntries > 0) {
      this.maxCachedDiffs = options.maxEntries;
    }
  }

  public reset(): void {
    this.baseRef.set('main');
    this.selectedRef.set('');
    this.selectedFileBaseRef.set(null);
    this.previewCandidateId.set(null);
    this.currentDirectory.set('');
    this.entries.set([]);
    this.selectedFilePath.set(null);
    this.fileContent.set('');
    this.filePreview.set(null);
    this.fileError.set(null);
    this.materializedDiffs.set(new Map());
    this.materializedFiles.set(new Map());
    this.loadingCandidateDiffs.set(new Set());
  }

  public setBranch(branch: string): void {
    this.activeBranch.set(branch);
    this.baseRef.set(branch);
    this.selectedFileBaseRef.set(null);
    if (!this.branches().includes(branch)) {
      this.branches.update((list) => [...list, branch]);
    }
    this.selectedRef.set(branch);
  }

  public setRef(ref: string): void {
    this.selectedRef.set(ref);
  }

  public setPreviewCandidate(candidateId: string | null): void {
    this.previewCandidateId.set(candidateId);
    if (candidateId) {
      this.selectedRef.set(candidateId);
    }
  }

  public setDirectoryEntries(directory: string, entries: WorkbenchEntry[]): void {
    this.currentDirectory.set(directory);
    this.entries.set(entries);
  }

  private nextExpiry(fromInstant: Temporal.Instant = Temporal.Now.instant()): Temporal.Instant {
    return fromInstant.add({ milliseconds: this.diffTtlMs });
  }

  private makeDiffCacheKey(candidateIdOrRef: string, baseBranch?: string): string {
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const candId = normalizeCandidateId(candidateIdOrRef);
    return `${branch}:${candId}`;
  }

  private makeFileCacheKey(path: string, ref: string, baseBranch?: string): string {
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const normRef = normalizeCandidateId(ref) || ref.trim() || branch;
    return `${branch}:${normRef}:${path}`;
  }

  public isCandidateDiffLoading(candidateIdOrRef: string, baseBranch?: string): boolean {
    return this.loadingCandidateDiffs().has(this.makeDiffCacheKey(candidateIdOrRef, baseBranch));
  }

  public getCachedCandidateDiff(
    candidateIdOrRef: string,
    baseBranch?: string
  ): FileChangeRecord[] | null {
    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) return null;
    const entry = this.materializedDiffs().get(this.makeDiffCacheKey(candId, baseBranch));
    if (!entry || !isBeforeExpiry(Temporal.Now.instant(), entry.expiresAt)) {
      return null;
    }
    return entry.files;
  }

  public getCachedFilePreview(
    path: string,
    ref: string,
    baseBranch?: string
  ): WorkbenchFilePreview | null {
    const entry = this.materializedFiles().get(this.makeFileCacheKey(path, ref, baseBranch));
    if (!entry || !isBeforeExpiry(Temporal.Now.instant(), entry.expiresAt)) {
      return null;
    }
    return entry.preview;
  }

  public evictExpiredDiffs(now: Temporal.Instant = Temporal.Now.instant()): void {
    const current = this.materializedDiffs();
    const next: CandidateDiffCacheMap = new Map();
    let mutated = false;
    for (const [k, v] of current.entries()) {
      if (isBeforeExpiry(now, v.expiresAt)) {
        next.set(k, v);
      } else {
        mutated = true;
      }
    }
    if (mutated) {
      this.materializedDiffs.set(next);
    }
  }

  public async materializeCandidateDiff(
    candidateIdOrRef: string,
    baseBranch?: string
  ): Promise<FileChangeRecord[]> {
    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) return [];

    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const cacheKey = this.makeDiffCacheKey(candId, branch);
    const cached = this.getCachedCandidateDiff(candId, branch);
    if (cached) {
      return cached;
    }

    this.loadingCandidateDiffs.update((s) => {
      const next: CandidateLoadingSet = new Set(s);
      next.add(cacheKey);
      return next;
    });

    try {
      await new Promise((resolve) => setTimeout(resolve, 60));
      const allFiles = mockGraphData.files ?? {};
      const prefix = `${candId}:`;
      const records: FileChangeRecord[] = [];

      for (const [key, newContent] of Object.entries(allFiles)) {
        if (!key.startsWith(prefix)) continue;
        const filePath = key.slice(prefix.length);
        const oldContent = allFiles[`${branch}:${filePath}`] ?? allFiles[`main:${filePath}`];
        const blocks = computeBlocksFromSnapshots(oldContent, newContent);
        records.push(
          createFileChangeRecord({
            path: filePath,
            status: oldContent === undefined ? 'added' : 'modified',
            blocks,
          })
        );
      }

      this.materializedDiffs.update((map) => {
        const next: CandidateDiffCacheMap = new Map(map);
        next.delete(cacheKey);
        next.set(cacheKey, {
          candidateId: candId,
          baseBranch: branch,
          files: records,
          expiresAt: this.nextExpiry(),
        });
        while (next.size > this.maxCachedDiffs) {
          const oldest = next.keys().next().value;
          if (oldest === undefined) break;
          next.delete(oldest);
        }
        return next;
      });
      return records;
    } finally {
      this.loadingCandidateDiffs.update((s) => {
        const next: CandidateLoadingSet = new Set(s);
        next.delete(cacheKey);
        return next;
      });
    }
  }

  public async fetchStatus(baseBranch?: string): Promise<WorkbenchStatus> {
    const branch = baseBranch ?? this.baseRef();
    return {
      baseBranch: branch,
      currentRef: this.effectiveRef(),
      isPreview: this.isPreviewing(),
      previewCandidateId: this.previewCandidateId() ?? '',
      branches: this.branches(),
      activeCandidates: [],
    };
  }

  public async fetchTree(ref?: string, _baseBranch?: string): Promise<WorkbenchEntry[]> {
    if (ref) {
      this.selectedRef.set(ref);
    }
    return this.entries();
  }

  public async selectFile(
    path: string,
    ref?: string,
    baseBranch?: string
  ): Promise<string> {
    const targetRef = ref ?? this.effectiveRef();
    const normalizedBase = baseBranch?.trim() || null;
    this.selectedRef.set(targetRef);
    this.selectedFileBaseRef.set(normalizedBase);
    this.selectedFilePath.set(path);
    this.fileError.set(null);
    this.isLoadingFile.set(true);

    try {
      const preview = await this.inspectFile(path, targetRef, normalizedBase ?? undefined);
      if (this.selectedFilePath() === path) {
        this.filePreview.set(preview);
        this.fileContent.set(preview.content);
      }
      return preview.content;
    } catch (error) {
      if (this.selectedFilePath() === path) {
        this.fileError.set(`Failed to load ${path}`);
      }
      throw error;
    } finally {
      if (this.selectedFilePath() === path) {
        this.isLoadingFile.set(false);
      }
    }
  }

  public async inspectCandidateFile(
    candidateId: string,
    path: string,
    baseBranch?: string
  ): Promise<string> {
    this.selectedRef.set(candidateId);
    return this.selectFile(path, candidateId, baseBranch);
  }

  public async inspectFile(
    path: string,
    ref: string,
    baseBranch?: string
  ): Promise<WorkbenchFilePreview> {
    const cacheKey = this.makeFileCacheKey(path, ref, baseBranch);
    const cached = this.getCachedFilePreview(path, ref, baseBranch);
    if (cached) {
      return cached;
    }

    await new Promise((resolve) => setTimeout(resolve, 80));

    const files = mockGraphData.files ?? {};
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const rawRefTrimmed = ref.trim();
    const isParentLookup = rawRefTrimmed.endsWith('~1') || rawRefTrimmed.endsWith('^1');
    const strippedRef = isParentLookup ? rawRefTrimmed.slice(0, -2) : rawRefTrimmed;
    const normRef = normalizeCandidateId(strippedRef) || strippedRef || branch;

    const content = isParentLookup
      ? (files[`${branch}:${path}`] ?? files[`main:${path}`] ?? files[path])
      : (files[ref] ??
        files[`${normRef}:${path}`] ??
        files[`${branch}:${path}`] ??
        files[`main:${path}`] ??
        files[normRef] ??
        files[path]);

    if (content === undefined) {
      throw new Error(
        `[Mock] File "${path}" at ref "${ref}" not found in mock-graph.json 'files' directory.`
      );
    }

    const preview: WorkbenchFilePreview = {
      path,
      ref,
      content,
      sizeBytes: content.length,
      truncated: false,
      isBinary: false,
      language: path.endsWith('.go') ? 'go' : path.endsWith('.ts') ? 'typescript' : 'text',
    };

    const entry: CachedFilePreview = {
      preview,
      expiresAt: this.nextExpiry(),
    };

    this.materializedFiles.update((map) => {
      const next: FilePreviewCacheMap = new Map(map);
      next.set(cacheKey, entry);
      return next;
    });

    return preview;
  }

  public async getFileContent(
    path: string,
    ref: string,
    baseBranch?: string
  ): Promise<string> {
    const preview = await this.inspectFile(path, ref, baseBranch);
    return preview.content;
  }
}