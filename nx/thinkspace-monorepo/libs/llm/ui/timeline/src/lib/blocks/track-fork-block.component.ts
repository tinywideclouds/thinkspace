import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { TrackForkViewModel } from '@org/llm-domain-chat';

@Component({
  selector: 'llm-track-fork-block',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block w-full my-1.5' },
  template: `
    @let vm = fork();
    <div class="flex items-center gap-3 w-full py-1 select-none">
      <div
        [class]="vm.direction === 'origin'
          ? 'flex-1 border-t border-dashed border-indigo-300/90'
          : 'flex-1 border-t border-dashed border-violet-300/90'">
      </div>

      <button
        type="button"
        (click)="switchTrack.emit(vm.targetTrack)"
        [title]="vm.direction === 'origin'
          ? 'Switch back to parent track ' + vm.targetTrack
          : 'Switch to forked conversation track ' + vm.targetTrack"
        [class]="vm.direction === 'origin'
          ? 'px-3.5 py-1 rounded-full bg-indigo-50/90 hover:bg-indigo-100 border border-indigo-300 text-xs font-mono font-semibold text-indigo-900 shadow-2xs cursor-pointer transition-colors flex items-center gap-2 max-w-full'
          : 'px-3.5 py-1 rounded-full bg-violet-50/90 hover:bg-violet-100 border border-violet-300 text-xs font-mono font-semibold text-violet-900 shadow-2xs cursor-pointer transition-colors flex items-center gap-2 max-w-full'">
        @if (vm.direction === 'origin') {
          <span class="font-bold">⑂ Branched from {{ vm.targetTrack }}</span>
          <span class="px-1.5 py-0.2 rounded-full text-[10px] uppercase tracking-wider bg-white/90 border border-indigo-200 text-indigo-800">
            Switch ←
          </span>
        } @else {
          <span class="font-bold">⑂ Forked track</span>
          <span class="text-violet-700/90">· {{ vm.targetTrack }}</span>
          <span class="px-1.5 py-0.2 rounded-full text-[10px] uppercase tracking-wider bg-white/90 border border-violet-200 text-violet-800">
            Open →
          </span>
        }
      </button>

      <div
        [class]="vm.direction === 'origin'
          ? 'flex-1 border-t border-dashed border-indigo-300/90'
          : 'flex-1 border-t border-dashed border-violet-300/90'">
      </div>
    </div>
  `,
})
export class TrackForkBlockComponent {
  public fork = input.required<TrackForkViewModel>();
  public switchTrack = output<string>();
}