import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { FileChangeRecord } from '@org/core-file-utils';
import {
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchStatus,
  hydrateCandidateDiffRecords,
  normalizeCandidateId,
} from '@org/llm-domain-workbench';
import { WorkbenchApiService } from '@org/llm-data-access-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';

export const DEFAULT_CANDIDATE_DIFF_TTL_MS = 10 * 60 * 1000;
export const MAX_CACHED_CANDIDATE_DIFFS = 25;

export interface CachedCandidateDiff {
  candidateId: string;
  baseBranch: string;
  files: FileChangeRecord[];
  expiresAt: Temporal.Instant;
}

export interface CachedFilePreview {
  preview: WorkbenchFilePreview;
  expiresAt: Temporal.Instant;
}

export type CandidateDiffCacheMap = Map<string, CachedCandidateDiff>;
export type FilePreviewCacheMap = Map<string, CachedFilePreview>;
export type CandidateLoadingSet = Set<string>;

function isBeforeExpiry(now: Temporal.Instant, expiresAt: Temporal.Instant): boolean {
  return Temporal.Instant.compare(now, expiresAt) < 0;
}

@Injectable({ providedIn: 'root' })
export class WorkbenchService {
  private api = inject(WorkbenchApiService);
  private thinkspace = inject(ThinkspaceStateService);

  private diffTtlMs = DEFAULT_CANDIDATE_DIFF_TTL_MS;
  private maxCachedDiffs = MAX_CACHED_CANDIDATE_DIFFS;
  private inFlightDiffs = new Map<string, Promise<FileChangeRecord[]>>();
  private inFlightFiles = new Map<string, Promise<WorkbenchFilePreview>>();

  public activeBranch = signal<string>('main');
  public branches = signal<string[]>(['main']);
  public baseRef = signal<string>('main');
  public selectedRef = signal<string>('');
  public selectedFileBaseRef = signal<string | null>(null);
  public previewCandidateId = signal<string | null>(null);

  public currentDirectory = signal<string>('');
  public entries = signal<WorkbenchEntry[]>([]);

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

