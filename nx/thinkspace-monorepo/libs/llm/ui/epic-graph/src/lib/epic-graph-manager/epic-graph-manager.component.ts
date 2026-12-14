import {
  ChangeDetectionStrategy,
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
import { ChangeBlock } from '@org/core-file-utils';
import {
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
  FanInMode,
  PhaseGateState,
  WorkPackage,
} from '@org/llm-domain-chat';
import {
  CandidateDiffLookup,
  WorkbenchFilePreview,
  normalizeCandidateId,
  resolveParentBaselineRef,
} from '@org/llm-domain-workbench';
import { FileViewerComponent } from '@org/core-ui';
import { PhaseGateDecisionEvent } from '@org/llm-ui-chat';
import { WaveLaneColumn } from '@org/core-ui-graph';
import { NodeInspectorFileRequest } from '@org/llm-ui-node-inspector';
import {
  EpicFileChangeView,
  EpicLiveAgentView,
  EpicLiveFlowView,
  EpicWaveLayoutResult,
  EpicWorkbenchBridge,
} from '../epic-graph.models';
import {
  cloneEpicPlan,
  getWaveFanInMode,
  setPhaseFanInModeInPlan,
  updateWorkPackageInPlan,
} from '../epic-plan.helpers';
import { EpicOverviewPanelComponent } from '../panels/epic-overview-panel/epic-overview-panel.component';
import { EpicPhasePanelComponent } from '../panels/epic-phase-panel/epic-phase-panel.component';
import { EpicGraphComponent } from '../epic-graph/epic-graph.component';
import { EpicProgressMonitorComponent } from '../epic-progress-monitor/epic-progress-monitor.component';
import { WorkPackageInspectorComponent } from '../work-package-inspector/work-package-inspector.component';

export interface EpicPlanDecisionEvent {
  approved: boolean;
  tunedPlan: EpicGraphPlan;
  reason: string;
}

export type EpicCameraMode = 'auto' | 'manual';
export type SidebarFocusMode = 'epic' | 'phase' | 'package';

type HtmlContainerRef = ElementRef<HTMLElement>;

@Component({
  selector: 'llm-epic-graph-manager',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    EpicOverviewPanelComponent,
    EpicPhasePanelComponent,
    EpicGraphComponent,
    EpicProgressMonitorComponent,
    WorkPackageInspectorComponent,
    FileViewerComponent,
  ],
  templateUrl: './epic-graph-manager.component.html',
  host: {
    class: 'block w-full h-full relative overflow-hidden',
  },
})
export class EpicGraphManagerComponent {
  private destroyRef = inject(DestroyRef);

  public plan = input.required<EpicGraphPlan>();
  public reviewPrompt = input<string>('');
  public editable = input<boolean>(false);
  public flowId = input<string | null>(null);
  public fileChanges = input<EpicFileChangeView[]>([]);
  public liveFlow = input<EpicLiveFlowView | undefined>(undefined);
  public isTurnRunning = input<boolean>(false);
  public activityMessage = input<string>('');
  public pendingPhaseGate = input<PhaseGateState | null>(null);
  public pendingFinalResolution = input<EpicFinalResolutionPrompt | null>(null);
  public workbenchBridge = input<EpicWorkbenchBridge | null>(null);

  public planDecided = output<EpicPlanDecisionEvent>();
  public phaseGateDecision = output<PhaseGateDecisionEvent>();
  public phaseGatePauseToggled = output<boolean>();
  public finalResolutionDecided = output<EpicFinalAction>();
  public openExecutionTrace = output<string>();
  public openSubGraph = output<string>();
  public subGraphLoadRequested = output<string>();

  public viewportContainer = viewChild<HtmlContainerRef>('viewportContainer');
  public epicGraphView = viewChild<EpicGraphComponent>('epicGraphView');

  public workingPlan = signal<EpicGraphPlan>({ goal: '', invariants: '', packages: [] });
  public selectedPackageId = signal<string | null>(null);
  public focusedWaveIndex = signal<number | null>(null);
  public sidebarFocus = signal<SidebarFocusMode>('epic');
  public cameraMode = signal<EpicCameraMode>('auto');
  public reviewReason = signal<string>('');

  public isGoalEditing = signal<boolean>(false);
  public isInvariantsEditing = signal<boolean>(false);

