import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
} from '@angular/core';
import { ActivatedRoute, Router } from '@angular/router';
import { ChangeBlock, FileChangeRecord } from '@org/core-file-utils';
import {
  CreateChatInput,
  ThinkStateScaffoldSpec,
} from '@org/llm-domain-thinkspace';
import {
  CreateSourceRootInput,
  DEFAULT_SOURCE_ROOT_ID,
  SourceRoot,
  WorkbenchStatus,
  normalizeCandidateId,
  normalizeSourceRootId,
  resolveParentBaselineRef,
} from '@org/llm-domain-workbench';
import {
  WorkbenchService,
  WorkbenchUiSettingsService,
} from '@org/llm-state-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  FileViewerComponent,
  FileViewerMode,
  PinnedWorkbenchFile,
  loadUiPreferences,
  makePinnedFileKey,
  patchUiPreferences,
} from '@org/core-ui';
import {
  WorkbenchEmptyGuideComponent,
  WorkbenchGuideMode,
} from '@org/llm-ui-guides';
import {
  OrganizerInspectThinkStateEvent,
  OrganizerSaveThinkStateEvent,
  OrganizerStartChatOnRootEvent,
  OrganizerUpdateRootEvent,
  WorkbenchBatchFileSelection,
  WorkbenchHistoryComponent,
  WorkbenchHistoryEntry,
  WorkbenchOpenEntry,
  WorkbenchOpenFlowsComponent,
  WorkbenchOpenResolveEvent,
  WorkbenchOrganizerComponent,
  WorkbenchProposalMetadata,
  WorkbenchRootBarComponent,
  WorkbenchSidebarTab,
  WorkbenchTreeComponent,
  WorkbenchTreePinToggleEvent,
  buildWorkbenchHistoryEntries,
  buildWorkbenchOpenEntries,
  extractBranchLabelFromCandidateId,
} from '@org/llm-ui-workbench';
import {
  canNavigateWithRouter,
  queryParamSignal,
  resolveActiveLeafRoute,
} from '../query-param-signal';
import {
  WORKBENCH_SHELL_BRIDGE,
  WorkbenchReviewDecisionRequest,
} from '../workbench-shell.bridge';

export type { WorkbenchReviewDecisionRequest };

export interface WorkbenchTabView {
  key: string;
  path: string;
  ref: string;
  fileName: string;
  refBadge: string | null;
  isActive: boolean;
  isPinned: boolean;
}

export type PinnedWorkbenchTabView = WorkbenchTabView;

function parseSidebarTab(raw: string | null): WorkbenchSidebarTab {
  return raw === 'history' || raw === 'open' || raw === 'organize' ? raw : 'files';
}

function parseFullScreenParam(raw: string | null): '1' | null {
  return raw === '1' || raw === 'true' ? '1' : null;
}

function parseViewerModeParam(raw: string | null): FileViewerMode | null {
  return raw === 'preview' || raw === 'new' || raw === 'split' ? raw : null;
}

function extractFileName(path: string): string {
  const clean = path.trim();
  const idx = clean.lastIndexOf('/');
  return idx === -1 ? clean : clean.slice(idx + 1);
}

function makeSpaceRootPinBucketKey(spaceId: string, rootId: string): string {
  const normRoot = normalizeSourceRootId(rootId);
  return normRoot === DEFAULT_SOURCE_ROOT_ID ? spaceId : `${spaceId}::${normRoot}`;
}

@Component({
  selector: 'feature-workbench',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    WorkbenchRootBarComponent,
    WorkbenchOrganizerComponent,
    WorkbenchTreeComponent,
    WorkbenchHistoryComponent,
    WorkbenchOpenFlowsComponent,
    WorkbenchEmptyGuideComponent,
    FileViewerComponent,
  ],
  templateUrl: './workbench-viewer.component.html',
  host: { class: 'block h-full w-full overflow-hidden' },
})
export class WorkbenchViewerComponent {
  private router = inject(Router, { optional: true });
  private route = inject(ActivatedRoute, { optional: true });
  private shellBridge = inject(WORKBENCH_SHELL_BRIDGE, { optional: true });

  public workspace = inject(ThinkspaceStateService);
  public workbench = inject(WorkbenchService);
  public workbenchUiSettings = inject(WorkbenchUiSettingsService);

