import {
  Component,
  DestroyRef,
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
import {
  EpicGraphPlan,
  PhaseGateState,
  WorkPackage,
} from '@org/llm-core-facade';
import {
  CandidateDiffLookup,
  FlowAgentState,
  FlowState,
  InspectedFileChange,
  WorkbenchFilePreview,
  WorkbenchService,
  normalizeCandidateId,
} from '@org/llm-state-chat';
import {
  ChatPhaseGatePromptComponent,
  FileViewerComponent,
  PhaseGateDecisionEvent,
} from '@org/llm-ui-core';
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

export type EpicCameraMode = 'auto' | 'manual';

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
    ChatPhaseGatePromptComponent,
  ],
  templateUrl: './epic-graph-manager.component.html',
  host: {
    class: 'block w-full h-full relative overflow-hidden',
  },
})
export class EpicGraphManagerComponent {
  private workbench = inject(WorkbenchService);
  private destroyRef = inject(DestroyRef);

  public plan = input.required<EpicGraphPlan>();
  public reviewPrompt = input<string>('');
  public editable = input<boolean>(false);
  public flowId = input<string | null>(null);
  public fileChanges = input<InspectedFileChange[]>([]);
  public liveFlow = input<FlowState | undefined>(undefined);
  public pendingPhaseGate = input<PhaseGateState | null>(null);

  public planDecided = output<EpicPlanDecisionEvent>();
  public phaseGateDecision = output<PhaseGateDecisionEvent>();
  public phaseGatePauseToggled = output<boolean>();
  public openExecutionTrace = output<string>();
  public openSubGraph = output<string>();

  public viewportContainer = viewChild<HtmlContainerRef>('viewportContainer');
  public epicGraphView = viewChild<EpicGraphComponent>('epicGraphView');

  public workingPlan = signal<EpicGraphPlan>({ goal: '', invariants: '', packages: [] });
  public selectedPackageId = signal<string | null>(null);
  public focusedWaveIndex = signal<number | null>(null);
  public cameraMode = signal<EpicCameraMode>('auto');
  public reviewReason = signal<string>('');
  public steerDraft = signal<string>('');

  public latestLayout = signal<EpicWaveLayoutResult>({
    nodes: [],
    edges: [],
    lanes: [],
    waveBounds: [],
    bounds: null,
    activeWaveIndex: null,
    hasCycle: false,
    unscheduledPackageIds: [],
    fileOverlaps: [],
  });

  public openedFileRequest = signal<NodeInspectorFileRequest | null>(null);
  public isLoadingOpenedFile = signal<boolean>(false);
  public openedFileError = signal<string | null>(null);

  private didInitialFit = false;
  private wasEditableOnLastSync: boolean | null = null;
  private lastAutoFollowedWave: number | null = null;
  private initialZoomTimer: ReturnType<typeof setTimeout> | null = null;

  constructor() {
    this.destroyRef.onDestroy(() => {
      if (this.initialZoomTimer) {
        clearTimeout(this.initialZoomTimer);
      }
    });

    effect(() => {
      const incoming = this.plan();
      const isEditable = this.editable();

      untracked(() => {
        const transitionedFromApprove =
          this.wasEditableOnLastSync === true && isEditable === false;
        this.wasEditableOnLastSync = isEditable;

        this.workingPlan.set(cloneEpicPlan(incoming));

        const currentSelected = this.selectedPackageId();
        const stillExists = incoming.packages.some((p) => p.id === currentSelected);
        if (!stillExists) {
          this.selectedPackageId.set(
            isEditable && incoming.packages.length > 0 ? incoming.packages[0].id : null
          );
        }

        // Approve starts zoomed out in overview while keeping Auto-Follow armed for phase jumps
        if (transitionedFromApprove) {
          this.selectedPackageId.set(null);
          this.focusedWaveIndex.set(null);
          this.cameraMode.set('auto');
          this.lastAutoFollowedWave = 0;
          this.fitGraphToViewport(true);
        }
      });
    });

    afterNextRender(() => {
      if (!this.didInitialFit && this.latestLayout().bounds) {
        this.initializeViewportCamera();
      }
    });
  }

  public liveAgentMap = computed<ReadonlyMap<string, FlowAgentState>>(() => {
    return this.liveFlow()?.agents ?? new Map<string, FlowAgentState>();
  });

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

  public canStepPrevWave = computed<boolean>(() => {
    const idx = this.focusedWaveIndex();
    return idx !== null && idx > 0;
  });

