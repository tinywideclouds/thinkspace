import { Component, input } from '@angular/core';
import { CommonModule } from '@angular/common';

export interface WaveLaneColumn {
  key: string;
  title: string;
  subtitle?: string;
  x: number;
  width: number;
  badge?: string;
  accent?: 'default' | 'indigo' | 'amber' | 'emerald';
}

@Component({
  selector: 'llm-wave-lanes',
  standalone: true,
  imports: [CommonModule],
  host: {
    class: 'absolute top-0 left-0 w-full h-full pointer-events-none z-0',
  },
  template: `
    @for (lane of lanes(); track lane.key) {
      <div
        class="absolute top-0 bottom-0 border-r border-dashed border-gray-200/90 flex flex-col"
        [style.left.px]="lane.x"
        [style.width.px]="lane.width">
        <div class="px-3 py-2 border-b border-gray-200/70 bg-white/60 flex items-center justify-between gap-2">
          <div class="min-w-0">
            <div class="text-[10px] font-bold uppercase tracking-wider text-gray-600 truncate">
              {{ lane.title }}
            </div>
            @if (lane.subtitle) {
              <div class="text-[10px] text-gray-400 truncate">
                {{ lane.subtitle }}
              </div>
            }
          </div>
          @if (lane.badge) {
            <span
              class="text-[9px] font-mono font-bold px-1.5 py-0.5 rounded border shrink-0"
              [ngClass]="lane.accent === 'amber'
                ? 'bg-amber-50 text-amber-800 border-amber-200'
                : lane.accent === 'emerald'
                  ? 'bg-emerald-50 text-emerald-800 border-emerald-200'
                  : 'bg-indigo-50 text-indigo-700 border-indigo-200'">
              {{ lane.badge }}
            </span>
          }
        </div>
      </div>
    }
  `,
})
export class WaveLanesComponent {
  public lanes = input.required<WaveLaneColumn[]>();
}