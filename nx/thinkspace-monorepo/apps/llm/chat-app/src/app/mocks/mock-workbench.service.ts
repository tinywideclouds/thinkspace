import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import {
  ChangeBlock,
  FileChangeRecord,
  createFileChangeRecord,
} from '@org/core-file-utils';
import {
  CreateSourceRootInput,
  DEFAULT_SOURCE_ROOT_ID,
  SourceRoot,
  UpdateSourceRootInput,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchStatus,
  normalizeCandidateId,
  normalizeSourceRootId,
} from '@org/llm-domain-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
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

const MOCK_MAIN_ENTRIES: WorkbenchEntry[] = [
  { path: 'src', name: 'src', isDir: true, sourceRoot: 'main' },
  {
    path: 'src/main.go',
    name: 'main.go',
    isDir: false,
    sizeBytes: 240,
    ref: 'ref-123.go',
    sourceRoot: 'main',
  },
  {
    path: 'src/user.go',
    name: 'user.go',
    isDir: false,
    sizeBytes: 310,
    ref: 'ref-124.go',
    sourceRoot: 'main',
  },
];

const MOCK_NG_UI_ENTRIES: WorkbenchEntry[] = [
  { path: 'src', name: 'src', isDir: true, sourceRoot: 'ng-ui' },
  {
    path: 'src/app.component.ts',
    name: 'app.component.ts',
    isDir: false,
    sizeBytes: 218,
    ref: 'main',
    sourceRoot: 'ng-ui',
  },
  {
    path: 'package.json',
    name: 'package.json',
    isDir: false,
    sizeBytes: 145,
    ref: 'main',
    sourceRoot: 'ng-ui',
  },
];

const MOCK_EXTRA_FILES: Record<string, string> = {
  'ng-ui:src/app.component.ts':
    "import { Component, signal } from '@angular/core';\n\n@Component({\n  selector: 'app-root',\n  standalone: true,\n  template: `<h1>{{ title() }}</h1>`,\n})\nexport class AppComponent {\n  readonly title = signal('ThinkSpace Angular UI');\n}\n",
  'ng-ui:package.json':
    '{\n  "name": "@mock/ng-ui",\n  "version": "1.0.0",\n  "private": true\n}\n',
};

function defaultRootsForSpace(spaceId: string | null): SourceRoot[] {
  if (spaceId === 'project-beta') {
    return [
      {
        id: 'main',
        name: 'Main Docs',
        runtime: 'local',
        defaultBranch: 'main',
        thinkStates: ['concept'],
      },
    ];
  }
  return [
    {
      id: 'main',
      name: 'Go Backend (Main)',
      runtime: 'local',
      defaultBranch: 'main',
      thinkStates: ['golang'],
    },
    {
      id: 'ng-ui',
      name: 'Angular Frontend',
      runtime: 'container',
      repoUrl: 'https://github.com/org/ng-ui.git',
      defaultBranch: 'main',
      thinkStates: ['typescript', 'angular'],
    },
  ];
}