  public canStepNextWave = computed<boolean>(() => {
    const idx = this.focusedWaveIndex();
    return idx !== null && idx < this.latestLayout().lanes.length - 1;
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

  private getViewportDimensions(): { width: number; height: number } {
    const containerEl = this.viewportContainer()?.nativeElement;
    if (!containerEl) {
      return { width: 900, height: 600 };
    }
    const rect = containerEl.getBoundingClientRect?.() ?? { width: 900, height: 600 };
    return {
      width: rect.width || containerEl.clientWidth || 900,
      height: rect.height || containerEl.clientHeight || 600,
    };
  }

  private initializeViewportCamera(): void {
    const layout = this.latestLayout();
    if (!layout.bounds) return;

    this.didInitialFit = true;
    // Always start zoomed out so the user sees the full Epic topology first
    this.fitGraphToViewport(false);

    // If opened fresh while already executing, smoothly animate zoom onto the active phase
    if (!this.editable() && layout.activeWaveIndex !== null) {
      const targetIdx = layout.activeWaveIndex;
      this.lastAutoFollowedWave = targetIdx;
      if (this.initialZoomTimer) {
        clearTimeout(this.initialZoomTimer);
      }
      this.initialZoomTimer = setTimeout(() => {
        this.initialZoomTimer = null;
        if (this.cameraMode() === 'auto' && !this.editable()) {
          this.zoomToWave(targetIdx, true, false);
        }
      }, 360);
    }
  }

  public onLayoutChanged(layout: EpicWaveLayoutResult): void {
    this.latestLayout.set(layout);

    if (!this.didInitialFit && layout.bounds) {
      this.initializeViewportCamera();
      return;
    }

    // Animate phase jumps automatically while executing unless user took manual control
    if (
      !this.editable() &&
      this.cameraMode() === 'auto' &&
      layout.activeWaveIndex !== null &&
      layout.activeWaveIndex !== this.lastAutoFollowedWave
    ) {
      this.lastAutoFollowedWave = layout.activeWaveIndex;
      this.zoomToWave(layout.activeWaveIndex, true, false);
    }
  }

  public onUserViewportMoved(): void {
    if (this.initialZoomTimer) {
      clearTimeout(this.initialZoomTimer);
      this.initialZoomTimer = null;
    }
    if (this.cameraMode() !== 'manual') {
      this.cameraMode.set('manual');
    }
  }

  public setAutoFollow(): void {
    this.cameraMode.set('auto');
    const activeIdx = this.latestLayout().activeWaveIndex;
    if (!this.editable() && activeIdx !== null) {
      this.lastAutoFollowedWave = activeIdx;
      this.zoomToWave(activeIdx, true, false);
    } else {
      this.fitAllWaves();
    }
  }

  public fitAllWaves(): void {
    this.focusedWaveIndex.set(null);
    this.fitGraphToViewport(true);
  }

  public fitGraphToViewport(animate = false): void {
    const bounds = this.latestLayout().bounds;
    const canvas = this.epicGraphView()?.canvasRef();
    if (!bounds || !canvas) return;

    const { width, height } = this.getViewportDimensions();
    canvas.fitBounds(bounds, width, height, 48, animate);
  }

  public onPhaseHeaderClicked(waveIndex: number): void {
    if (this.focusedWaveIndex() === waveIndex) {
      this.fitAllWaves();
      return;
    }
    this.zoomToWave(waveIndex, true, true);
  }

  public stepFocusedWave(delta: -1 | 1): void {
    const current = this.focusedWaveIndex();
    const total = this.latestLayout().lanes.length;
    if (total === 0) return;

    const nextIdx =
      current === null
        ? delta > 0
          ? 0
          : total - 1
        : Math.max(0, Math.min(total - 1, current + delta));

    this.zoomToWave(nextIdx, true, true);
  }

  public zoomToWave(waveIndex: number, animate = true, markManual = true): void {
    const waveRect = this.latestLayout().waveBounds[waveIndex];
    const canvas = this.epicGraphView()?.canvasRef();
    if (!waveRect || !canvas) return;

    if (markManual) {
      this.cameraMode.set('manual');
    }
    this.focusedWaveIndex.set(waveIndex);

    const { width, height } = this.getViewportDimensions();
    const framedBounds = {
      x: waveRect.x - 36,
      y: 0,
      width: waveRect.width + 72,
      height: waveRect.y + waveRect.height,
    };
    canvas.fitBounds(framedBounds, width, height, 40, animate, 1.45);
  }

  public onSelectPackage(pkg: WorkPackage): void {
    this.selectedPackageId.set(pkg.id);
  }

  public onPackageUpdated(updated: WorkPackage): void {
    if (!this.editable()) return;
    this.workingPlan.update((cur) => updateWorkPackageInPlan(cur, updated));
  }

  public onRequestSubGraph(pkg: WorkPackage): void {
    const targetGraphId = pkg.subFlowId || this.flowId();
    if (targetGraphId) {
      this.openSubGraph.emit(targetGraphId);
    }
  }

  public onRequestExecutionTrace(fallbackId?: string): void {
    const targetId = this.flowId() || fallbackId;
    if (targetId) {
      this.openExecutionTrace.emit(targetId);
    }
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

  public onSteerInput(event: Event): void {
    const val = (event.target as HTMLInputElement).value;
    this.steerDraft.set(val);
    const gate = this.pendingPhaseGate();
    if (gate && !gate.paused && gate.autoContinueAt !== null) {
      this.phaseGatePauseToggled.emit(true);
    }
  }

  public submitSteerFromGraph(): void {
    const text = this.steerDraft().trim();
    if (!text) return;
    this.steerDraft.set('');
    this.phaseGateDecision.emit({
      action: 2, // PhaseGateAction.STEER
      guidance: text,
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