  public isEpicOverviewCollapsed = signal<boolean>(false);
  public isPhaseOptionsCollapsed = signal<boolean>(false);
  public isMonitorDocked = signal<boolean>(true);
  public isMonitorCollapsed = signal<boolean>(false);
  public isInspectorCollapsed = signal<boolean>(false);
  private isOverviewPinned = signal<boolean>(false);
  private fileCacheRevision = signal<number>(0);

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
  private fileInspectNonce = 0;

  public isOrchestratorActive = computed<boolean>(
    () =>
      !this.editable() &&
      this.isTurnRunning() &&
      this.pendingPhaseGate() === null &&
      this.pendingFinalResolution() === null
  );

  public headerTransitionStatus = computed<string | null>(() => {
    if (!this.isOrchestratorActive()) {
      return null;
    }
    const msg = this.activityMessage().trim();
    if (msg) {
      return msg;
    }
    const runningCount = this.workingPlan().packages.filter(
      (p) => p.status === 'running'
    ).length;
    if (runningCount > 0) {
      return `${runningCount} ${runningCount === 1 ? 'package' : 'packages'} running`;
    }
    return 'Advancing wave...';
  });

  constructor() {
    this.destroyRef.onDestroy(() => {
      if (this.initialZoomTimer) {
        clearTimeout(this.initialZoomTimer);
      }
    });

    effect(() => {
      const id = this.flowId();
      const isEditable = this.editable();
      if (id && !isEditable) {
        untracked(() => {
          this.subGraphLoadRequested.emit(id);
        });
      }
    });

    effect(() => {
      const incoming = this.plan();
      const isEditable = this.editable();

      untracked(() => {
        const isFirstSync = this.wasEditableOnLastSync === null;
        const transitionedFromApprove =
          this.wasEditableOnLastSync === true && isEditable === false;
        this.wasEditableOnLastSync = isEditable;

        this.workingPlan.set(cloneEpicPlan(incoming));

        const currentSelected = this.selectedPackageId();
        if (currentSelected && !incoming.packages.some((pkg) => pkg.id === currentSelected)) {
          this.selectedPackageId.set(null);
          if (this.sidebarFocus() === 'package') {
            this.sidebarFocus.set('epic');
          }
        }

        if (isFirstSync) {
          this.sidebarFocus.set('epic');
        }

        if (!isEditable) {
          this.isGoalEditing.set(false);
          this.isInvariantsEditing.set(false);
        }

        if (transitionedFromApprove) {
          this.selectedPackageId.set(null);
          this.focusedWaveIndex.set(null);
          this.sidebarFocus.set('epic');
          this.cameraMode.set('auto');
          this.lastAutoFollowedWave = 0;
          this.fitGraphToViewport(true);
        }
      });
    });

    effect(() => {
      const pkg = this.selectedPackage();
      const changes = this.selectedPackageChanges();
      const bridge = this.workbenchBridge();
      if (!pkg?.candidateId || this.editable() || !bridge?.materializeCandidateDiff) {
        return;
      }
      const candidateId = pkg.candidateId;
      const inferredBaseRef = changes[0]?.baseRef;
      untracked(() => {
        void bridge
          .materializeCandidateDiff?.(candidateId, inferredBaseRef)
          .then(() => this.fileCacheRevision.update((n) => n + 1))
          .catch(() => []);
      });
    });

    afterNextRender(() => {
      if (!this.didInitialFit && this.latestLayout().bounds) {
        this.initializeViewportCamera();
      }
    });
  }

  public isOverviewActive = computed<boolean>(() => {
    return this.sidebarFocus() === 'epic' && this.focusedWaveIndex() === null;
  });

  public hasLeftSidebar = computed<boolean>(() => {
    const showDockedMonitor = !this.editable() && this.isMonitorDocked();
    const showEpicOverview =
      this.sidebarFocus() === 'epic' &&
      (this.editable() || this.isMonitorDocked() || this.isOverviewPinned());
    const showPhaseOptions =
      this.sidebarFocus() === 'phase' && this.focusedWaveIndex() !== null;
    const showPkgOptions =
      this.sidebarFocus() === 'package' && this.selectedPackage() !== null;
    return showDockedMonitor || showEpicOverview || showPhaseOptions || showPkgOptions;
  });

  public epicDefaultFanInMode = computed<FanInMode>(() => {
    return this.workingPlan().defaultFanInMode ?? 'timeline_review';
  });

  public focusedLane = computed<WaveLaneColumn | null>(() => {
    const waveIdx = this.focusedWaveIndex();
    if (waveIdx === null) return null;
    return this.latestLayout().lanes[waveIdx] ?? null;
  });

