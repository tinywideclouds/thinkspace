import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { FileChangeRecord } from '@org/core-file-utils';
import {
  CreateSourceRootInput,
  DEFAULT_SOURCE_ROOT_ID,
  SourceRoot,
  UpdateSourceRootInput,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchStatus,
  PipeWorkbenchResult,
  PipeWorkbenchRequest,
  hydrateCandidateDiffRecords,
  normalizeCandidateId,
  normalizeSourceRootId,
} from '@org/llm-domain-workbench';
import { WorkbenchApiService } from '@org/llm-data-access-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';

export const DEFAULT_CANDIDATE_DIFF_TTL_MS = 10 * 60 * 1000;
export const MAX_CACHED_CANDIDATE_DIFFS = 25;

export interface CachedCandidateDiff {
  sourceRoot: string;
  candidateId: string;
  baseBranch: string;
  files: FileChangeRecord[];
  expiresAt: Temporal.Instant;
}

export interface CachedFilePreview {
  sourceRoot: string;
  preview: WorkbenchFilePreview;
  expiresAt: Temporal.Instant;
}

export type CandidateDiffCacheMap = Map<string, CachedCandidateDiff>;
export type FilePreviewCacheMap = Map<string, CachedFilePreview>;
export type CandidateLoadingSet = Set<string>;

