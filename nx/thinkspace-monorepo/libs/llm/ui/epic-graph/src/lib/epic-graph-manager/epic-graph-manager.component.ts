import {
  Component,
  ElementRef,
  afterNextRender,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { ChangeBlock } from '@org/core-file-utils';
import { EpicGraphPlan, WorkPackage } from '@org/llm-core-facade';
import {
  CandidateDiffLookup,
  InspectedFileChange,
  WorkbenchFilePreview,
  WorkbenchService,
  normalizeCandidateId,
} from '@org/llm-state-chat';
import { FileViewerComponent } from '@org/llm-ui-core';
import { NodeInspectorFileRequest } from '@org/llm-ui-node-inspector';
import {
  EpicWaveLayoutResult,
  cloneEpicPlan,
  updateWorkPackageInPlan,
} from '../epic-graph.models';
import { EpicGraphComponent } from '../epic-graph/epic-graph.component';
import { WorkPackageInspectorComponent } from '../work-package-inspector/work-package-inspector.component';

export interface EpicPlanDecisionEvent {
  approved: boolean;
  tunedPlan: EpicGraphPlan;
  reason: string;
}

type HtmlContainerRef = ElementRef<HTMLElement>;

function resolveParentBaselineRef(req: NodeInspectorFileRequest, fallbackBranch: string): string {
  const trimmedRef = req.ref.trim();
  if (
    req.candidateId ||
    trimmedRef.startsWith('candidate/') ||
    trimmedRef.startsWith('proposal-')
  ) {
    return `${trimmedRef}~1`;
  }
  return req.baseRef || fallbackBranch || 'main';
}

@Component({
  selector: 'llm-epic-graph-manager',
  standalone: true,
  imports: [
    CommonModule,
    EpicGraphComponent,
    WorkPackageInspectorComponent,
    FileViewerComponent,
  ],
  templateUrl: './epic-graph-manager.component.html',
  host: {
    class: 'block w-full h-full relative overflow-hidden',
  },
})
export class EpicGraphManagerComponent {
  private workbench = inject(WorkbenchService);

  public plan = input.required<EpicGraphPlan>();
  public reviewPrompt = input<string>('');
  public editable = input<boolean>(false);
  public flowId = input<string | null>(null);
  public fileChanges = input<InspectedFileChange[]>([]);

  public planDecided = output<EpicPlanDecisionEvent>();
  public openExecutionTrace = output<string>();

  public viewportContainer = viewChild<HtmlContainerRef>('viewportContainer');
  public epicGraphView = viewChild<EpicGraphComponent>('epicGraphView');

  public workingPlan = signal<EpicGraphPlan>({ goal: '', invariants: '', packages: [] });
  public selectedPackageId = signal<string | null>(null);
  public reviewReason = signal<string>('');
  public latestLayout = signal<EpicWaveLayoutResult>({
    nodes: [],
    edges: [],
    lanes: [],
    bounds: null,
    hasCycle: false,
    unscheduledPackageIds: [],
    fileOverlaps: [],
  });

  public openedFileRequest = signal<NodeInspectorFileRequest | null>(null);
  public isLoadingOpenedFile = signal<boolean>(false);
  public openedFileError = signal<string | null>(null);

  private didInitialFit = false;

  constructor() {
    effect(() => {
      const incoming = this.plan();
      const isEditable = this.editable();

      untracked(() => {
        this.workingPlan.set(cloneEpicPlan(incoming));
        const currentSelected = this.selectedPackageId();
        const stillExists = incoming.packages.some((p) => p.id === currentSelected);
        if (!stillExists) {
          this.selectedPackageId.set(
            isEditable && incoming.packages.length > 0 ? incoming.packages[0].id : null
          );
        }
      });
    });

    afterNextRender(() => {
      if (!this.didInitialFit && this.latestLayout().bounds) {
        this.fitGraphToViewport();
        this.didInitialFit = true;
      }
    });
  }

  public isModified = computed<boolean>(() => {
    if (!this.editable()) return false;
    return JSON.stringify(this.workingPlan()) !== JSON.stringify(this.plan());
  });

  public selectedPackage = computed<WorkPackage | null>(() => {
    const id = this.selectedPackageId();
    if (!id) return null;
    return this.workingPlan().packages.find((p) => p.id === id) ?? null;
  });

  public completedCount = computed<number>(() => {
    return this.workingPlan().packages.filter((p) => p.status === 'completed').length;
  });

  public selectedPackageChanges = computed<InspectedFileChange[]>(() => {
    const pkg = this.selectedPackage();
    if (!pkg) return [];
    const normCand = pkg.candidateId ? normalizeCandidateId(pkg.candidateId) : '';
    return this.fileChanges().filter((ch) => {
      if (normCand && ch.candidateId && normalizeCandidateId(ch.candidateId) === normCand) {
        return true;
      }
      if (ch.agentId && ch.agentId === pkg.id) {
        return true;
      }
      return false;
    });
  });

  public diffLookup = computed<CandidateDiffLookup>(() => {
    this.workbench.materializedDiffs?.();
    return (candId: string, baseBranch?: string) =>
      this.workbench.getCachedCandidateDiff
        ? this.workbench.getCachedCandidateDiff(candId, baseBranch)
        : null;
  });

  public openedFilePreview = computed<WorkbenchFilePreview | null>(() => {
    const req = this.openedFileRequest();
    if (!req) return null;
    this.workbench.materializedFiles?.();
    return this.workbench.getCachedFilePreview
      ? this.workbench.getCachedFilePreview(req.path, req.ref, req.baseRef)
      : null;
  });

  public openedBaselineContent = computed<string | null>(() => {
    const req = this.openedFileRequest();
    if (!req || req.status === 'added') return null;
    this.workbench.materializedFiles?.();
    const baseBranch = req.baseRef || this.workbench.baseRef?.() || 'main';
    const parentRef = resolveParentBaselineRef(req, baseBranch);
    const basePath = req.oldPath || req.path;
    const preview = this.workbench.getCachedFilePreview
      ? this.workbench.getCachedFilePreview(basePath, parentRef, baseBranch)
      : null;
    return preview ? preview.content : null;
  });

  public openedFileBlocks = computed<ChangeBlock[]>(() => {
    const req = this.openedFileRequest();
    if (!req) return [];
    const lookup = this.diffLookup();
    if (req.candidateId) {
      const records = lookup(req.candidateId, req.baseRef);
      const hit = records?.find((r) => r.path === req.path);
      if (hit) return hit.blocks;
    }
    const match = this.selectedPackageChanges().find((c) => c.path === req.path);
    return match ? match.blocks : [];
  });

  public onLayoutChanged(layout: EpicWaveLayoutResult): void {
    this.latestLayout.set(layout);
    if (!this.didInitialFit && layout.bounds) {
      this.didInitialFit = true;
      this.fitGraphToViewport();
    }
  }

  public fitGraphToViewport(): void {
    const bounds = this.latestLayout().bounds;
    const canvas = this.epicGraphView()?.canvasRef();
    const containerEl = this.viewportContainer()?.nativeElement;
    if (!bounds || !canvas || !containerEl) return;

    const rect = containerEl.getBoundingClientRect?.() ?? { width: 900, height: 600 };
    const viewportW = rect.width || containerEl.clientWidth || 900;
    const viewportH = rect.height || containerEl.clientHeight || 600;
    canvas.fitBounds(bounds, viewportW, viewportH, 48);
  }

  public onSelectPackage(pkg: WorkPackage): void {
    this.selectedPackageId.set(pkg.id);
  }

  public onPackageUpdated(updated: WorkPackage): void {
    if (!this.editable()) return;
    this.workingPlan.update((cur) => updateWorkPackageInPlan(cur, updated));
  }

  public onGoalInput(event: Event): void {
    if (!this.editable()) return;
    const goal = (event.target as HTMLInputElement).value;
    this.workingPlan.update((cur) => ({ ...cur, goal }));
  }

  public onInvariantsInput(event: Event): void {
    if (!this.editable()) return;
    const invariants = (event.target as HTMLTextAreaElement).value;
    this.workingPlan.update((cur) => ({ ...cur, invariants }));
  }

  public onReasonInput(event: Event): void {
    this.reviewReason.set((event.target as HTMLInputElement).value);
  }

  public resetEdits(): void {
    this.workingPlan.set(cloneEpicPlan(this.plan()));
  }

  public submitDecision(approved: boolean): void {
    if (approved && this.latestLayout().hasCycle) {
      return;
    }
    this.planDecided.emit({
      approved,
      tunedPlan: cloneEpicPlan(this.workingPlan()),
      reason: this.reviewReason().trim(),
    });
  }

  public closeFileViewer(): void {
    this.openedFileRequest.set(null);
    this.openedFileError.set(null);
  }

  public async onInspectFile(req: NodeInspectorFileRequest): Promise<void> {
    if (!req.path || !req.ref) return;
    this.openedFileRequest.set(req);
    this.openedFileError.set(null);
    this.isLoadingOpenedFile.set(true);

    const baseBranch = req.baseRef || this.workbench.baseRef?.() || 'main';
    const parentRef = resolveParentBaselineRef(req, baseBranch);

    try {
      const tasks: Promise<unknown>[] = [];

      if (req.candidateId && typeof this.workbench.materializeCandidateDiff === 'function') {
        tasks.push(
          this.workbench.materializeCandidateDiff(req.candidateId, baseBranch).catch(() => [])
        );
      }

      if (req.status !== 'deleted' && typeof this.workbench.inspectFile === 'function') {
        tasks.push(this.workbench.inspectFile(req.path, req.ref, baseBranch));
      }

      if (req.status !== 'added' && typeof this.workbench.inspectFile === 'function') {
        const basePath = req.oldPath || req.path;
        tasks.push(
          this.workbench.inspectFile(basePath, parentRef, baseBranch).catch(() => null)
        );
      }

      await Promise.all(tasks);
    } catch {
      if (this.openedFileRequest()?.path === req.path) {
        this.openedFileError.set(`Failed to load ${req.path} at ${req.ref}`);
      }
    } finally {
      if (this.openedFileRequest()?.path === req.path) {
        this.isLoadingOpenedFile.set(false);
      }
    }
  }
}