  constructor() {
    effect(() => {
      this.thinkspace.activeSpaceId();
      this.thinkspace.activeChatId();
      untracked(() => this.reset());
    });
  }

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
    this.inFlightDiffs.clear();
    this.inFlightFiles.clear();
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
    const key = this.makeDiffCacheKey(candidateIdOrRef, baseBranch);
    return this.loadingCandidateDiffs().has(key);
  }

  public getCachedCandidateDiff(
    candidateIdOrRef: string,
    baseBranch?: string
  ): FileChangeRecord[] | null {
    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) return null;
    const key = this.makeDiffCacheKey(candId, baseBranch);
    const entry = this.materializedDiffs().get(key);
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
    if (!path || !ref) return null;
    const key = this.makeFileCacheKey(path, ref, baseBranch);
    const entry = this.materializedFiles().get(key);
    if (!entry || !isBeforeExpiry(Temporal.Now.instant(), entry.expiresAt)) {
      return null;
    }
    return entry.preview;
  }

  public evictExpiredDiffs(now: Temporal.Instant = Temporal.Now.instant()): void {
    const currentDiffs = this.materializedDiffs();
    let diffsMutated = false;
    const nextDiffs: CandidateDiffCacheMap = new Map();
    for (const [key, value] of currentDiffs.entries()) {
      if (isBeforeExpiry(now, value.expiresAt)) {
        nextDiffs.set(key, value);
      } else {
        diffsMutated = true;
      }
    }
    if (diffsMutated) {
      this.materializedDiffs.set(nextDiffs);
    }

    const currentFiles = this.materializedFiles();
    let filesMutated = false;
    const nextFiles: FilePreviewCacheMap = new Map();
    for (const [key, value] of currentFiles.entries()) {
      if (isBeforeExpiry(now, value.expiresAt)) {
        nextFiles.set(key, value);
      } else {
        filesMutated = true;
      }
    }
    if (filesMutated) {
      this.materializedFiles.set(nextFiles);
    }
  }

  public async materializeCandidateDiff(
    candidateIdOrRef: string,
    baseBranch?: string
  ): Promise<FileChangeRecord[]> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) {
      return [];
    }

    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const cacheKey = this.makeDiffCacheKey(candId, branch);
    const now = Temporal.Now.instant();

    this.evictExpiredDiffs(now);

    const existing = this.materializedDiffs().get(cacheKey);
    if (existing && isBeforeExpiry(now, existing.expiresAt)) {
      this.materializedDiffs.update((map) => {
        const next: CandidateDiffCacheMap = new Map(map);
        next.delete(cacheKey);
        next.set(cacheKey, {
          ...existing,
          expiresAt: this.nextExpiry(now),
        });
        return next;
      });
      return existing.files;
    }

    const pending = this.inFlightDiffs.get(cacheKey);
    if (pending) {
      return pending;
    }

    this.loadingCandidateDiffs.update((set) => {
      const next: CandidateLoadingSet = new Set(set);
      next.add(cacheKey);
      return next;
    });

    const requestPromise = (async () => {
      try {
        const diffResult = await this.api.getCandidateDiff(spaceId, candId, branch);
        const parsedFiles = hydrateCandidateDiffRecords(diffResult);

        this.materializedDiffs.update((map) => {
          const next: CandidateDiffCacheMap = new Map(map);
          next.delete(cacheKey);
          next.set(cacheKey, {
            candidateId: candId,
            baseBranch: branch,
            files: parsedFiles,
            expiresAt: this.nextExpiry(),
          });
          while (next.size > this.maxCachedDiffs) {
            const oldestKey = next.keys().next().value;
            if (oldestKey === undefined) break;
            next.delete(oldestKey);
          }
          return next;
        });

        return parsedFiles;
      } finally {
        this.inFlightDiffs.delete(cacheKey);
        this.loadingCandidateDiffs.update((set) => {
          const next: CandidateLoadingSet = new Set(set);
          next.delete(cacheKey);
          return next;
        });
      }
    })();

    this.inFlightDiffs.set(cacheKey, requestPromise);
    return requestPromise;
  }

  public async fetchStatus(baseBranch?: string): Promise<WorkbenchStatus> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const branch = baseBranch ?? this.baseRef();
    const status = await this.api.getStatus(spaceId, branch);
    if (status.baseBranch) {
      this.activeBranch.set(status.baseBranch);
      this.baseRef.set(status.baseBranch);
    }
    if (Array.isArray(status.branches) && status.branches.length > 0) {
      this.branches.set(status.branches);
    }
    this.previewCandidateId.set(
      status.isPreview && status.previewCandidateId ? status.previewCandidateId : null
    );
    return status;
  }

  public async fetchTree(ref?: string, baseBranch?: string): Promise<WorkbenchEntry[]> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const targetRef = ref ?? this.effectiveRef();
    const branch = baseBranch ?? this.baseRef();
    const entries = await this.api.getTree(spaceId, targetRef, branch);
    this.entries.set(entries);
    return entries;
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
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const branch = (baseBranch ?? this.baseRef() ?? 'main').trim();
    const cacheKey = this.makeFileCacheKey(path, ref, branch);
    const now = Temporal.Now.instant();
    this.evictExpiredDiffs(now);

    const existing = this.materializedFiles().get(cacheKey);
    if (existing && isBeforeExpiry(now, existing.expiresAt)) {
      this.materializedFiles.update((map) => {
        const next: FilePreviewCacheMap = new Map(map);
        next.delete(cacheKey);
        next.set(cacheKey, { ...existing, expiresAt: this.nextExpiry(now) });
        return next;
      });
      return existing.preview;
    }

    const inFlight = this.inFlightFiles.get(cacheKey);
    if (inFlight) {
      return inFlight;
    }

    const requestPromise = (async () => {
      try {
        const preview = await this.api.getFilePreview(spaceId, path, ref, branch);
        const maxFiles = this.maxCachedDiffs * 4;
        this.materializedFiles.update((map) => {
          const next: FilePreviewCacheMap = new Map(map);
          next.delete(cacheKey);
          next.set(cacheKey, {
            preview,
            expiresAt: this.nextExpiry(),
          });
          while (next.size > maxFiles) {
            const oldestKey = next.keys().next().value;
            if (oldestKey === undefined) break;
            next.delete(oldestKey);
          }
          return next;
        });
        return preview;
      } catch (error) {
        console.error(
          `[WorkbenchService] Failed to load file preview for ${path} at ref ${ref}`,
          error
        );
        throw error;
      } finally {
        this.inFlightFiles.delete(cacheKey);
      }
    })();

    this.inFlightFiles.set(cacheKey, requestPromise);
    return requestPromise;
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