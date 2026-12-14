import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

export type WaveLaneStatus =
  | 'not_started'
  | 'running'
  | 'reviewing'
  | 'done'
  | 'has_issue'
  | 'cycle'
  | 'planned';

export interface WaveLaneColumn {
  key: string;
  index?: number;
  title: string;
  subtitle?: string;
  x: number;
  width: number;
  badge?: string;
  accent?: 'default' | 'indigo' | 'sky' | 'amber' | 'emerald' | 'red';
  status?: WaveLaneStatus;
  isFocused?: boolean;
}

@Component({
  selector: 'ui-wave-lanes',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'absolute top-0 left-0 w-full h-full pointer-events-none z-0',
  },
  templateUrl: './wave-lanes.component.html',
})
export class WaveLanesComponent {
  public lanes = input.required<WaveLaneColumn[]>();
  public interactiveHeaders = input<boolean>(true);

  public laneSelected = output<number>();

  public onHeaderClick(event: MouseEvent, index: number): void {
    event.stopPropagation();
    this.laneSelected.emit(index);
  }

  public getBadgeClass(lane: WaveLaneColumn): string {
    if (lane.status === 'done' || lane.accent === 'emerald') {
      return 'bg-emerald-50 text-emerald-800 border-emerald-200';
    }
    if (
      lane.status === 'has_issue' ||
      lane.status === 'cycle' ||
      lane.accent === 'red'
    ) {
      return 'bg-red-50 text-red-800 border-red-200';
    }
    if (lane.accent === 'amber') {
      return 'bg-amber-50 text-amber-800 border-amber-200';
    }
    if (lane.status === 'reviewing' || lane.accent === 'sky') {
      return 'bg-sky-50 text-sky-800 border-sky-200';
    }
    if (lane.status === 'running' || lane.accent === 'indigo') {
      return 'bg-indigo-50 text-indigo-700 border-indigo-200';
    }
    return 'bg-slate-100 text-slate-600 border-slate-200';
  }
}