  public initialFilePath = input<string | null>(null);
  public initialRef = input<string | null>(null);
  public initialSourceRoot = input<string | null>(null);
  public initialTab = input<WorkbenchSidebarTab | null>(null);
  public proposalMetadata = input<ReadonlyMap<string, WorkbenchProposalMetadata> | null>(null);
  public reviewableCandidateIds = input<ReadonlyArray<string>>([]);

  public backToChatRequested = output<void>();
  public reviewDecisionRequested = output<WorkbenchReviewDecisionRequest>();
  public startChatRequested = output<CreateChatInput>();

  public status = signal<WorkbenchStatus | null>(null);
  public includeRejectedHistory = signal<boolean>(false);
  public expandedBatchRef = signal<string | null>(null);
  public isLoadingTree = signal<boolean>(false);
  public treeError = signal<string | null>(null);
  public baselineContent = signal<string | null>(null);
  public isOrganizerBusy = signal<boolean>(false);
  public organizerError = signal<string | null>(null);
  public guideOverrideMode = signal<WorkbenchGuideMode | null>(null);
  private pinnedBySpace = signal<Record<string, PinnedWorkbenchFile[]>>(
    loadUiPreferences().workbench.pinnedFilesBySpace
  );

  public activeTab = queryParamSignal<WorkbenchSidebarTab>('tab', {
    defaultValue: 'files',
    parse: parseSidebarTab,
    replaceUrl: true,
  });
  private urlRoot = queryParamSignal<string | null>('root', {
    defaultValue: null,
    replaceUrl: true,
    onExternalChange: (nextRoot) => {
      const norm = normalizeSourceRootId(nextRoot);
      if (norm !== this.activeSourceRoot()) {
        this.workbench.setSourceRoot?.(norm);
        void this.refreshWorkbench('main');
      }
    },
  });
  private urlRef = queryParamSignal<string | null>('ref', {
    defaultValue: null,
    replaceUrl: true,
    onExternalChange: (nextRef) => {
      if (nextRef && nextRef !== this.activeRef()) {
        this.workbench.setRef(nextRef);
        void this.workbench.fetchTree(nextRef, this.workbench.baseRef()).catch(() => []);
      }
    },
  });
  private urlFile = queryParamSignal<string | null>('file', {
    defaultValue: null,
    replaceUrl: false,
    onExternalChange: (nextFile) => {
      if (nextFile && nextFile !== this.workbench.selectedFilePath()) {
        void this.openFile(nextFile, this.urlRef() || undefined, { syncUrl: false });
      } else if (!nextFile) {
        this.openFileNonce++;
        this.workbench.selectedFilePath.set(null);
        this.baselineContent.set(null);
      }
    },
  });
  private urlFull = queryParamSignal<'1' | null>('full', {
    defaultValue: null,
    parse: parseFullScreenParam,
    replaceUrl: true,
  });
  public viewerMode = queryParamSignal<FileViewerMode | null>('mode', {
    defaultValue: null,
    parse: parseViewerModeParam,
    replaceUrl: true,
  });

  public isFullScreen = computed<boolean>(() => this.urlFull() === '1');

  public roots = computed<ReadonlyArray<SourceRoot>>(() => {
    const list = this.workbench.roots?.();
    return list && list.length > 0
      ? list
      : [{ id: DEFAULT_SOURCE_ROOT_ID, name: 'Main', thinkStates: [] }];
  });

  public activeSourceRoot = computed<string>(() =>
    normalizeSourceRootId(this.workbench.activeSourceRoot?.() ?? DEFAULT_SOURCE_ROOT_ID)
  );

  public activeSpaceLabel = computed<string>(() => {
    const spaceId = this.workspace.activeSpaceId() || '';
    if (!spaceId) return '';
    const matched = this.workspace.spaces?.()?.find((s) => s.id === spaceId);
    return matched?.name || spaceId;
  });

  public isWorkbenchEmpty = computed<boolean>(
    () =>
      !this.isLoadingTree() &&
      !this.treeError() &&
      this.workbench.entries().length === 0
  );

  public workbenchGuideMode = computed<WorkbenchGuideMode>(() => {
    const override = this.guideOverrideMode();
    if (override !== null) {
      return override;
    }
    return this.workbenchUiSettings.showEmptyGuide() ? 'full' : 'minimal';
  });

  public availableThinkStates = computed<ReadonlyArray<string>>(() => {
    const supported = this.workspace.supportedThinkStates?.() ?? [];
    if (supported.length > 0) {
      return supported;
    }
    return ['concept', 'golang', 'typescript'];
  });