  public focusedPhasePackages = computed<WorkPackage[]>(() => {
    const waveIdx = this.focusedWaveIndex();
    if (waveIdx === null) return [];
    return this.latestLayout()
      .nodes.filter((node) => node.waveIndex === waveIdx)
      .map((node) => node.data);
  });

  public focusedPhaseFanInMode = computed<FanInMode>(() => {
    const waveIdx = this.focusedWaveIndex();
    if (waveIdx === null) return this.epicDefaultFanInMode();
    return getWaveFanInMode(this.workingPlan(), waveIdx);
  });

  public isFocusedPhaseGateEnabled = computed<boolean>(() => {
    const pkgs = this.focusedPhasePackages();
    return pkgs.length > 0 && pkgs.every((pkg) => pkg.requireGate);
  });

  public liveAgentMap = computed<ReadonlyMap<string, EpicLiveAgentView>>(() => {
    return this.liveFlow()?.agents ?? new Map<string, EpicLiveAgentView>();
  });

  public isModified = computed<boolean>(() => {
    if (!this.editable()) return false;
    return JSON.stringify(this.workingPlan()) !== JSON.stringify(this.plan());
  });

  public selectedPackage = computed<WorkPackage | null>(() => {
    const id = this.selectedPackageId();
    if (!id) return null;
    return this.workingPlan().packages.find((pkg) => pkg.id === id) ?? null;
  });

  public completedCount = computed<number>(() => {
    return this.workingPlan().packages.filter((pkg) => pkg.status === 'completed').length;
  });

  public canStepPrevWave = computed<boolean>(() => {
    const idx = this.focusedWaveIndex();
    return idx !== null && idx > 0;
  });

  public canStepNextWave = computed<boolean>(() => {
    const total = this.latestLayout().lanes.length;
    if (total === 0) return false;
    const idx = this.focusedWaveIndex();
    if (idx === null) return true;
    return idx < total - 1;
  });

  public selectedPackageChanges = computed<EpicFileChangeView[]>(() => {
    const pkg = this.selectedPackage();
    if (!pkg) return [];
    const normCand = pkg.candidateId ? normalizeCandidateId(pkg.candidateId) : '';
    return this.fileChanges().filter((change) => {
      if (
        normCand &&
        change.candidateId &&
        normalizeCandidateId(change.candidateId) === normCand
      ) {
        return true;
      }
      if (change.agentId && change.agentId === pkg.id) {
        return true;
      }
      return false;
    });
  });

  public diffLookup = computed<CandidateDiffLookup>(() => {
    this.fileCacheRevision();
    const bridge = this.workbenchBridge();
    return (candId: string, baseBranch?: string) =>
      bridge?.getCachedCandidateDiff ? bridge.getCachedCandidateDiff(candId, baseBranch) : null;
  });

  public openedFilePreview = computed<WorkbenchFilePreview | null>(() => {
    this.fileCacheRevision();
    const req = this.openedFileRequest();
    const bridge = this.workbenchBridge();
    if (!req || !bridge?.getCachedFilePreview) return null;
    return bridge.getCachedFilePreview(req.path, req.ref, req.baseRef);
  });

  public openedBaselineContent = computed<string | null>(() => {
    this.fileCacheRevision();
    const req = this.openedFileRequest();
    const bridge = this.workbenchBridge();
    if (!req || req.status === 'added' || !bridge?.getCachedFilePreview) return null;
    const baseBranch = req.baseRef || bridge.baseRef || 'main';
    const parentRef = resolveParentBaselineRef(req, baseBranch);
    const basePath = req.oldPath || req.path;
    const preview = bridge.getCachedFilePreview(basePath, parentRef, baseBranch);
    return preview ? preview.content : null;
  });

  public openedFileBlocks = computed<ChangeBlock[]>(() => {
    const req = this.openedFileRequest();
    if (!req) return [];
    const lookup = this.diffLookup();
    if (req.candidateId) {
      const records = lookup(req.candidateId, req.baseRef);
      const hit = records?.find((record) => record.path === req.path);
      if (hit) return hit.blocks;
    }
    const match = this.selectedPackageChanges().find((change) => change.path === req.path);
    return match ? match.blocks : [];
  });

  public selectOverview(animate = true): void {
    this.focusedWaveIndex.set(null);
    this.selectedPackageId.set(null);
    this.sidebarFocus.set('epic');
    this.isEpicOverviewCollapsed.set(false);
    this.isOverviewPinned.set(true);
    this.fitGraphToViewport(animate);
  }

