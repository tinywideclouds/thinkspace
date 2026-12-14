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
  WorkbenchStatus,
  normalizeCandidateId,
  resolveParentBaselineRef,
} from '@org/llm-domain-workbench';
import { WorkbenchService } from '@org/llm-state-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { FileViewerComponent } from '@org/core-ui';
import {
  WorkbenchBatchFileSelection,
  WorkbenchHistoryComponent,
  WorkbenchHistoryEntry,
  WorkbenchOpenEntry,
  WorkbenchOpenFlowsComponent,
  WorkbenchOpenResolveEvent,
  WorkbenchProposalMetadata,
  WorkbenchSidebarTab,
  WorkbenchTreeComponent,
  buildWorkbenchHistoryEntries,
  buildWorkbenchOpenEntries,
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

function parseSidebarTab(raw: string | null): WorkbenchSidebarTab {
  return raw === 'history' || raw === 'open' ? raw : 'files';
}

@Component({
  selector: 'feature-workbench',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    WorkbenchTreeComponent,
    WorkbenchHistoryComponent,
    WorkbenchOpenFlowsComponent,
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

  public initialFilePath = input<string | null>(null);
  public initialRef = input<string | null>(null);
  public proposalMetadata = input<ReadonlyMap<string, WorkbenchProposalMetadata> | null>(null);
  public reviewableCandidateIds = input<ReadonlyArray<string>>([]);

  public backToChatRequested = output<void>();
  public reviewDecisionRequested = output<WorkbenchReviewDecisionRequest>();

  public status = signal<WorkbenchStatus | null>(null);
  public includeRejectedHistory = signal<boolean>(false);
  public expandedBatchRef = signal<string | null>(null);
  public isLoadingTree = signal<boolean>(false);
  public treeError = signal<string | null>(null);
  public baselineContent = signal<string | null>(null);

  public activeTab = queryParamSignal<WorkbenchSidebarTab>('tab', {
    defaultValue: 'files',
    parse: parseSidebarTab,
    replaceUrl: true,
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
    // Keyed on both spaceId and chatId because WorkbenchService resets entries/selection
    // whenever activeSpaceId OR activeChatId changes.
    effect(() => {
      const spaceId = this.workspace.activeSpaceId();
      const chatId = this.workspace.activeChatId() || '';
      if (!spaceId) return;
      const coordKey = `${spaceId}:${chatId}`;
      if (this.lastLoadedCoordKey === coordKey) return;
      this.lastLoadedCoordKey = coordKey;
      untracked(() => {
        void this.refreshWorkbench(
          this.urlRef() || this.initialRef() || undefined,
          this.urlFile() || this.initialFilePath() || undefined
        );
      });
    });

    effect(() => {
      const targetFile = this.initialFilePath();
      const targetRef = this.initialRef();
      if (!targetFile || !this.workspace.activeSpaceId()) return;
      untracked(() => {
        if (this.workbench.selectedFilePath() === targetFile) return;
        void this.openFile(targetFile, targetRef || undefined, { syncUrl: false });
      });
    });
  }

  private readQueryParam(key: string): string | null {
    return (
      this.route?.snapshot?.queryParamMap?.get(key) ??
      this.router?.routerState?.snapshot?.root?.queryParamMap?.get(key) ??
      null
    );
  }

  private commitWorkbenchUrl(
    params: { tab?: WorkbenchSidebarTab; ref?: string | null; file?: string | null },
    replaceUrl: boolean
  ): void {
    const nextTab = params.tab ?? this.activeTab();
    const nextRef = params.ref !== undefined ? params.ref : this.activeRef();
    const nextFile =
      params.file !== undefined ? params.file : this.workbench.selectedFilePath();

    this.activeTab.set(nextTab, { syncUrl: false });
    this.urlRef.set(nextRef, { syncUrl: false });
    this.urlFile.set(nextFile, { syncUrl: false });

    if (!canNavigateWithRouter(this.router)) return;
    if (
      (this.readQueryParam('tab') || null) === (nextTab || null) &&
      (this.readQueryParam('ref') || null) === (nextRef || null) &&
      (this.readQueryParam('file') || null) === (nextFile || null)
    ) {
      return;
    }
    void this.router.navigate([], {
      relativeTo: resolveActiveLeafRoute(this.router, this.route),
      queryParams: { tab: nextTab, ref: nextRef || null, file: nextFile || null },
      queryParamsHandling: 'merge',
      replaceUrl,
    });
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

      const targetRef = overrideRef || this.workbench.effectiveRef();
      if (overrideRef) {
        this.workbench.setRef(overrideRef);
        const hasExplicitTab = Boolean(this.readQueryParam('tab'));
        if (overrideRef.startsWith('proposal-')) {
          if (!hasExplicitTab) this.activeTab.set('history', { syncUrl: false });
          this.expandedBatchRef.set(overrideRef);
        } else if (overrideRef.startsWith('candidate/')) {
          if (!hasExplicitTab) this.activeTab.set('open', { syncUrl: false });
          this.expandedBatchRef.set(overrideRef);
        }
      }

      const entries = await this.workbench.fetchTree(targetRef, this.workbench.baseRef());
      if (reqNonce !== this.refreshNonce) return;

      console.info(
        `[WorkbenchViewer] Loaded ${entries.length} tree entries for space=${spaceId} ref=${targetRef}`
      );

      if (targetRef.startsWith('candidate/') || targetRef.startsWith('proposal-')) {
        await this.workbench
          .materializeCandidateDiff(targetRef, this.workbench.baseRef())
          .catch(() => []);
        if (reqNonce !== this.refreshNonce) return;
      }

      const pathToOpen =
        autoSelectPath ||
        this.workbench.selectedFilePath() ||
        entries.find((e) => !e.isDir && e.path.endsWith('.md'))?.path ||
        entries.find((e) => !e.isDir)?.path ||
        null;

      if (
        pathToOpen &&
        (Boolean(autoSelectPath) || entries.some((e) => !e.isDir && e.path === pathToOpen))
      ) {
        await this.openFile(pathToOpen, targetRef, { replaceUrl: true });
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
    options?: { syncUrl?: boolean; replaceUrl?: boolean }
  ): Promise<void> {
    const reqNonce = ++this.openFileNonce;
    const ref = explicitRef || this.activeRef();
    const baseBranch = this.workbench.baseRef() || 'main';
    this.baselineContent.set(null);

    if (options?.syncUrl !== false) {
      this.commitWorkbenchUrl({ ref, file: path }, Boolean(options?.replaceUrl));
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
    this.commitWorkbenchUrl({ file: null }, true);
  }
}