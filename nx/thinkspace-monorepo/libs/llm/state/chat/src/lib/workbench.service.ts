import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import { FileChangeRecord, parseUnifiedDiffFiles } from '@org/core-file-utils';
import { ThinkspaceStateService } from './thinkspace-state.service';

export const DEFAULT_CANDIDATE_DIFF_TTL_MS = 10 * 60 * 1000;
export const MAX_CACHED_CANDIDATE_DIFFS = 25;

export interface WorkbenchEntry {
  path: string;
  name: string;
  isDir: boolean;
  sizeBytes?: number;
  ref?: string;
}

export interface WorkbenchProposal {
  candidateId: string;
  status: string;
  commitSha: string;
  message: string;
}

export interface WorkbenchStatus {
  baseBranch: string;
  currentRef: string;
  isPreview: boolean;
  previewCandidateId: string;
  branches: string[];
  activeCandidates: string[];
  proposals?: WorkbenchProposal[];
  heads?: Record<string, string>;
}

export interface WorkbenchFilePreview {
  path: string;
  ref: string;
  content: string;
  sizeBytes: number;
  truncated: boolean;
  isBinary: boolean;
  language: string;
}

export interface WorkbenchCandidateDiffResponse {
  candidate_id?: string;
  candidateId?: string;
  base_branch?: string;
  baseBranch?: string;
  diff: string;
  files?: Array<{
    path: string;
    old_path?: string;
    oldPath?: string;
    status: string;
    additions: number;
    deletions: number;
  }>;
}

export interface CachedCandidateDiff {
  candidateId: string;
  baseBranch: string;
  files: FileChangeRecord[];
  expiresAt: number;
}

export interface CachedFilePreview {
  preview: WorkbenchFilePreview;
  expiresAt: number;
}

export function normalizeCandidateId(raw: string): string {
  let trimmed = raw.trim();
  if (trimmed.startsWith('refs/heads/')) trimmed = trimmed.slice('refs/heads/'.length);
  if (trimmed.startsWith('refs/tags/')) trimmed = trimmed.slice('refs/tags/'.length);
  if (trimmed.startsWith('candidate/')) trimmed = trimmed.slice('candidate/'.length);
  if (trimmed.startsWith('proposal-')) trimmed = trimmed.slice('proposal-'.length);
  return trimmed.trim();
}

@Injectable({ providedIn: 'root' })
export class WorkbenchService {
  private httpClient = inject(HttpClient);
  private thinkspace = inject(ThinkspaceStateService);

  private diffTtlMs = DEFAULT_CANDIDATE_DIFF_TTL_MS;
  private maxCachedDiffs = MAX_CACHED_CANDIDATE_DIFFS;
  private inFlightDiffs = new Map<string, Promise<FileChangeRecord[]>>();
  private inFlightFiles = new Map<string, Promise<WorkbenchFilePreview>>();

  public activeBranch = signal<string>('main');
  public branches = signal<string[]>(['main']);
  public baseRef = signal<string>('main');
  public selectedRef = signal<string>('');
  public previewCandidateId = signal<string | null>(null);

  public currentDirectory = signal<string>('');
  public entries = signal<WorkbenchEntry[]>([]);

  public selectedFilePath = signal<string | null>(null);
  public fileContent = signal<string>('');
  public filePreview = signal<WorkbenchFilePreview | null>(null);
  public isLoadingFile = signal<boolean>(false);
  public fileError = signal<string | null>(null);

  public materializedDiffs = signal<Map<string, CachedCandidateDiff>>(new Map());
  public materializedFiles = signal(new Map<string, CachedFilePreview>());
  public loadingCandidateDiffs = signal<Set<string>>(new Set());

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
    if (!entry || Date.now() >= entry.expiresAt) {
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
    if (!entry || Date.now() >= entry.expiresAt) {
      return null;
    }
    return entry.preview;
  }

