import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

export type GraphNodeAccent =
  | 'slate'
  | 'indigo'
  | 'sky'
  | 'cyan'
  | 'amber'
  | 'emerald'
  | 'violet'
  | 'purple'
  | 'rose';

const ACCENT_CARD_CLASSES: Record<GraphNodeAccent, string> = {
  slate:
    'border border-slate-200 border-l-[3px] border-l-slate-400 bg-white hover:border-slate-300',
  indigo:
    'border border-indigo-200/85 border-l-[3px] border-l-indigo-400 bg-indigo-50/15 hover:border-indigo-300 hover:bg-white',
  sky: 'border border-sky-300 border-l-[3px] border-l-sky-500 bg-sky-50/25 hover:border-sky-400 hover:bg-white',
  cyan:
    'border border-cyan-200/90 border-l-[3px] border-l-cyan-500 bg-cyan-50/20 hover:border-cyan-300 hover:bg-white',
  amber:
    'border border-amber-300/90 border-l-[3px] border-l-amber-500 bg-amber-50/35 hover:border-amber-400',
  emerald:
    'border border-emerald-200/90 border-l-[3px] border-l-emerald-500 bg-emerald-50/20 hover:border-emerald-300 hover:bg-white',
  violet:
    'border border-violet-200/90 border-l-[3px] border-l-violet-400 bg-violet-50/20 hover:border-violet-300 hover:bg-white',
  purple:
    'border border-purple-200/90 border-l-[3px] border-l-purple-400 bg-purple-50/25 hover:border-purple-300 hover:bg-white',
  rose:
    'border border-rose-200/90 border-l-[3px] border-l-rose-400 bg-rose-50/20 hover:border-rose-300 hover:bg-white',
};

const ACCENT_PILL_CLASSES: Record<GraphNodeAccent, string> = {
  slate: 'bg-slate-100 text-slate-700 border-slate-200',
  indigo: 'bg-indigo-50 text-indigo-800 border-indigo-200',
  sky: 'bg-sky-100 text-sky-900 border-sky-300',
  cyan: 'bg-cyan-50 text-cyan-800 border-cyan-200',
  amber: 'bg-amber-100 text-amber-900 border-amber-300',
  emerald: 'bg-emerald-50 text-emerald-800 border-emerald-200',
  violet: 'bg-violet-50 text-violet-800 border-violet-200',
  purple: 'bg-purple-50 text-purple-800 border-purple-200',
  rose: 'bg-rose-50 text-rose-800 border-rose-200',
};

@Component({
  selector: 'ui-graph-node-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  styles: [
    `
      :host {
        display: block;
      }
      @keyframes ui-graph-frontier-breathe {
        0%,
        100% {
          box-shadow:
            0 1px 2px rgba(15, 23, 42, 0.05),
            0 0 0 2px rgba(56, 189, 248, 0.16);
          border-color: rgba(56, 189, 248, 0.72);
        }
        50% {
          box-shadow:
            0 4px 12px rgba(14, 165, 233, 0.12),
            0 0 0 4px rgba(56, 189, 248, 0.3);
          border-color: rgba(14, 165, 233, 0.95);
        }
      }
      .ui-graph-pulse {
        animation: ui-graph-frontier-breathe 3.2s ease-in-out infinite;
      }
      @media (prefers-reduced-motion: reduce) {
        .ui-graph-pulse {
          animation: none;
          box-shadow: 0 0 0 3px rgba(56, 189, 248, 0.28);
          border-color: rgba(14, 165, 233, 0.9);
        }
      }
    `,
  ],
  template: `
    <div
      [class]="cardClasses()"
      [style.width.px]="width()"
      [style.min-height.px]="minHeight()"
    >
      <div class="flex items-center justify-between gap-1.5">
        <div class="flex items-center gap-1.5 min-w-0">
          @if (kindLabel()) {
            <span
              [class]="
                'text-[10px] font-mono font-bold uppercase px-1.5 py-0.5 rounded border truncate ' +
                pillClasses()
              "
            >
              {{ kindLabel() }}
            </span>
          }
          @if (shortId()) {
            <span class="text-[10px] font-mono text-gray-400 shrink-0">
              {{ shortId() }}
            </span>
          }
        </div>

        @if (badge()) {
          <span
            class="text-[9px] font-mono font-bold uppercase px-1.5 py-0.5 rounded bg-white/90 text-gray-700 border border-gray-200 shrink-0"
          >
            {{ badge() }}
          </span>
        }
      </div>

      <div class="min-w-0">
        <div
          class="text-xs font-bold text-gray-900 truncate"
          [title]="title()"
        >
          {{ title() }}
        </div>
        @if (subtitle()) {
          <p class="text-[11px] text-gray-600 line-clamp-2 m-0 mt-0.5 leading-snug">
            {{ subtitle() }}
          </p>
        }
      </div>

      <ng-content></ng-content>
    </div>
  `,
})
export class GraphNodeCardComponent {
  public title = input.required<string>();
  public subtitle = input<string>('');
  public kindLabel = input<string>('');
  public shortId = input<string>('');
  public badge = input<string>('');
  public accent = input<GraphNodeAccent>('slate');
  public selected = input<boolean>(false);
  public dashed = input<boolean>(false);
  public pulsing = input<boolean>(false);
  public width = input<number>(280);
  public minHeight = input<number>(116);

  public pillClasses = computed<string>(
    () => ACCENT_PILL_CLASSES[this.accent()] ?? ACCENT_PILL_CLASSES.slate,
  );

  public cardClasses = computed<string>(() => {
    const base =
      'rounded-xl shadow-sm p-3.5 text-left transition-all flex flex-col justify-between gap-2 font-sans ';
    if (this.selected()) {
      return (
        base + 'border-2 border-indigo-600 ring-2 ring-indigo-300 bg-white shadow-md'
      );
    }
    if (this.pulsing()) {
      return (
        base +
        'border border-sky-400 border-l-[3px] border-l-sky-500 bg-sky-50/30 ui-graph-pulse'
      );
    }
    if (this.dashed()) {
      return (
        base +
        'border-2 border-dashed border-slate-300 bg-white/85 hover:border-indigo-400 hover:bg-white'
      );
    }
    return (
      base +
      (ACCENT_CARD_CLASSES[this.accent()] ?? ACCENT_CARD_CLASSES.slate) +
      ' hover:shadow-md'
    );
  });
}