  public activeScaffoldSpec = computed<ThinkStateScaffoldSpec | null>(
    () => this.workspace.activeScaffoldSpec?.() ?? null
  );

  private lastLoadedCoordKey = '';
  private refreshNonce = 0;
  private openFileNonce = 0;

  private effectiveProposalMetadata = computed(
    () => this.proposalMetadata() ?? this.shellBridge?.proposalMetadata() ?? null
  );
  private effectiveReviewableIds = computed(() => {
    const direct = this.reviewableCandidateIds();
    return direct.length > 0 ? direct : (this.shellBridge?.reviewableCandidateIds() ?? []);
  });

  public activeRef = computed<string>(() => this.workbench.effectiveRef());

  public pinnedFilesForSpace = computed<PinnedWorkbenchFile[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    if (!spaceId) return [];
    const bucketKey = makeSpaceRootPinBucketKey(spaceId, this.activeSourceRoot());
    return this.pinnedBySpace()[bucketKey] ?? [];
  });

  public pinnedPathsForActiveRef = computed<ReadonlySet<string>>(() => {
    const curRef = this.activeRef() || 'main';
    const set = new Set<string>();
    for (const item of this.pinnedFilesForSpace()) {
      if ((item.ref || 'main') === curRef) {
        set.add(item.path);
      }
    }
    return set;
  });

  public isSelectedFilePinned = computed<boolean>(() => {
    const selected = this.workbench.selectedFilePath();
    if (!selected) return false;
    const key = makePinnedFileKey(selected, this.activeRef());
    return this.pinnedFilesForSpace().some(
      (p) => makePinnedFileKey(p.path, p.ref) === key
    );
  });

  public pinnedTabs = computed<WorkbenchTabView[]>(() => {
    const selected = this.workbench.selectedFilePath();
    const curRef = this.activeRef() || 'main';
    const baseBranch = this.workbench.baseRef() || 'main';

    return this.pinnedFilesForSpace().map((item) => {
      const ref = item.ref || baseBranch;
      const isNonBase = ref !== baseBranch && ref !== 'main';
      return {
        key: makePinnedFileKey(item.path, ref),
        path: item.path,
        ref,
        fileName: extractFileName(item.path),
        refBadge: isNonBase ? extractBranchLabelFromCandidateId(ref) : null,
        isActive: selected === item.path && curRef === ref,
        isPinned: true,
      };
    });
  });

  public openTabs = computed<WorkbenchTabView[]>(() => {
    const pinned = this.pinnedTabs();
    const selected = this.workbench.selectedFilePath();
    if (!selected) {
      return pinned;
    }

    const curRef = this.activeRef() || 'main';
    const activeKey = makePinnedFileKey(selected, curRef);
    if (pinned.some((t) => t.key === activeKey)) {
      return pinned;
    }

    const baseBranch = this.workbench.baseRef() || 'main';
    const isNonBase = curRef !== baseBranch && curRef !== 'main';
    const transientTab: WorkbenchTabView = {
      key: activeKey,
      path: selected,
      ref: curRef,
      fileName: extractFileName(selected),
      refBadge: isNonBase ? extractBranchLabelFromCandidateId(curRef) : null,
      isActive: true,
      isPinned: false,
    };

    return [...pinned, transientTab];
  });

  public isCandidateRefActive = computed<boolean>(() => {
    const ref = this.activeRef();
    return ref.startsWith('candidate/') || ref.startsWith('proposal-');
  });

  public historyEntries = computed<WorkbenchHistoryEntry[]>(() =>
    buildWorkbenchHistoryEntries({
      proposals: this.status()?.proposals ?? [],
      proposalMetadata: this.effectiveProposalMetadata(),
      includeRejected: this.includeRejectedHistory(),
    })
  );

  public openEntries = computed<WorkbenchOpenEntry[]>(() =>
    buildWorkbenchOpenEntries({
      activeCandidates: this.status()?.activeCandidates ?? [],
      proposalMetadata: this.effectiveProposalMetadata(),
      reviewableCandidateIds: this.effectiveReviewableIds(),
    })
  );

  public filesByRef = computed<ReadonlyMap<string, FileChangeRecord[]>>(() => {
    this.workbench.materializedDiffs();
    const base = this.workbench.baseRef();
    const map = new Map<string, FileChangeRecord[]>();
    const collect = (ref: string) => {
      const cached = this.workbench.getCachedCandidateDiff(ref, base);
      if (cached) map.set(ref, cached);
    };
    for (const entry of this.historyEntries()) {
      collect(entry.ref);
      for (const alt of entry.alternatives) collect(alt.ref);
    }
    for (const entry of this.openEntries()) collect(entry.ref);
    return map;
  });

  public loadingRefs = computed<ReadonlySet<string>>(() => {
    const base = this.workbench.baseRef();
    const set = new Set<string>();
    for (const entry of this.historyEntries()) {
      if (this.workbench.isCandidateDiffLoading?.(entry.ref, base)) set.add(entry.ref);
      for (const alt of entry.alternatives) {
        if (this.workbench.isCandidateDiffLoading?.(alt.ref, base)) set.add(alt.ref);
      }
    }
    return set;
  });

  public candidateChangesByPath = computed<ReadonlyMap<string, FileChangeRecord>>(() => {
    if (!this.isCandidateRefActive()) return new Map();
    this.workbench.materializedDiffs();
    const records = this.workbench.getCachedCandidateDiff(
      this.activeRef(),
      this.workbench.baseRef()
    );
    const map = new Map<string, FileChangeRecord>();
    for (const rec of records ?? []) map.set(rec.path, rec);
    return map;
  });

  public selectedChangeRecord = computed<FileChangeRecord | null>(() => {
    const path = this.workbench.selectedFilePath();
    return path ? (this.candidateChangesByPath().get(path) ?? null) : null;
  });

  public selectedBlocks = computed<ChangeBlock[]>(
    () => this.selectedChangeRecord()?.blocks ?? []
  );

  constructor() {
    effect(() => {
      const spaceId = this.workspace.activeSpaceId();
      const chatId = this.workspace.activeChatId() || '';
      if (!spaceId) return;
      const coordKey = `${spaceId}:${chatId}`;
      if (this.lastLoadedCoordKey === coordKey) return;
      this.lastLoadedCoordKey = coordKey;
      untracked(() => {
        this.guideOverrideMode.set(null);
        this.pinnedBySpace.set(loadUiPreferences().workbench.pinnedFilesBySpace);

        const desiredTab = this.initialTab();
        if (desiredTab && !this.readQueryParam('tab')) {
          this.activeTab.set(desiredTab, { syncUrl: false });
        }

        const requestedRoot = this.urlRoot() || this.initialSourceRoot();
        if (requestedRoot) {
          this.workbench.setSourceRoot?.(normalizeSourceRootId(requestedRoot));
        }

        void this.workbench.fetchRoots?.(spaceId);
        void this.refreshWorkbench(
          this.urlRef() || this.initialRef() || undefined,
          this.urlFile() || this.initialFilePath() || undefined
        );
      });
    });

    effect(() => {
      const targetTab = this.initialTab();
      if (!targetTab || !this.workspace.activeSpaceId()) return;
      untracked(() => {
        if (this.activeTab() !== targetTab) {
          this.activeTab.set(targetTab, { replaceUrl: true });
        }
      });
    });

    effect(() => {
      const targetRoot = this.initialSourceRoot();
      const targetFile = this.initialFilePath();
      const targetRef = this.initialRef();
      if (!this.workspace.activeSpaceId()) return;

      untracked(() => {
        if (targetRoot && normalizeSourceRootId(targetRoot) !== this.activeSourceRoot()) {
          this.workbench.setSourceRoot?.(normalizeSourceRootId(targetRoot));
          void this.refreshWorkbench(targetRef || 'main', targetFile || undefined);
          return;
        }
        if (targetFile && this.workbench.selectedFilePath() !== targetFile) {
          void this.openFile(targetFile, targetRef || undefined, { syncUrl: false });
        }
      });
    });
  }

  public onWorkbenchGuideDismissed(): void {
    this.guideOverrideMode.set('minimal');
  }

  public onWorkbenchGuideDontShowAgain(): void {
    this.workbenchUiSettings.setShowEmptyGuide(false);
    this.guideOverrideMode.set('minimal');
  }

  public onShowWorkbenchGuideRequested(): void {
    this.guideOverrideMode.set('full');
  }

  public onReturnToChatFromGuide(): void {
    this.backToChatRequested.emit();
    this.shellBridge?.returnToChat();
  }

  private readQueryParam(key: string): string | null {
    return (
      this.route?.snapshot?.queryParamMap?.get(key) ??
      this.router?.routerState?.snapshot?.root?.queryParamMap?.get(key) ??
      null
    );
  }

  private commitWorkbenchUrl(
    params: {
      tab?: WorkbenchSidebarTab;
      root?: string | null;
      ref?: string | null;
      file?: string | null;
      full?: '1' | null;
      mode?: FileViewerMode | null;
    },
    replaceUrl: boolean
  ): void {
    const nextTab = params.tab ?? this.activeTab();
    const curRoot = this.activeSourceRoot();
    const nextRoot =
      params.root !== undefined
        ? params.root
        : curRoot !== DEFAULT_SOURCE_ROOT_ID
          ? curRoot
          : null;
    const nextRef = params.ref !== undefined ? params.ref : this.activeRef();
    const nextFile =
      params.file !== undefined ? params.file : this.workbench.selectedFilePath();
    const nextFull = params.full !== undefined ? params.full : this.urlFull();
    const nextMode = params.mode !== undefined ? params.mode : this.viewerMode();

    this.activeTab.set(nextTab, { syncUrl: false });
    this.urlRoot.set(nextRoot, { syncUrl: false });
    this.urlRef.set(nextRef, { syncUrl: false });
    this.urlFile.set(nextFile, { syncUrl: false });
    this.urlFull.set(nextFull, { syncUrl: false });
    this.viewerMode.set(nextMode, { syncUrl: false });

    if (!canNavigateWithRouter(this.router)) return;
    if (
      (this.readQueryParam('tab') || null) === (nextTab || null) &&
      (this.readQueryParam('root') || null) === (nextRoot || null) &&
      (this.readQueryParam('ref') || null) === (nextRef || null) &&
      (this.readQueryParam('file') || null) === (nextFile || null) &&
      (this.readQueryParam('full') || null) === (nextFull || null) &&
      (this.readQueryParam('mode') || null) === (nextMode || null)
    ) {
      return;
    }

    const queryParams: Record<string, string | null> = {
      tab: nextTab,
      ref: nextRef || null,
      file: nextFile || null,
    };
    if (nextRoot || this.readQueryParam('root') !== null) {
      queryParams['root'] = nextRoot;
    }
    if (nextFull || this.readQueryParam('full') !== null) {
      queryParams['full'] = nextFull;
    }
    if (nextMode || this.readQueryParam('mode') !== null) {
      queryParams['mode'] = nextMode;
    }

    void this.router.navigate([], {
      relativeTo: resolveActiveLeafRoute(this.router, this.route),
      queryParams,
      queryParamsHandling: 'merge',
      replaceUrl,
    });
  }

  public onSourceRootSelected(rootId: string): void {
    const norm = normalizeSourceRootId(rootId);
    if (norm === this.activeSourceRoot()) {
      return;
    }
    this.guideOverrideMode.set(null);
    this.workbench.setSourceRoot?.(norm);
    this.expandedBatchRef.set(null);
    this.commitWorkbenchUrl(
      {
        root: norm === DEFAULT_SOURCE_ROOT_ID ? null : norm,
        ref: 'main',
        file: null,
      },
      true
    );
    void this.refreshWorkbench('main');
  }

  public toggleOrganizeTab(): void {
    const next: WorkbenchSidebarTab =
      this.activeTab() === 'organize' ? 'files' : 'organize';
    this.organizerError.set(null);
    this.selectTab(next);
  }

  public onSidebarTreeFileSelected(path: string): void {
    if (this.activeTab() === 'organize') {
      this.activeTab.set('files', { syncUrl: false });
    }
    void this.openFile(path);
  }

  public async onCreateRootRequested(input: CreateSourceRootInput): Promise<void> {
    if (!this.workbench.createRoot) return;
    this.isOrganizerBusy.set(true);
    this.organizerError.set(null);
    try {
      const created = await this.workbench.createRoot(input);
      this.workbench.setSourceRoot?.(created.id);
      await this.refreshWorkbench(created.defaultBranch || 'main');
    } catch (err) {
      this.organizerError.set(
        err instanceof Error ? err.message : 'Failed to create source root.'
      );
    } finally {
      this.isOrganizerBusy.set(false);
    }
  }

  public async onUpdateRootRequested(ev: OrganizerUpdateRootEvent): Promise<void> {
    if (!this.workbench.updateRoot) return;
    this.isOrganizerBusy.set(true);
    this.organizerError.set(null);
    try {
      await this.workbench.updateRoot(ev.rootId, ev.patch);
    } catch (err) {
      this.organizerError.set(
        err instanceof Error ? err.message : 'Failed to update source root.'
      );
    } finally {
      this.isOrganizerBusy.set(false);
    }
  }

  public async onInspectThinkStateRequested(
    ev: OrganizerInspectThinkStateEvent
  ): Promise<void> {
    this.organizerError.set(null);
    await this.workspace.loadScaffoldSpec?.(
      ev.thinkState,
      this.workspace.activeSpaceId() || undefined,
      ev.sourceRoot
    );
  }

  public async onSaveThinkStateRequested(ev: OrganizerSaveThinkStateEvent): Promise<void> {
    if (!this.workspace.saveScaffoldConfig) return;
    this.isOrganizerBusy.set(true);
    this.organizerError.set(null);
    try {
      await this.workspace.saveScaffoldConfig(ev.thinkState, ev.request);
      await this.workbench.fetchRoots?.();
    } catch (err) {
      this.organizerError.set(
        err instanceof Error ? err.message : 'Failed to save ThinkState configuration.'
      );
    } finally {
      this.isOrganizerBusy.set(false);
    }
  }

  public onBrowseRootFromOrganizer(rootId: string): void {
    const norm = normalizeSourceRootId(rootId);
    if (norm !== this.activeSourceRoot()) {
      this.workbench.setSourceRoot?.(norm);
      void this.refreshWorkbench('main');
    }
    this.selectTab('files');
  }

  public onStartChatOnRootRequested(ev: OrganizerStartChatOnRootEvent): void {
    const req: CreateChatInput = {
      sourceRoot: ev.sourceRoot,
      ...(ev.thinkState ? { activeThinkState: ev.thinkState } : {}),
    };
    this.startChatRequested.emit(req);
    this.shellBridge?.startChatFromWorkbench?.(req);
  }

  private updateSpacePins(
    updater: (current: PinnedWorkbenchFile[]) => PinnedWorkbenchFile[]
  ): PinnedWorkbenchFile[] {
    const spaceId = this.workspace.activeSpaceId();
    if (!spaceId) return [];
    const bucketKey = makeSpaceRootPinBucketKey(spaceId, this.activeSourceRoot());

    const saved = patchUiPreferences((cur) => {
      const existing = cur.workbench.pinnedFilesBySpace[bucketKey] ?? [];
      return {
        ...cur,
        workbench: {
          ...cur.workbench,
          pinnedFilesBySpace: {
            ...cur.workbench.pinnedFilesBySpace,
            [bucketKey]: updater(existing),
          },
        },
      };
    });

    this.pinnedBySpace.set(saved.workbench.pinnedFilesBySpace);
    return saved.workbench.pinnedFilesBySpace[bucketKey] ?? [];
  }

  public pinFile(path: string, explicitRef?: string): void {
    const cleanPath = path.trim();
    if (!cleanPath) return;
    const ref = (explicitRef || this.activeRef() || 'main').trim() || 'main';
    const key = makePinnedFileKey(cleanPath, ref);

    this.updateSpacePins((current) => {
      if (current.some((p) => makePinnedFileKey(p.path, p.ref) === key)) {
        return current;
      }
      return [...current, { path: cleanPath, ref }];
    });
  }

  public unpinFile(path: string, explicitRef?: string): void {
    const cleanPath = path.trim();
    if (!cleanPath) return;
    const ref = (explicitRef || this.activeRef() || 'main').trim() || 'main';
    const key = makePinnedFileKey(cleanPath, ref);
    const before = this.pinnedFilesForSpace();
    const removedIdx = before.findIndex((p) => makePinnedFileKey(p.path, p.ref) === key);

    const remaining = this.updateSpacePins((current) =>
      current.filter((p) => makePinnedFileKey(p.path, p.ref) !== key)
    );

    const wasActive =
      this.workbench.selectedFilePath() === cleanPath &&
      (this.activeRef() || 'main') === ref;

    if (wasActive) {
      if (remaining.length > 0) {
        const nextIdx = Math.min(Math.max(0, removedIdx), remaining.length - 1);
        const nextTab = remaining[nextIdx];
        void this.activateTabFile(nextTab.path, nextTab.ref);
      } else {
        this.clearSelectedFile();
      }
    }
  }

  public pinTab(event: MouseEvent, tab: WorkbenchTabView): void {
    event.stopPropagation();
    this.pinFile(tab.path, tab.ref);
  }

  public closeTab(event: MouseEvent, tab: WorkbenchTabView): void {
    event.stopPropagation();
    if (tab.isPinned) {
      this.unpinFile(tab.path, tab.ref);
      return;
    }

    const pinned = this.pinnedFilesForSpace();
    if (pinned.length > 0) {
      const fallback = pinned[pinned.length - 1];
      void this.activateTabFile(fallback.path, fallback.ref);
    } else {
      this.clearSelectedFile();
    }
  }

  public onTreeFilePinToggled(ev: WorkbenchTreePinToggleEvent): void {
    const ref = this.activeRef() || 'main';
    if (ev.pinned) {
      this.pinFile(ev.path, ref);
      void this.openFile(ev.path, ref);
    } else {
      this.unpinFile(ev.path, ref);
    }
  }

  public activateTab(tab: WorkbenchTabView): void {
    void this.activateTabFile(tab.path, tab.ref);
  }

  private async activateTabFile(path: string, ref: string): Promise<void> {
    const nextTab: WorkbenchSidebarTab = ref.startsWith('proposal-')
      ? 'history'
      : ref.startsWith('candidate/')
        ? 'open'
        : 'files';

    if (this.activeRef() !== ref) {
      this.workbench.setRef(ref);
      void this.workbench.fetchTree(ref, this.workbench.baseRef()).catch(() => []);
      if (ref.startsWith('proposal-') || ref.startsWith('candidate/')) {
        this.expandedBatchRef.set(ref);
        void this.workbench
          .materializeCandidateDiff(ref, this.workbench.baseRef())
          .catch(() => []);
      }
    }

    if (this.activeTab() !== nextTab) {
      this.activeTab.set(nextTab, { syncUrl: false });
    }

    await this.openFile(path, ref);
  }

  public onFullScreenChange(full: boolean): void {
    this.commitWorkbenchUrl({ full: full ? '1' : null }, true);
  }

  public onViewerModeChange(mode: FileViewerMode): void {
    this.commitWorkbenchUrl({ mode }, true);
  }

  public selectTab(tab: WorkbenchSidebarTab): void {
    let nextRef = this.activeRef();
    if (tab === 'files') {
      const base = this.workbench.baseRef() || 'main';
      nextRef = base;
      if (this.activeRef() !== base) {
        this.workbench.setRef(base);
        void this.workbench.fetchTree(base, base).catch(() => []);
      }
    }
    this.commitWorkbenchUrl({ tab, ref: nextRef }, true);
  }

  public toggleIncludeRejected(): void {
    this.includeRejectedHistory.update((v) => !v);
  }

  public async toggleBatchExpanded(ref: string): Promise<void> {
    if (this.expandedBatchRef() === ref) {
      this.expandedBatchRef.set(null);
      return;
    }
    this.expandedBatchRef.set(ref);
    this.workbench.setRef(ref);
    const files = await this.workbench
      .materializeCandidateDiff(ref, this.workbench.baseRef())
      .catch(() => []);
    if (files.length > 0 && this.expandedBatchRef() === ref) {
      await this.openFile(files[0].path, ref);
    }
  }

  public async onAlternativeToggled(ref: string): Promise<void> {
    await this.workbench
      .materializeCandidateDiff(ref, this.workbench.baseRef())
      .catch(() => []);
  }

  public onBatchFileSelected(sel: WorkbenchBatchFileSelection): void {
    void this.openFile(sel.path, sel.ref);
  }

  public async onResolveOpenEntry(ev: WorkbenchOpenResolveEvent): Promise<void> {
    if (!ev.entry.hasActiveReviewGate) return;
    const decision: WorkbenchReviewDecisionRequest = {
      selectedBranch: ev.accepted ? ev.entry.ref : '',
      accepted: ev.accepted,
      reason: ev.accepted
        ? 'Accepted from Workbench Open Flows'
        : 'Rejected from Workbench Open Flows',
    };
    this.reviewDecisionRequested.emit(decision);
    this.shellBridge?.submitReviewDecision(decision);
    await this.refreshWorkbench(this.workbench.baseRef() || 'main');
  }

  public async refreshWorkbench(overrideRef?: string, autoSelectPath?: string): Promise<void> {
    const spaceId = this.workspace.activeSpaceId();
    if (!spaceId) return;
    const reqNonce = ++this.refreshNonce;
    this.isLoadingTree.set(true);
    this.treeError.set(null);

    try {
      const st = await this.workbench.fetchStatus().catch(() => null);
      if (reqNonce !== this.refreshNonce) return;
      if (st) this.status.set(st);

      const firstPinned = !autoSelectPath ? this.pinnedFilesForSpace()[0] : undefined;
      const targetRef =
        overrideRef || firstPinned?.ref || this.workbench.effectiveRef();
      if (overrideRef || firstPinned?.ref) {
        this.workbench.setRef(targetRef);
        const hasExplicitTab = Boolean(this.readQueryParam('tab')) || this.activeTab() === 'organize';
        if (targetRef.startsWith('proposal-')) {
          if (!hasExplicitTab) this.activeTab.set('history', { syncUrl: false });
          this.expandedBatchRef.set(targetRef);
        } else if (targetRef.startsWith('candidate/')) {
          if (!hasExplicitTab) this.activeTab.set('open', { syncUrl: false });
          this.expandedBatchRef.set(targetRef);
        }
      }

      const entries = await this.workbench.fetchTree(targetRef, this.workbench.baseRef());
      if (reqNonce !== this.refreshNonce) return;

      console.info(
        `[WorkbenchViewer] Loaded ${entries.length} tree entries for space=${spaceId} root=${this.activeSourceRoot()} ref=${targetRef}`
      );

      if (targetRef.startsWith('candidate/') || targetRef.startsWith('proposal-')) {
        await this.workbench
          .materializeCandidateDiff(targetRef, this.workbench.baseRef())
          .catch(() => []);
        if (reqNonce !== this.refreshNonce) return;
      }

      if (this.activeTab() === 'organize' && !autoSelectPath) {
        return;
      }

      const pathToOpen =
        autoSelectPath ||
        this.workbench.selectedFilePath() ||
        firstPinned?.path ||
        entries.find((e) => !e.isDir && e.path.endsWith('.md'))?.path ||
        entries.find((e) => !e.isDir)?.path ||
        null;

      if (
        pathToOpen &&
        (Boolean(autoSelectPath) ||
          Boolean(firstPinned) ||
          entries.some((e) => !e.isDir && e.path === pathToOpen))
      ) {
        await this.openFile(pathToOpen, targetRef, {
          replaceUrl: true,
          preserveViewerMode: true,
        });
      }
    } catch {
      if (reqNonce === this.refreshNonce) {
        this.treeError.set('Unable to load workbench files for this space.');
      }
    } finally {
      if (reqNonce === this.refreshNonce) {
        this.isLoadingTree.set(false);
      }
    }
  }

  public async openFile(
    path: string,
    explicitRef?: string,
    options?: { syncUrl?: boolean; replaceUrl?: boolean; preserveViewerMode?: boolean }
  ): Promise<void> {
    const reqNonce = ++this.openFileNonce;
    const ref = explicitRef || this.activeRef();
    const baseBranch = this.workbench.baseRef() || 'main';
    const isSameFile = this.workbench.selectedFilePath() === path;
    this.baselineContent.set(null);

    if (explicitRef && this.workbench.effectiveRef() !== explicitRef) {
      this.workbench.setRef(explicitRef);
    }

    const nextMode =
      options?.preserveViewerMode || isSameFile ? this.viewerMode() : null;

    if (options?.syncUrl !== false) {
      this.commitWorkbenchUrl(
        { ref, file: path, mode: nextMode },
        Boolean(options?.replaceUrl)
      );
    }

    try {
      await this.workbench.selectFile(path, ref, baseBranch);
      if (reqNonce !== this.openFileNonce) return;

      if (ref.startsWith('candidate/') || ref.startsWith('proposal-')) {
        const normRef = normalizeCandidateId(ref);
        const cached = this.workbench.getCachedCandidateDiff(normRef, baseBranch);
        const chg = cached?.find((r) => r.path === path);
        if (!chg || chg.status !== 'added') {
          const parentRef = resolveParentBaselineRef({ ref, baseRef: baseBranch }, baseBranch);
          const basePath = chg?.oldPath || path;
          const basePreview = await this.workbench
            .inspectFile(basePath, parentRef, baseBranch)
            .catch(() => null);
          if (reqNonce === this.openFileNonce && this.workbench.selectedFilePath() === path) {
            this.baselineContent.set(basePreview ? basePreview.content : null);
          }
        }
      }
    } catch {
      // Error is captured on workbench.fileError signal
    }
  }

  public clearSelectedFile(): void {
    this.openFileNonce++;
    this.workbench.selectedFilePath.set(null);
    this.baselineContent.set(null);
    this.commitWorkbenchUrl({ file: null, full: null, mode: null }, true);
  }
}