import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  input,
  output,
  viewChild,
} from '@angular/core';
import { EpicGraphPlan, WorkPackage } from '@org/llm-domain-chat';
import {
  DagEdgesComponent,
  GraphCanvasComponent,
  GraphNodeDirective,
  WaveLanesComponent,
} from '@org/core-ui-graph';
import { EpicLiveAgentView, EpicWaveLayoutResult } from '../epic-graph.models';
import { buildEpicWaveLayout } from '../epic-wave-layout';

export interface EpicStatusStyle {
  label: string;
  pillClass: string;
  cardBorderClass: string;
  isRunning?: boolean;
}

@Component({
  selector: 'llm-epic-graph',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    GraphCanvasComponent,
    WaveLanesComponent,
    DagEdgesComponent,
    GraphNodeDirective,
  ],
  templateUrl: './epic-graph.component.html',
  styleUrl: './epic-graph.component.scss',
  host: {
    class: 'block w-full h-full',
  },
})
export class EpicGraphComponent {
  public canvasRef = viewChild(GraphCanvasComponent);

  public plan = input.required<EpicGraphPlan>();
  public selectedPackageId = input<string | null>(null);
  public editable = input<boolean>(false);
  public focusedWaveIndex = input<number | null>(null);
  public isOrchestratorActive = input<boolean>(false);
  public liveAgentMap = input<ReadonlyMap<string, EpicLiveAgentView>>(new Map());

  public packageClicked = output<WorkPackage>();
  public packageZoomRequested = output<WorkPackage>();
  public gateToggled = output<WorkPackage>();
  public subGraphRequested = output<WorkPackage>();
  public phaseSelected = output<number>();
  public backgroundClicked = output<void>();
  public layoutChanged = output<EpicWaveLayoutResult>();
  public userViewportMoved = output<void>();

  private pointerDownPos: { x: number; y: number } | null = null;

  public layout = computed<EpicWaveLayoutResult>(() =>
    buildEpicWaveLayout(this.plan(), {
      editable: this.editable(),
      focusedWaveIndex: this.focusedWaveIndex(),
      isOrchestratorActive: this.isOrchestratorActive(),
    })
  );

  public overlappingPackageIds = computed<ReadonlySet<string>>(() => {
    const ids = new Set<string>();
    for (const overlap of this.layout().fileOverlaps) {
      for (const pkgId of overlap.packageIds) {
        ids.add(pkgId);
      }
    }
    return ids;
  });

  constructor() {
    effect(() => {
      this.layoutChanged.emit(this.layout());
    });
  }

  public onCanvasPointerDown(event: PointerEvent): void {
    if (event.button === 0) {
      this.pointerDownPos = { x: event.clientX, y: event.clientY };
    }
  }

  public onCanvasMouseDown(event: MouseEvent): void {
    if (event.button === 0 && !this.pointerDownPos) {
      this.pointerDownPos = { x: event.clientX, y: event.clientY };
    }
  }

  public onCanvasClick(event: MouseEvent): void {
    const start = this.pointerDownPos;
    this.pointerDownPos = null;
    if (!start) return;

    const moved = Math.hypot(event.clientX - start.x, event.clientY - start.y);
    if (moved > 5) {
      return;
    }

    const targetEl = event.target as HTMLElement | null;
    if (targetEl?.closest('button, [role="button"], [data-epic-interactive="true"]')) {
      return;
    }
    this.backgroundClicked.emit();
  }

  public onPackageZoomed(pkg: WorkPackage): void {
    this.packageClicked.emit(pkg);
    this.packageZoomRequested.emit(pkg);
  }

  public hasFileOverlap(packageId: string): boolean {
    return this.overlappingPackageIds().has(packageId);
  }

  public getLiveTelemetryLabel(pkg: WorkPackage): string | null {
    const live = this.liveAgentMap().get(pkg.id);
    if (!live || pkg.status === 'completed') {
      return null;
    }
    return live.status ? live.status.split('_').join(' ') : null;
  }

  public onGateChipClick(event: MouseEvent, pkg: WorkPackage): void {
    event.stopPropagation();
    if (!this.editable()) {
      this.packageClicked.emit(pkg);
      return;
    }
    this.gateToggled.emit({
      ...pkg,
      dependsOn: [...(pkg.dependsOn ?? [])],
      targetFiles: [...(pkg.targetFiles ?? [])],
      requireGate: !pkg.requireGate,
    });
  }

  public onSubGraphChipClick(event: MouseEvent, pkg: WorkPackage): void {
    event.stopPropagation();
    this.subGraphRequested.emit(pkg);
  }

  public getStatusStyle(pkg: WorkPackage): EpicStatusStyle {
    const isReworkQueued =
      pkg.status === 'pending' &&
      Boolean(
        pkg.recoveryGuidance && pkg.recoveryGuidance.toLowerCase().includes('wave_reviewer')
      );

    if (isReworkQueued) {
      return {
        label: 'REWORK QUEUED',
        pillClass: 'bg-amber-100 text-amber-900 border-amber-300',
        cardBorderClass: 'border border-amber-400 border-l-[3px] border-l-amber-500 bg-amber-50/25',
      };
    }

    switch (pkg.status) {
      case 'running':
        return {
          label: 'RUNNING',
          pillClass: 'bg-sky-100 text-sky-900 border-sky-300',
          cardBorderClass:
            'border border-sky-400 border-l-[3px] border-l-sky-500 bg-sky-50/30 llm-epic-frontier-breathe',
          isRunning: true,
        };
      case 'completed':
        return {
          label: 'DONE',
          pillClass: 'bg-emerald-50 text-emerald-800 border-emerald-200',
          cardBorderClass:
            'border border-emerald-200/90 border-l-[3px] border-l-emerald-500 bg-emerald-50/15',
        };
      case 'failed':
        return {
          label: 'HAS ISSUE',
          pillClass: 'bg-red-50 text-red-800 border-red-200',
          cardBorderClass: 'border border-red-300 border-l-[3px] border-l-red-500 bg-red-50/20',
        };
      case 'blocked':
        return {
          label: 'BLOCKED',
          pillClass: 'bg-amber-50 text-amber-800 border-amber-200',
          cardBorderClass:
            'border border-amber-300 border-l-[3px] border-l-amber-400 bg-amber-50/15 opacity-85',
        };
      case 'skipped':
        return {
          label: 'SKIPPED',
          pillClass: 'bg-gray-100 text-gray-600 border-gray-200',
          cardBorderClass: 'border border-gray-200 bg-gray-50 opacity-70',
        };
      default: {
        // Subtle zoomed-out semantic accent: gate-pinned packages show a warm amber left accent;
        // competitive multi-agent packages show a violet left accent.
        const plannedAccent = pkg.requireGate
          ? 'border border-amber-200/90 border-l-[3px] border-l-amber-400 bg-amber-50/15 hover:border-amber-300'
          : pkg.agentCount > 1
            ? 'border border-purple-200/85 border-l-[3px] border-l-purple-400 bg-white hover:border-purple-300'
            : 'border border-gray-200 border-l-[3px] border-l-slate-300 bg-white hover:border-indigo-300';
        return {
          label: this.editable() ? 'PLANNED' : 'NOT STARTED',
          pillClass: 'bg-slate-100 text-slate-700 border-slate-200',
          cardBorderClass: plannedAccent,
        };
      }
    }
  }
}