  public focusEpicOverview(): void {
    this.selectOverview(true);
  }

  public fitAllWaves(): void {
    this.selectOverview(true);
  }

  public closeSubSelectionToEpic(): void {
    this.selectOverview(true);
  }

  public toggleGoalEditing(): void {
    if (!this.editable()) return;
    this.isGoalEditing.update((editing) => !editing);
  }

  public toggleInvariantsEditing(): void {
    if (!this.editable()) return;
    this.isInvariantsEditing.update((editing) => !editing);
  }

  public toggleEpicOverviewCollapse(): void {
    this.isEpicOverviewCollapsed.update((collapsed) => !collapsed);
  }

  public toggleMonitorDock(): void {
    const nextDocked = !this.isMonitorDocked();
    this.isMonitorDocked.set(nextDocked);
    if (!nextDocked) {
      this.isOverviewPinned.set(false);
    }
  }

  public toggleMonitorCollapse(): void {
    this.isMonitorCollapsed.update((collapsed) => !collapsed);
  }

  public toggleInspectorCollapse(): void {
    this.isInspectorCollapsed.update((collapsed) => !collapsed);
  }

  public togglePhaseOptionsCollapse(): void {
    this.isPhaseOptionsCollapsed.update((collapsed) => !collapsed);
  }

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
    this.fitGraphToViewport(false);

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
      this.selectOverview(true);
    }
  }

  public fitGraphToViewport(animate = false): void {
    const bounds = this.latestLayout().bounds;
    const canvas = this.epicGraphView()?.canvasRef();
    if (!bounds || !canvas) return;

    const { width, height } = this.getViewportDimensions();
    canvas.fitBounds(bounds, width, height, 48, animate);
  }

  public activatePhaseNavigator(): void {
    const total = this.latestLayout().lanes.length;
    if (total === 0) return;
    const current = this.focusedWaveIndex();
    const targetIdx =
      current !== null ? current : (this.latestLayout().activeWaveIndex ?? 0);
    this.onPhaseHeaderClicked(targetIdx);
  }

  public onPhaseHeaderClicked(waveIndex: number): void {
    this.selectedPackageId.set(null);
    this.sidebarFocus.set('phase');
    this.isPhaseOptionsCollapsed.set(false);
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

    this.selectedPackageId.set(null);
    this.sidebarFocus.set('phase');
    this.isPhaseOptionsCollapsed.set(false);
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
    if (this.selectedPackageId() === null) {
      this.sidebarFocus.set('phase');
      this.isPhaseOptionsCollapsed.set(false);
    }

    const { width, height } = this.getViewportDimensions();
    const framedBounds = {
      x: waveRect.x - 36,
      y: 0,
      width: waveRect.width + 72,
      height: waveRect.y + waveRect.height,
    };
    canvas.fitBounds(framedBounds, width, height, 40, animate, 1.45);
  }

  public setDefaultEpicFanInMode(mode: FanInMode): void {
    if (!this.editable()) return;
    this.workingPlan.update((cur) => ({
      ...cloneEpicPlan(cur),
      defaultFanInMode: mode,
    }));
  }

  public setFocusedPhaseFanInMode(mode: FanInMode): void {
    const waveIdx = this.focusedWaveIndex();
    if (!this.editable() || waveIdx === null) return;
    this.workingPlan.update((cur) => setPhaseFanInModeInPlan(cur, waveIdx, mode));
  }

  public toggleFocusedPhaseGate(): void {
    const waveIdx = this.focusedWaveIndex();
    if (!this.editable() || waveIdx === null) return;
    const targetIds = new Set(this.focusedPhasePackages().map((pkg) => pkg.id));
    const nextGate = !this.isFocusedPhaseGateEnabled();
    this.workingPlan.update((cur) => ({
      ...cur,
      packages: cur.packages.map((pkg) =>
        targetIds.has(pkg.id) ? { ...pkg, requireGate: nextGate } : pkg
      ),
    }));
  }

  public onSelectPackage(pkg: WorkPackage): void {
    const pkgNode = this.latestLayout().nodes.find((node) => node.id === pkg.id);
    if (pkgNode) {
      this.focusedWaveIndex.set(pkgNode.waveIndex);
    }
    this.selectedPackageId.set(pkg.id);
    this.sidebarFocus.set('package');
    this.isInspectorCollapsed.set(false);
  }

  public onPackageZoomRequested(pkg: WorkPackage): void {
    const pkgNode = this.latestLayout().nodes.find((node) => node.id === pkg.id);
    const canvas = this.epicGraphView()?.canvasRef();
    if (!pkgNode || !canvas) return;

    this.onSelectPackage(pkg);
    this.cameraMode.set('manual');
    const { width, height } = this.getViewportDimensions();
    const allRects = this.latestLayout().nodes.map((n) => ({
      x: n.x,
      y: n.y,
      width: n.width,
      height: n.height,
    }));

    canvas.zoomToNodeWithNeighbors(
      {
        x: pkgNode.x,
        y: pkgNode.y,
        width: pkgNode.width,
        height: pkgNode.height,
      },
      allRects,
      width,
      height,
      { neighborPeekPx: 42, padding: 32, animate: true }
    );
  }

  public onPackageUpdated(updated: WorkPackage): void {
    if (!this.editable()) return;
    this.workingPlan.update((cur) => updateWorkPackageInPlan(cur, updated));
  }

  public onRequestSubGraph(pkg: WorkPackage): void {
    if (pkg.subFlowId) {
      this.openSubGraph.emit(pkg.subFlowId);
      return;
    }
    const fallbackFlowId = this.flowId();
    if (fallbackFlowId) {
      this.openExecutionTrace.emit(fallbackFlowId);
    }
  }

  public onRequestExecutionTrace(fallbackId?: string): void {
    const targetId = this.flowId() || fallbackId;
    if (targetId) {
      this.openExecutionTrace.emit(targetId);
    }
  }

  public onGoalChanged(goal: string): void {
    if (!this.editable()) return;
    this.workingPlan.update((cur) => ({ ...cur, goal }));
  }

  public onInvariantsChanged(invariants: string): void {
    if (!this.editable()) return;
    this.workingPlan.update((cur) => ({ ...cur, invariants }));
  }

  public onReasonInput(event: Event): void {
    this.reviewReason.set((event.target as HTMLInputElement).value);
  }

  public resetEdits(): void {
    this.workingPlan.set(cloneEpicPlan(this.plan()));
    this.isGoalEditing.set(false);
    this.isInvariantsEditing.set(false);
  }

  public submitDecision(approved: boolean): void {
    if (approved && this.latestLayout().hasCycle) {
      return;
    }
    this.isGoalEditing.set(false);
    this.isInvariantsEditing.set(false);
    this.planDecided.emit({
      approved,
      tunedPlan: cloneEpicPlan(this.workingPlan()),
      reason: this.reviewReason().trim(),
    });
  }

  public closeFileViewer(): void {
    this.fileInspectNonce++;
    this.openedFileRequest.set(null);
    this.openedFileError.set(null);
  }

  public async onInspectFile(req: NodeInspectorFileRequest): Promise<void> {
    if (!req.path || !req.ref) return;
    const reqNonce = ++this.fileInspectNonce;
    this.openedFileRequest.set(req);
    this.openedFileError.set(null);
    this.isLoadingOpenedFile.set(true);

    const bridge = this.workbenchBridge();
    const baseBranch = req.baseRef || bridge?.baseRef || 'main';
    const parentRef = resolveParentBaselineRef(req, baseBranch);

    try {
      const tasks: Promise<unknown>[] = [];

      if (req.candidateId && bridge?.materializeCandidateDiff) {
        tasks.push(
          bridge.materializeCandidateDiff(req.candidateId, baseBranch).catch(() => [])
        );
      }

      if (req.status !== 'deleted' && bridge?.inspectFile) {
        tasks.push(bridge.inspectFile(req.path, req.ref, baseBranch));
      }

      if (req.status !== 'added' && bridge?.inspectFile) {
        const basePath = req.oldPath || req.path;
        tasks.push(
          bridge.inspectFile(basePath, parentRef, baseBranch).catch(() => null)
        );
      }

      await Promise.all(tasks);
      if (reqNonce === this.fileInspectNonce) {
        this.fileCacheRevision.update((n) => n + 1);
      }
    } catch {
      if (reqNonce === this.fileInspectNonce && this.openedFileRequest()?.path === req.path) {
        this.openedFileError.set(`Failed to load ${req.path} at ${req.ref}`);
      }
    } finally {
      if (reqNonce === this.fileInspectNonce && this.openedFileRequest()?.path === req.path) {
        this.isLoadingOpenedFile.set(false);
      }
    }
  }
}