const DEFAULT_MAIN_ROOT: SourceRoot = {
  id: DEFAULT_SOURCE_ROOT_ID,
  name: 'Main',
  thinkStates: [],
};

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
  private fetchRootsNonce = 0;

  public roots = signal<SourceRoot[]>([DEFAULT_MAIN_ROOT]);
  public activeSourceRoot = signal<string>(DEFAULT_SOURCE_ROOT_ID);

  public activeRoot = computed<SourceRoot>(() => {
    const activeId = normalizeSourceRootId(this.activeSourceRoot());
    return (
      this.roots().find((r) => normalizeSourceRootId(r.id) === activeId) ?? {
        id: activeId,
        name: activeId === DEFAULT_SOURCE_ROOT_ID ? 'Main' : activeId,
        thinkStates: [],
      }
    );
  });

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

  public isPiping = signal<boolean>(false);

  private lastTrackedSpaceId: string | null = null;
  private lastTrackedChatId: string | null = null;

  constructor() {
    effect(() => {
      const spaceId = this.thinkspace.activeSpaceId();
      const chatId = this.thinkspace.activeChatId();
      const chatRoot = normalizeSourceRootId(
        this.thinkspace.activeChatSourceRoot?.() ?? DEFAULT_SOURCE_ROOT_ID
      );

      untracked(() => {
        const spaceChanged = spaceId !== this.lastTrackedSpaceId;
        const chatChanged = chatId !== this.lastTrackedChatId;
        this.lastTrackedSpaceId = spaceId;
        this.lastTrackedChatId = chatId;

        if (spaceChanged) {
          this.roots.set([DEFAULT_MAIN_ROOT]);
          this.activeSourceRoot.set(chatRoot);
          this.reset();
        } else if (chatChanged) {
          this.activeSourceRoot.set(chatRoot);
          this.reset();
        } else if (
          this.activeSourceRoot() !== chatRoot &&
          !this.selectedFilePath() &&
          this.entries().length === 0
        ) {
          this.activeSourceRoot.set(chatRoot);
        }
      });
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
    this.clearRootViewState();
    this.inFlightDiffs.clear();
    this.inFlightFiles.clear();
    this.materializedDiffs.set(new Map());
    this.materializedFiles.set(new Map());
    this.loadingCandidateDiffs.set(new Set());
  }

  private clearRootViewState(): void {
    this.activeBranch.set('main');
    this.branches.set(['main']);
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
  }

  public setSourceRoot(rootId: string): void {
    const nextRoot = normalizeSourceRootId(rootId);
    if (this.activeSourceRoot() === nextRoot) {
      return;
    }
    this.activeSourceRoot.set(nextRoot);
    this.clearRootViewState();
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

  private resolveTargetRoot(explicitRoot?: string): string {
    return normalizeSourceRootId(explicitRoot ?? this.activeSourceRoot());
  }

  private apiRootArg(explicitRoot?: string): string | undefined {
    const resolved = this.resolveTargetRoot(explicitRoot);
    if (explicitRoot !== undefined) {
      return resolved;
    }
    return resolved === DEFAULT_SOURCE_ROOT_ID ? undefined : resolved;
  }

  private nextExpiry(fromInstant: Temporal.Instant = Temporal.Now.instant()): Temporal.Instant {
    return fromInstant.add({ milliseconds: this.diffTtlMs });
  }

  private makeDiffCacheKey(
    candidateIdOrRef: string,
    baseBranch?: string,
    sourceRoot?: string
  ): string {
    const root = this.resolveTargetRoot(sourceRoot);
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const candId = normalizeCandidateId(candidateIdOrRef);
    return `${root}:${branch}:${candId}`;
  }

  private makeFileCacheKey(
    path: string,
    ref: string,
    baseBranch?: string,
    sourceRoot?: string
  ): string {
    const root = this.resolveTargetRoot(sourceRoot);
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const normRef = normalizeCandidateId(ref) || ref.trim() || branch;
    return `${root}:${branch}:${normRef}:${path}`;
  }

  public async fetchRoots(spaceId?: string): Promise<SourceRoot[]> {
    const targetSpace = spaceId || this.thinkspace.activeSpaceId();
    if (!targetSpace) {
      return this.roots();
    }
    if (typeof this.api.getRoots !== 'function') {
      return this.roots();
    }

    const reqNonce = ++this.fetchRootsNonce;
    try {
      const loaded = await this.api.getRoots(targetSpace);
      const effective = loaded.length > 0 ? loaded : [DEFAULT_MAIN_ROOT];
      if (reqNonce === this.fetchRootsNonce && this.thinkspace.activeSpaceId() === targetSpace) {
        this.roots.set(effective);
        const currentRoot = normalizeSourceRootId(this.activeSourceRoot());
        if (!effective.some((r) => normalizeSourceRootId(r.id) === currentRoot)) {
          this.activeSourceRoot.set(normalizeSourceRootId(effective[0].id));
        }
      }
      return effective;
    } catch (error) {
      console.error(`[WorkbenchService] Failed loading roots for space ${targetSpace}`, error);
      return this.roots();
    }
  }

  public async createRoot(
    input: CreateSourceRootInput,
    spaceId?: string
  ): Promise<SourceRoot> {
    const targetSpace = spaceId || this.thinkspace.activeSpaceId();
    if (!targetSpace) {
      throw new Error('No active space selected.');
    }
    const created = await this.api.createRoot(targetSpace, input);
    if (this.thinkspace.activeSpaceId() === targetSpace) {
      this.roots.update((curr) => {
        const exists = curr.some((r) => r.id === created.id);
        return exists
          ? curr.map((r) => (r.id === created.id ? created : r))
          : [...curr, created];
      });
    }
    return created;
  }

  public async updateRoot(
    rootId: string,
    input: UpdateSourceRootInput,
    spaceId?: string
  ): Promise<SourceRoot> {
    const targetSpace = spaceId || this.thinkspace.activeSpaceId();
    if (!targetSpace) {
      throw new Error('No active space selected.');
    }
    const updated = await this.api.updateRoot(targetSpace, rootId, input);
    if (this.thinkspace.activeSpaceId() === targetSpace) {
      this.roots.update((curr) => {
        const exists = curr.some((r) => r.id === updated.id);
        return exists
          ? curr.map((r) => (r.id === updated.id ? updated : r))
          : [...curr, updated];
      });
    }
    return updated;
  }

  public isCandidateDiffLoading(
    candidateIdOrRef: string,
    baseBranch?: string,
    sourceRoot?: string
  ): boolean {
    const key = this.makeDiffCacheKey(candidateIdOrRef, baseBranch, sourceRoot);
    return this.loadingCandidateDiffs().has(key);
  }

  public async pipeReferenceToWorkbench(
    input: Omit<PipeWorkbenchRequest, 'chatId' | 'sourceRoot'> & {
      chatId?: string | null;
      sourceRoot?: string;
    }
  ): Promise<PipeWorkbenchResult> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const effectiveChatId =
      input.chatId !== undefined ? input.chatId : this.thinkspace.activeChatId();
    const targetRoot = this.resolveTargetRoot(
      input.sourceRoot ?? this.thinkspace.activeChatSourceRoot?.()
    );

    this.isPiping.set(true);
    try {
      const result = await this.api.pipeToWorkbench(spaceId, {
        uri: input.uri,
        ...(input.command ? { command: input.command } : {}),
        ...(input.path ? { path: input.path } : {}),
        ...(targetRoot ? { sourceRoot: targetRoot } : {}),
        ...(effectiveChatId ? { chatId: effectiveChatId } : {}),
        ...(input.recordTurn !== undefined ? { recordTurn: input.recordTurn } : {}),
      });

      // Evict any cached preview for the destination path so opening it reads the new snapshot
      if (result.path) {
        const suffix = `:${result.path}`;
        this.materializedFiles.update((map) => {
          let mutated = false;
          const next: FilePreviewCacheMap = new Map();
          for (const [k, v] of map.entries()) {
            if (k.endsWith(suffix) && v.sourceRoot === result.sourceRoot) {
              mutated = true;
            } else {
              next.set(k, v);
            }
          }
          return mutated ? next : map;
        });
      }

      // Reset any stale commit-SHA ref back to the active base branch and refresh the tree immediately
      if (
        this.thinkspace.activeSpaceId() === spaceId &&
        this.resolveTargetRoot() === result.sourceRoot &&
        typeof this.api.getTree === 'function'
      ) {
        const liveBranch = this.baseRef() || this.activeBranch() || 'main';
        if (!this.isPreviewing()) {
          this.selectedRef.set(liveBranch);
        }
        await this.fetchTree(liveBranch, liveBranch, result.sourceRoot).catch(() => []);
      }

      return result;
    } finally {
      this.isPiping.set(false);
    }
  }

  public getCachedCandidateDiff(
    candidateIdOrRef: string,
    baseBranch?: string,
    sourceRoot?: string
  ): FileChangeRecord[] | null {
    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) return null;
    const key = this.makeDiffCacheKey(candId, baseBranch, sourceRoot);
    const entry = this.materializedDiffs().get(key);
    if (!entry || !isBeforeExpiry(Temporal.Now.instant(), entry.expiresAt)) {
      return null;
    }
    return entry.files;
  }

  public getCachedFilePreview(
    path: string,
    ref: string,
    baseBranch?: string,
    sourceRoot?: string
  ): WorkbenchFilePreview | null {
    if (!path || !ref) return null;
    const key = this.makeFileCacheKey(path, ref, baseBranch, sourceRoot);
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
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<FileChangeRecord[]> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) {
      return [];
    }

    const targetRoot = this.resolveTargetRoot(sourceRoot);
    const rootArg = this.apiRootArg(sourceRoot);
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const cacheKey = this.makeDiffCacheKey(candId, branch, targetRoot);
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
        const diffResult = rootArg
          ? await this.api.getCandidateDiff(spaceId, candId, branch, rootArg)
          : await this.api.getCandidateDiff(spaceId, candId, branch);
        const parsedFiles = hydrateCandidateDiffRecords(diffResult);

        this.materializedDiffs.update((map) => {
          const next: CandidateDiffCacheMap = new Map(map);
          next.delete(cacheKey);
          next.set(cacheKey, {
            sourceRoot: targetRoot,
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

  public async fetchStatus(baseBranch?: string, sourceRoot?: string): Promise<WorkbenchStatus> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const branch = baseBranch ?? this.baseRef();
    const targetRoot = this.resolveTargetRoot(sourceRoot);
    const rootArg = this.apiRootArg(sourceRoot);
    const status = rootArg
      ? await this.api.getStatus(spaceId, branch, rootArg)
      : await this.api.getStatus(spaceId, branch);

    if (this.resolveTargetRoot() === targetRoot) {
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
    }
    return status;
  }

  public async fetchTree(
    ref?: string,
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<WorkbenchEntry[]> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const targetRef = ref ?? this.effectiveRef();
    const branch = baseBranch ?? this.baseRef();
    const targetRoot = this.resolveTargetRoot(sourceRoot);
    const rootArg = this.apiRootArg(sourceRoot);
    const entries = rootArg
      ? await this.api.getTree(spaceId, targetRef, branch, rootArg)
      : await this.api.getTree(spaceId, targetRef, branch);

    if (this.resolveTargetRoot() === targetRoot) {
      this.entries.set(entries);
    }
    return entries;
  }

  public async selectFile(
    path: string,
    ref?: string,
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<string> {
    if (sourceRoot !== undefined) {
      this.setSourceRoot(sourceRoot);
    }
    const targetRoot = this.resolveTargetRoot(sourceRoot);
    const targetRef = ref ?? this.effectiveRef();
    const normalizedBase = baseBranch?.trim() || null;
    this.selectedRef.set(targetRef);
    this.selectedFileBaseRef.set(normalizedBase);
    this.selectedFilePath.set(path);
    this.fileError.set(null);
    this.isLoadingFile.set(true);

    try {
      const preview = await this.inspectFile(
        path,
        targetRef,
        normalizedBase ?? undefined,
        sourceRoot
      );
      if (this.selectedFilePath() === path && this.resolveTargetRoot() === targetRoot) {
        this.filePreview.set(preview);
        this.fileContent.set(preview.content);
      }
      return preview.content;
    } catch (error) {
      if (this.selectedFilePath() === path && this.resolveTargetRoot() === targetRoot) {
        this.fileError.set(`Failed to load ${path}`);
      }
      throw error;
    } finally {
      if (this.selectedFilePath() === path && this.resolveTargetRoot() === targetRoot) {
        this.isLoadingFile.set(false);
      }
    }
  }

  public async inspectCandidateFile(
    candidateId: string,
    path: string,
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<string> {
    if (sourceRoot !== undefined) {
      this.setSourceRoot(sourceRoot);
    }
    this.selectedRef.set(candidateId);
    return this.selectFile(path, candidateId, baseBranch, sourceRoot);
  }

  public async inspectFile(
    path: string,
    ref: string,
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<WorkbenchFilePreview> {
    const spaceId = this.thinkspace.activeSpaceId();
    if (!spaceId) {
      throw new Error('No active space selected.');
    }

    const targetRoot = this.resolveTargetRoot(sourceRoot);
    const rootArg = this.apiRootArg(sourceRoot);
    const branch = (baseBranch ?? this.baseRef() ?? 'main').trim();
    const cacheKey = this.makeFileCacheKey(path, ref, branch, targetRoot);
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
        const preview = rootArg
          ? await this.api.getFilePreview(spaceId, path, ref, branch, rootArg)
          : await this.api.getFilePreview(spaceId, path, ref, branch);
        const maxFiles = this.maxCachedDiffs * 4;
        this.materializedFiles.update((map) => {
          const next: FilePreviewCacheMap = new Map(map);
          next.delete(cacheKey);
          next.set(cacheKey, {
            sourceRoot: targetRoot,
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
          `[WorkbenchService] Failed to load file preview for ${path} at ref ${ref} (root=${targetRoot})`,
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
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<string> {
    const preview = await this.inspectFile(path, ref, baseBranch, sourceRoot);
    return preview.content;
  }
}