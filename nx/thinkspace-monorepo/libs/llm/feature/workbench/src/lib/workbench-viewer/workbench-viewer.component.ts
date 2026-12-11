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
import { ChangeBlock, FileChangeRecord } from '@org/core-file-utils';
import {
  WorkbenchStatus,
  normalizeCandidateId,
  resolveParentBaselineRef,
} from '@org/llm-domain-workbench';
import {
  WorkbenchService,
} from '@org/llm-state-workbench';
import {
  ThinkspaceStateService,
} from '@org/llm-state-thinkspace'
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

export interface WorkbenchReviewDecisionRequest {
  selectedBranch: string;
  accepted: boolean;
  reason: string;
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
  public workspace = inject(ThinkspaceStateService);
  public workbench = inject(WorkbenchService);

  public initialFilePath = input<string | null>(null);
  public initialRef = input<string | null>(null);
  public proposalMetadata = input<ReadonlyMap<string, WorkbenchProposalMetadata> | null>(null);
  public reviewableCandidateIds = input<ReadonlyArray<string>>([]);

  public backToChatRequested = output<void>();
  public reviewDecisionRequested = output<WorkbenchReviewDecisionRequest>();

  public status = signal<WorkbenchStatus | null>(null);
  public activeTab = signal<WorkbenchSidebarTab>('files');
  public includeRejectedHistory = signal<boolean>(false);
  public expandedBatchRef = signal<string | null>(null);

  public isLoadingTree = signal<boolean>(false);
  public treeError = signal<string | null>(null);
  public baselineContent = signal<string | null>(null);

  private lastLoadedSpaceKey = '';
  private refreshNonce = 0;
  private openFileNonce = 0;

  public activeRef = computed<string>(() => this.workbench.effectiveRef());

  public isCandidateRefActive = computed<boolean>(() => {
    const ref = this.activeRef();
    return ref.startsWith('candidate/') || ref.startsWith('proposal-');
  });

  public historyEntries = computed<WorkbenchHistoryEntry[]>(() =>
    buildWorkbenchHistoryEntries({
      proposals: this.status()?.proposals ?? [],
      proposalMetadata: this.proposalMetadata(),
      includeRejected: this.includeRejectedHistory(),
    })
  );

  public openEntries = computed<WorkbenchOpenEntry[]>(() =>
    buildWorkbenchOpenEntries({
      activeCandidates: this.status()?.activeCandidates ?? [],
      proposalMetadata: this.proposalMetadata(),
      reviewableCandidateIds: this.reviewableCandidateIds(),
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
      for (const alt of entry.alternatives) {
        collect(alt.ref);
      }
    }
    for (const entry of this.openEntries()) {
      collect(entry.ref);
    }
    return map;
  });

  public loadingRefs = computed<ReadonlySet<string>>(() => {
    const base = this.workbench.baseRef();
    const set = new Set<string>();
    const check = (ref: string) => {
      if (this.workbench.isCandidateDiffLoading?.(ref, base)) {
        set.add(ref);
      }
    };
    for (const entry of this.historyEntries()) {
      check(entry.ref);
      for (const alt of entry.alternatives) {
        check(alt.ref);
      }
    }
    return set;
  });

  public candidateChangesByPath = computed<ReadonlyMap<string, FileChangeRecord>>(() => {
    if (!this.isCandidateRefActive()) {
      return new Map();
    }
    this.workbench.materializedDiffs();
    const records = this.workbench.getCachedCandidateDiff(
      this.activeRef(),
      this.workbench.baseRef()
    );
    const map = new Map<string, FileChangeRecord>();
    for (const rec of records ?? []) {
      map.set(rec.path, rec);
    }
    return map;
  });

  public selectedChangeRecord = computed<FileChangeRecord | null>(() => {
    const path = this.workbench.selectedFilePath();
    if (!path) return null;
    return this.candidateChangesByPath().get(path) ?? null;
  });

  public selectedBlocks = computed<ChangeBlock[]>(
    () => this.selectedChangeRecord()?.blocks ?? []
  );

  constructor() {
    effect(() => {
      const spaceId = this.workspace.activeSpaceId();
      if (!spaceId) return;

      if (this.lastLoadedSpaceKey !== spaceId) {
        this.lastLoadedSpaceKey = spaceId;
        untracked(() => {
          void this.refreshWorkbench(
            this.initialRef() || undefined,
            this.initialFilePath() || undefined
          );
        });
      }
    });

    effect(() => {
      const targetFile = this.initialFilePath();
      const targetRef = this.initialRef();
      if (!targetFile || !this.workspace.activeSpaceId()) return;

      untracked(() => {
        if (targetRef?.startsWith('proposal-')) {
          this.activeTab.set('history');
          this.expandedBatchRef.set(targetRef);
          void this.workbench
            .materializeCandidateDiff(targetRef, this.workbench.baseRef())
            .catch(() => []);
        } else if (targetRef?.startsWith('candidate/')) {
          this.activeTab.set('open');
          this.expandedBatchRef.set(targetRef);
          void this.workbench
            .materializeCandidateDiff(targetRef, this.workbench.baseRef())
            .catch(() => []);
        }
        void this.openFile(targetFile, targetRef || undefined);
      });
    });
  }

  public selectTab(tab: WorkbenchSidebarTab): void {
    this.activeTab.set(tab);
    if (tab === 'files') {
      const base = this.workbench.baseRef() || 'main';
      if (this.activeRef() !== base) {
        this.workbench.setRef(base);
        void this.workbench.fetchTree(base, base).catch(() => []);
      }
    }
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
    if (!ev.entry.hasActiveReviewGate) {
      return;
    }
    this.reviewDecisionRequested.emit({
      selectedBranch: ev.accepted ? ev.entry.ref : '',
      accepted: ev.accepted,
      reason: ev.accepted
        ? 'Accepted from Workbench Open Flows'
        : 'Rejected from Workbench Open Flows',
    });
    await this.refreshWorkbench(this.workbench.baseRef() || 'main');
  }

  public async refreshWorkbench(overrideRef?: string, autoSelectPath?: string): Promise<void> {
    if (!this.workspace.activeSpaceId()) return;
    const reqNonce = ++this.refreshNonce;
    this.isLoadingTree.set(true);
    this.treeError.set(null);

    try {
      const st = await this.workbench.fetchStatus().catch(() => null);
      if (reqNonce !== this.refreshNonce) return;
      if (st) {
        this.status.set(st);
      }

      const targetRef = overrideRef || this.workbench.effectiveRef();
      if (overrideRef) {
        this.workbench.setRef(overrideRef);
        if (overrideRef.startsWith('proposal-')) {
          this.activeTab.set('history');
          this.expandedBatchRef.set(overrideRef);
        } else if (overrideRef.startsWith('candidate/')) {
          this.activeTab.set('open');
          this.expandedBatchRef.set(overrideRef);
        }
      }

      const entries = await this.workbench.fetchTree(targetRef, this.workbench.baseRef());
      if (reqNonce !== this.refreshNonce) return;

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

      if (pathToOpen && entries.some((e) => !e.isDir && e.path === pathToOpen)) {
        await this.openFile(pathToOpen, targetRef);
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

  public async openFile(path: string, explicitRef?: string): Promise<void> {
    const reqNonce = ++this.openFileNonce;
    const ref = explicitRef || this.activeRef();
    const baseBranch = this.workbench.baseRef() || 'main';
    this.baselineContent.set(null);

    try {
      await this.workbench.selectFile(path, ref, baseBranch);
      if (reqNonce !== this.openFileNonce) {
        return;
      }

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
  }
}