  public evictExpiredDiffs(now = Date.now()): void {
    const currentDiffs = this.materializedDiffs();
    let diffsMutated = false;
    const nextDiffs = new Map<string, CachedCandidateDiff>();
    for (const [k, v] of currentDiffs.entries()) {
      if (now < v.expiresAt) {
        nextDiffs.set(k, v);
      } else {
        diffsMutated = true;
      }
    }
    if (diffsMutated) {
      this.materializedDiffs.set(nextDiffs);
    }

    const currentFiles = this.materializedFiles();
    let filesMutated = false;
    const nextFiles = new Map<string, CachedFilePreview>();
    for (const [k, v] of currentFiles.entries()) {
      if (now < v.expiresAt) {
        nextFiles.set(k, v);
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
    const now = Date.now();

    this.evictExpiredDiffs(now);

    const existing = this.materializedDiffs().get(cacheKey);
    if (existing && now < existing.expiresAt) {
      this.materializedDiffs.update((map) => {
        const next = new Map(map);
        next.delete(cacheKey);
        next.set(cacheKey, {
          ...existing,
          expiresAt: now + this.diffTtlMs,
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
      const next = new Set(set);
      next.add(cacheKey);
      return next;
    });

    const requestPromise = (async () => {
      try {
        const params = new HttpParams()
          .set('base_branch', branch)
          .set('candidate_id', candId);
        const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/diff`;

        const resp = await firstValueFrom(
          this.httpClient.get<WorkbenchCandidateDiffResponse>(url, { params })
        );
        const parsedFiles = parseUnifiedDiffFiles(resp?.diff || '');
        const completedAt = Date.now();

        this.materializedDiffs.update((map) => {
          const next = new Map(map);
          next.delete(cacheKey);
          next.set(cacheKey, {
            candidateId: candId,
            baseBranch: branch,
            files: parsedFiles,
            expiresAt: completedAt + this.diffTtlMs,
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
          const next = new Set(set);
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
    const params = new HttpParams().set('base_branch', branch);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/status`;

    const status = await firstValueFrom(this.httpClient.get<WorkbenchStatus>(url, { params }));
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
    const params = new HttpParams().set('base_branch', branch).set('ref', targetRef);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/tree`;

    const entries = await firstValueFrom(this.httpClient.get<WorkbenchEntry[]>(url, { params }));
    this.entries.set(entries);
    return entries;
  }

  public async selectFile(path: string, ref?: string): Promise<string> {
    const targetRef = ref ?? this.effectiveRef();
    this.selectedRef.set(targetRef);
    this.selectedFilePath.set(path);
    this.fileError.set(null);
    this.isLoadingFile.set(true);

    try {
      const preview = await this.inspectFile(path, targetRef);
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

  public async inspectCandidateFile(candidateId: string, path: string): Promise<string> {
    this.selectedRef.set(candidateId);
    return this.selectFile(path, candidateId);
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
    const now = Date.now();
    this.evictExpiredDiffs(now);

    const existing = this.materializedFiles().get(cacheKey);
    if (existing && now < existing.expiresAt) {
      this.materializedFiles.update((map) => {
        const next = new Map(map);
        next.delete(cacheKey);
        next.set(cacheKey, { ...existing, expiresAt: now + this.diffTtlMs });
        return next;
      });
      return existing.preview;
    }

    const inFlight = this.inFlightFiles.get(cacheKey);
    if (inFlight) {
      return inFlight;
    }

    const params = new HttpParams()
      .set('base_branch', branch)
      .set('ref', ref)
      .set('path', path);
    const url = `/api/spaces/${encodeURIComponent(spaceId)}/workbench/file`;

    const requestPromise = (async () => {
      try {
        const preview = await firstValueFrom(
          this.httpClient.get<WorkbenchFilePreview>(url, { params })
        );
        const maxFiles = this.maxCachedDiffs * 4;
        this.materializedFiles.update((map) => {
          const next = new Map(map);
          next.delete(cacheKey);
          next.set(cacheKey, {
            preview,
            expiresAt: Date.now() + this.diffTtlMs,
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

  public async getFileContent(path: string, ref: string): Promise<string> {
    const preview = await this.inspectFile(path, ref);
    return preview.content;
  }
}