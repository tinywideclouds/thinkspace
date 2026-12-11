import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { TimelineGapItem } from '@org/llm-domain-chat';

@Component({
  selector: 'llm-timeline-gap-block',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block w-full my-2' },
  template: `
    <div class="flex items-center gap-3 w-full py-1.5 select-none">
      <div class="flex-1 border-t border-dashed border-slate-300"></div>

      <button
        type="button"
        (click)="loadGap.emit(gap())"
        class="px-3.5 py-1 rounded-full bg-white hover:bg-indigo-50 border border-slate-300 hover:border-indigo-300 text-xs font-mono font-semibold text-slate-600 hover:text-indigo-700 shadow-2xs cursor-pointer transition-colors flex items-center gap-2">
        <span class="tracking-widest font-bold">⋯</span>
        @if (gap().isTrailing) {
          <span>Newer turns unloaded · Jump to live tail ↓</span>
        } @else {
          <span>Intermediate messages hidden · Load gap</span>
        }
      </button>

      <div class="flex-1 border-t border-dashed border-slate-300"></div>
    </div>
  `,
})
export class TimelineGapBlockComponent {
  public gap = input.required<TimelineGapItem>();
  public loadGap = output<TimelineGapItem>();
}