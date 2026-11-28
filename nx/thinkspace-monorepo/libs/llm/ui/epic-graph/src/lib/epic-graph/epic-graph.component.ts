import { Component, computed, effect, input, output, viewChild } from '@angular/core';
import { CommonModule } from '@angular/common';
import { EpicGraphPlan, WorkPackage } from '@org/llm-core-facade';
import {
  DagEdgesComponent,
  GraphCanvasComponent,
  GraphNodeDirective,
  WaveLanesComponent,
} from '@org/llm-ui-graph';
import { EpicWaveLayoutResult, buildEpicWaveLayout } from '../epic-graph.models';

export interface EpicStatusStyle {
  label: string;
  pillClass: string;
  cardBorderClass: string;
}

@Component({
  selector: 'llm-epic-graph',
  standalone: true,
  imports: [
    CommonModule,
    GraphCanvasComponent,
    WaveLanesComponent,
    DagEdgesComponent,
    GraphNodeDirective,
  ],
  templateUrl: './epic-graph.component.html',
  host: {
    class: 'block w-full h-full',
  },
})
export class EpicGraphComponent {
  public canvasRef = viewChild(GraphCanvasComponent);

  public plan = input.required<EpicGraphPlan>();
  public selectedPackageId = input<string | null>(null);
  public editable = input<boolean>(false);

  public packageClicked = output<WorkPackage>();
  public layoutChanged = output<EpicWaveLayoutResult>();
  public userViewportMoved = output<void>();

  public layout = computed<EpicWaveLayoutResult>(() => buildEpicWaveLayout(this.plan()));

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

  public hasFileOverlap(packageId: string): boolean {
    return this.overlappingPackageIds().has(packageId);
  }

  public getStatusStyle(status: string): EpicStatusStyle {
    switch (status) {
      case 'running':
        return {
          label: 'RUNNING',
          pillClass: 'bg-blue-100 text-blue-800 border-blue-300 animate-pulse',
          cardBorderClass: 'border-2 border-blue-400 bg-blue-50/20',
        };
      case 'completed':
        return {
          label: 'MERGED',
          pillClass: 'bg-emerald-50 text-emerald-800 border-emerald-200',
          cardBorderClass: 'border border-emerald-300 bg-white',
        };
      case 'failed':
        return {
          label: 'FAILED',
          pillClass: 'bg-red-50 text-red-800 border-red-200',
          cardBorderClass: 'border-2 border-red-400 bg-red-50/20',
        };
      case 'blocked':
        return {
          label: 'BLOCKED',
          pillClass: 'bg-amber-50 text-amber-800 border-amber-200',
          cardBorderClass: 'border border-amber-300 bg-amber-50/10 opacity-80',
        };
      case 'skipped':
        return {
          label: 'SKIPPED',
          pillClass: 'bg-gray-100 text-gray-600 border-gray-200',
          cardBorderClass: 'border border-gray-200 bg-gray-50 opacity-70',
        };
      default:
        return {
          label: this.editable() ? 'PLANNED' : 'PENDING',
          pillClass: 'bg-slate-100 text-slate-700 border-slate-200',
          cardBorderClass: 'border border-gray-200 bg-white hover:border-indigo-300',
        };
    }
  }
}