function defaultEntriesForRoot(rootId: string): WorkbenchEntry[] {
  const norm = normalizeSourceRootId(rootId);
  if (norm === 'ng-ui') {
    return MOCK_NG_UI_ENTRIES.map((e) => ({ ...e }));
  }
  return MOCK_MAIN_ENTRIES.map((e) => ({ ...e, sourceRoot: norm }));
}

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
  private readonly thinkspace = inject(ThinkspaceStateService, { optional: true });

  private diffTtlMs = DEFAULT_CANDIDATE_DIFF_TTL_MS;
  private maxCachedDiffs = MAX_CACHED_CANDIDATE_DIFFS;
  private readonly rootsBySpace = new Map<string, SourceRoot[]>();

  public roots = signal<SourceRoot[]>(defaultRootsForSpace('project-alpha'));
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
  public branches = signal<string[]>(['main', 'feature/auth']);
  public baseRef = signal<string>('main');
  public selectedRef = signal<string>('');
  public selectedFileBaseRef = signal<string | null>(null);
  public previewCandidateId = signal<string | null>(null);

  public currentDirectory = signal<string>('');
  public entries = signal<WorkbenchEntry[]>(defaultEntriesForRoot(DEFAULT_SOURCE_ROOT_ID));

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

  private lastSpaceId: string | null = null;
  private lastChatId: string | null = null;

  constructor() {
    if (this.thinkspace) {
      effect(() => {
        const spaceId = this.thinkspace?.activeSpaceId() ?? null;
        const chatId = this.thinkspace?.activeChatId() ?? null;
        const chatRoot = normalizeSourceRootId(
          this.thinkspace?.activeChatSourceRoot?.() ?? DEFAULT_SOURCE_ROOT_ID
        );

        untracked(() => {
          const spaceChanged = spaceId !== this.lastSpaceId;
          const chatChanged = chatId !== this.lastChatId;
          this.lastSpaceId = spaceId;
          this.lastChatId = chatId;

          if (spaceChanged && spaceId) {
            this.roots.set(this.ensureRootsForSpace(spaceId));
            this.activeSourceRoot.set(chatRoot);
            this.entries.set(defaultEntriesForRoot(chatRoot));
            this.selectedFilePath.set(null);
            this.fileContent.set('');
            this.filePreview.set(null);
          } else if (chatChanged) {
            this.setSourceRoot(chatRoot);
          }
        });
      });
    }
  }

  private ensureRootsForSpace(spaceId: string): SourceRoot[] {
    let existing = this.rootsBySpace.get(spaceId);
    if (!existing) {
      existing = defaultRootsForSpace(spaceId);
      this.rootsBySpace.set(spaceId, existing);
    }
    return existing.map((r) => ({ ...r, thinkStates: [...r.thinkStates] }));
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
    this.materializedDiffs.set(new Map());
    this.materializedFiles.set(new Map());
    this.loadingCandidateDiffs.set(new Set());
  }

  public setSourceRoot(rootId: string): void {
    const nextRoot = normalizeSourceRootId(rootId);
    if (this.activeSourceRoot() === nextRoot) {
      return;
    }
    this.activeSourceRoot.set(nextRoot);
    this.selectedFilePath.set(null);
    this.fileContent.set('');
    this.filePreview.set(null);
    this.fileError.set(null);
    this.entries.set(defaultEntriesForRoot(nextRoot));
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
    const targetSpace = spaceId || this.thinkspace?.activeSpaceId() || 'project-alpha';
    const loaded = this.ensureRootsForSpace(targetSpace);
    this.roots.set(loaded);
    return loaded;
  }

  public async createRoot(
    input: CreateSourceRootInput,
    spaceId?: string
  ): Promise<SourceRoot> {
    const targetSpace = spaceId || this.thinkspace?.activeSpaceId() || 'project-alpha';
    const id = normalizeSourceRootId(input.id);
    const created: SourceRoot = {
      id,
      name: (input.name || '').trim() || id,
      ...(input.runtime ? { runtime: input.runtime } : {}),
      ...(input.repoUrl?.trim() ? { repoUrl: input.repoUrl.trim() } : {}),
      defaultBranch: (input.defaultBranch || '').trim() || 'main',
      thinkStates: input.thinkStates ? [...input.thinkStates] : [],
    };
    const nextList = [
      ...this.ensureRootsForSpace(targetSpace).filter((r) => r.id !== id),
      created,
    ];
    this.rootsBySpace.set(targetSpace, nextList);
    this.roots.set(nextList);
    return created;
  }

  public async updateRoot(
    rootId: string,
    input: UpdateSourceRootInput,
    spaceId?: string
  ): Promise<SourceRoot> {
    const targetSpace = spaceId || this.thinkspace?.activeSpaceId() || 'project-alpha';
    const normId = normalizeSourceRootId(rootId);
    const current = this.ensureRootsForSpace(targetSpace);
    const existing = current.find((r) => r.id === normId) ?? {
      id: normId,
      name: normId,
      thinkStates: [],
    };

    const nextStates = input.replaceThinkStates
      ? [...(input.thinkStates ?? [])]
      : Array.from(new Set([...existing.thinkStates, ...(input.thinkStates ?? [])]));

    const updated: SourceRoot = {
      ...existing,
      ...(input.name !== undefined ? { name: input.name.trim() || normId } : {}),
      ...(input.runtime ? { runtime: input.runtime } : {}),
      ...(input.defaultBranch !== undefined
        ? { defaultBranch: input.defaultBranch.trim() || 'main' }
        : {}),
      thinkStates: nextStates,
    };

    const nextList = current.some((r) => r.id === normId)
      ? current.map((r) => (r.id === normId ? updated : r))
      : [...current, updated];
    this.rootsBySpace.set(targetSpace, nextList);
    this.roots.set(nextList);
    return updated;
  }

  public isCandidateDiffLoading(
    candidateIdOrRef: string,
    baseBranch?: string,
    sourceRoot?: string
  ): boolean {
    return this.loadingCandidateDiffs().has(
      this.makeDiffCacheKey(candidateIdOrRef, baseBranch, sourceRoot)
    );
  }

  public getCachedCandidateDiff(
    candidateIdOrRef: string,
    baseBranch?: string,
    sourceRoot?: string
  ): FileChangeRecord[] | null {
    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) return null;
    const entry = this.materializedDiffs().get(
      this.makeDiffCacheKey(candId, baseBranch, sourceRoot)
    );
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
    const entry = this.materializedFiles().get(
      this.makeFileCacheKey(path, ref, baseBranch, sourceRoot)
    );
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
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<FileChangeRecord[]> {
    const candId = normalizeCandidateId(candidateIdOrRef);
    if (!candId) return [];

    const targetRoot = this.resolveTargetRoot(sourceRoot);
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const cacheKey = this.makeDiffCacheKey(candId, branch, targetRoot);
    const cached = this.getCachedCandidateDiff(candId, branch, targetRoot);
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
          sourceRoot: targetRoot,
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

  public async fetchStatus(
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<WorkbenchStatus> {
    const branch = baseBranch ?? this.baseRef();
    const targetRoot = this.resolveTargetRoot(sourceRoot);
    return {
      sourceRoot: targetRoot,
      baseBranch: branch,
      currentRef: this.effectiveRef(),
      isPreview: this.isPreviewing(),
      previewCandidateId: this.previewCandidateId() ?? '',
      branches: this.branches(),
      activeCandidates: [],
    };
  }

  public async fetchTree(
    ref?: string,
    _baseBranch?: string,
    sourceRoot?: string
  ): Promise<WorkbenchEntry[]> {
    const targetRoot = this.resolveTargetRoot(sourceRoot);
    if (sourceRoot !== undefined) {
      this.setSourceRoot(targetRoot);
    }
    if (ref) {
      this.selectedRef.set(ref);
    }
    const entries = defaultEntriesForRoot(targetRoot);
    this.entries.set(entries);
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
    const targetRoot = this.resolveTargetRoot(sourceRoot);
    const cacheKey = this.makeFileCacheKey(path, ref, baseBranch, targetRoot);
    const cached = this.getCachedFilePreview(path, ref, baseBranch, targetRoot);
    if (cached) {
      return cached;
    }

    await new Promise((resolve) => setTimeout(resolve, 80));

    const files: Record<string, string> = {
      ...(mockGraphData.files ?? {}),
      ...MOCK_EXTRA_FILES,
    };
    const branch = (baseBranch || this.baseRef() || 'main').trim();
    const rawRefTrimmed = ref.trim();
    const isParentLookup = rawRefTrimmed.endsWith('~1') || rawRefTrimmed.endsWith('^1');
    const strippedRef = isParentLookup ? rawRefTrimmed.slice(0, -2) : rawRefTrimmed;
    const normRef = normalizeCandidateId(strippedRef) || strippedRef || branch;

    const rootScopedContent = files[`${targetRoot}:${path}`];
    const content = isParentLookup
      ? (rootScopedContent ??
        files[`${branch}:${path}`] ??
        files[`main:${path}`] ??
        files[path])
      : (rootScopedContent ??
        files[ref] ??
        files[`${normRef}:${path}`] ??
        files[`${branch}:${path}`] ??
        files[`main:${path}`] ??
        files[normRef] ??
        files[path]);

    if (content === undefined) {
      throw new Error(
        `[Mock] File "${path}" at ref "${ref}" (root="${targetRoot}") not found in mock files.`
      );
    }

    const preview: WorkbenchFilePreview = {
      sourceRoot: targetRoot,
      path,
      ref,
      content,
      sizeBytes: content.length,
      truncated: false,
      isBinary: false,
      language: path.endsWith('.go')
        ? 'go'
        : path.endsWith('.ts')
          ? 'typescript'
          : path.endsWith('.json')
            ? 'json'
            : 'text',
    };

    const entry: CachedFilePreview = {
      sourceRoot: targetRoot,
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
    baseBranch?: string,
    sourceRoot?: string
  ): Promise<string> {
    const preview = await this.inspectFile(path, ref, baseBranch, sourceRoot);
    return preview.content;
  }
}