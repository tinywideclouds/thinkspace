import {
  Component,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { ChangeBlock, FileChangeRecord } from '@org/core-file-utils';
import {
  ThinkspaceStateService,
  WorkbenchService,
  WorkbenchStatus,
  normalizeCandidateId,
} from '@org/llm-state-chat';
import { FileViewerComponent } from '@org/core-ui';
import { resolveParentBaselineRef } from '@org/core-ui-graph';
import { WorkbenchTreeComponent } from '@org/llm-ui-workbench';

export interface WorkbenchRefOption {
  ref: string;
  label: string;
  isCandidate: boolean;
}

@Component({
  selector: 'feature-workbench',
  standalone: true,
  imports: [CommonModule, WorkbenchTreeComponent, FileViewerComponent],
  templateUrl: './workbench-viewer.component.html',
  host: { class: 'block h-full w-full overflow-hidden' },
})
export class WorkbenchViewerComponent {
  public workspace = inject(ThinkspaceStateService);
  public workbench = inject(WorkbenchService);

  public initialFilePath = input<string | null>(null);
  public initialRef = input<string | null>(null);

  public backToChatRequested = output<void>();

  public status = signal<WorkbenchStatus | null>(null);
  public isLoadingTree = signal<boolean>(false);
  public treeError = signal<string | null>(null);
  public baselineContent = signal<string | null>(null);

  private lastLoadedSpaceKey = '';

  public refOptions = computed<WorkbenchRefOption[]>(() => {
    const st = this.status();
    const branches = st?.branches?.length ? st.branches : this.workbench.branches();
    const options: WorkbenchRefOption[] = [];
    const seen = new Set<string>();

    for (const br of branches) {
      if (!br || seen.has(br)) continue;
      seen.add(br);
      options.push({ ref: br, label: `🌿 ${br}`, isCandidate: false });
    }

    for (const cand of st?.activeCandidates ?? []) {
      const ref = cand.startsWith('candidate/') ? cand : `candidate/${cand}`;
      if (seen.has(ref)) continue;
      seen.add(ref);
      options.push({ ref, label: `🧪 ${ref}`, isCandidate: true });
    }

    for (const prop of st?.proposals ?? []) {
      if (!prop.candidateId) continue;
      const ref =
        prop.status === 'rejected'
          ? `proposal-${normalizeCandidateId(prop.candidateId)}`
          : `candidate/${normalizeCandidateId(prop.candidateId)}`;
      if (seen.has(ref)) continue;
      seen.add(ref);
      options.push({
        ref,
        label: `📋 ${ref} (${prop.status})`,
        isCandidate: true,
      });
    }

    return options;
  });

  public activeRef = computed<string>(() => this.workbench.effectiveRef());

  public isCandidateRefActive = computed<boolean>(() => {
    const ref = this.activeRef();
    return ref.startsWith('candidate/') || ref.startsWith('proposal-');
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
        void this.openFile(targetFile, targetRef || undefined);
      });
    });
  }

  public async refreshWorkbench(overrideRef?: string, autoSelectPath?: string): Promise<void> {
    if (!this.workspace.activeSpaceId()) return;
    this.isLoadingTree.set(true);
    this.treeError.set(null);

    try {
      const st = await this.workbench.fetchStatus().catch(() => null);
      if (st) {
        this.status.set(st);
      }

      const targetRef = overrideRef || this.workbench.effectiveRef();
      if (overrideRef) {
        this.workbench.setRef(overrideRef);
      }

      const entries = await this.workbench.fetchTree(targetRef, this.workbench.baseRef());

      if (targetRef.startsWith('candidate/') || targetRef.startsWith('proposal-')) {
        await this.workbench
          .materializeCandidateDiff(targetRef, this.workbench.baseRef())
          .catch(() => []);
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
      this.treeError.set('Unable to load workbench files for this space.');
    } finally {
      this.isLoadingTree.set(false);
    }
  }

  public async onRefChanged(event: Event): Promise<void> {
    const nextRef = (event.target as HTMLSelectElement).value;
    if (!nextRef) return;
    this.workbench.setRef(nextRef);
    await this.refreshWorkbench(nextRef);
  }

  public async openFile(path: string, explicitRef?: string): Promise<void> {
    const ref = explicitRef || this.activeRef();
    const baseBranch = this.workbench.baseRef() || 'main';
    this.baselineContent.set(null);

    try {
      await this.workbench.selectFile(path, ref, baseBranch);

      if (ref.startsWith('candidate/') || ref.startsWith('proposal-')) {
        const chg = this.candidateChangesByPath().get(path);
        if (!chg || chg.status !== 'added') {
          const parentRef = resolveParentBaselineRef({ ref, baseRef: baseBranch }, baseBranch);
          const basePath = chg?.oldPath || path;
          const basePreview = await this.workbench
            .inspectFile(basePath, parentRef, baseBranch)
            .catch(() => null);
          if (this.workbench.selectedFilePath() === path) {
            this.baselineContent.set(basePreview ? basePreview.content : null);
          }
        }
      }
    } catch {
      // Error is captured on workbench.fileError signal
    }
  }

  public clearSelectedFile(): void {
    this.workbench.selectedFilePath.set(null);
    this.baselineContent.set(null);
  }
}