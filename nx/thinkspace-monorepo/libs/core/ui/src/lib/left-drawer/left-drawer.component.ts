import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  inject,
  input,
  output,
} from '@angular/core';

export interface LeftDrawerEdgeTab {
  id: string;
  icon: string;
  label: string;
  badgeCount?: number;
  accent?: 'blue' | 'indigo';
  ariaLabel?: string;
}

@Component({
  selector: 'ui-left-drawer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <!-- Collapsed Left-Edge Baby Tabs -->
    @if (!activeTabId()) {
      <div class="absolute left-0 top-12 z-40 flex flex-col gap-2">
        @for (tab of edgeTabs(); track tab.id) {
          <button
            type="button"
            (click)="tabSelected.emit(tab.id)"
            [attr.aria-label]="tab.ariaLabel || ('Open ' + tab.label)"
            [title]="tab.ariaLabel || ('Open ' + tab.label)"
            [class]="tab.accent === 'blue'
              ? 'px-2 py-2.5 rounded-r-xl bg-white/95 border border-l-0 border-gray-200 shadow-md flex flex-col items-center gap-1 cursor-pointer transition-all group hover:bg-blue-50 hover:border-blue-300'
              : 'px-2 py-2.5 rounded-r-xl bg-white/95 border border-l-0 border-gray-200 shadow-md flex flex-col items-center gap-1 cursor-pointer transition-all group hover:bg-indigo-50 hover:border-indigo-300'">
            <span style="font-size: calc(0.85rem * var(--llm-font-scale, 1))">{{ tab.icon }}</span>
            <span
              style="font-size: calc(0.6rem * var(--llm-font-scale, 1))"
              [class]="tab.accent === 'blue'
                ? 'font-bold uppercase tracking-widest text-gray-600 [writing-mode:vertical-rl] rotate-180 group-hover:text-blue-700'
                : 'font-bold uppercase tracking-widest text-gray-600 [writing-mode:vertical-rl] rotate-180 group-hover:text-indigo-700'">
              {{ tab.label }}
            </span>
            @if ((tab.badgeCount ?? 0) > 0) {
              <span
                style="font-size: calc(0.6rem * var(--llm-font-scale, 1))"
                [class]="tab.accent === 'blue'
                  ? 'px-1.5 py-0.5 font-mono font-bold rounded-full bg-blue-100 text-blue-800'
                  : 'px-1.5 py-0.5 font-mono font-bold rounded-full bg-indigo-100 text-indigo-800'">
                {{ tab.badgeCount }}
              </span>
            }
          </button>
        }
      </div>
    }

    <!-- Shared Slide-Over Drawer Shell (Projects Whichever Independent Panel Is Active) -->
    <aside
      [attr.aria-label]="ariaLabel()"
      style="width: min(calc(22rem * var(--llm-font-scale, 1)), 85%)"
      [class]="activeTabId()
        ? 'absolute left-0 top-0 bottom-0 z-40 bg-white border-r border-gray-200 shadow-xl flex flex-col font-sans transition-transform duration-200 ease-out translate-x-0'
        : 'absolute left-0 top-0 bottom-0 z-40 bg-white border-r border-gray-200 shadow-xl flex flex-col font-sans transition-transform duration-200 ease-out -translate-x-full pointer-events-none'">

      @if (activeTabId() && edgeTabs().length > 1) {
        <div class="px-3 pt-2 pb-1.5 bg-gray-100/80 border-b border-gray-200 flex items-center justify-between gap-1.5 shrink-0">
          <div class="inline-flex items-center bg-gray-200/80 p-0.5 rounded-lg" role="tablist">
            @for (tab of edgeTabs(); track tab.id) {
              @let isActive = activeTabId() === tab.id;
              <button
                type="button"
                role="tab"
                [attr.aria-selected]="isActive"
                (click)="tabSelected.emit(tab.id)"
                style="font-size: calc(0.66rem * var(--llm-font-scale, 1))"
                [class]="isActive
                  ? 'px-2.5 py-0.5 rounded-md font-bold flex items-center gap-1.5 cursor-pointer transition-all bg-white text-gray-900 shadow-2xs'
                  : 'px-2.5 py-0.5 rounded-md font-bold flex items-center gap-1.5 cursor-pointer transition-all text-gray-500 hover:text-gray-900'">
                <span>{{ tab.icon }}</span>
                <span>{{ tab.label }}</span>
                @if ((tab.badgeCount ?? 0) > 0) {
                  <span class="px-1.5 py-px rounded-full text-[10px] font-mono bg-gray-100 text-gray-600">
                    {{ tab.badgeCount }}
                  </span>
                }
              </button>
            }
          </div>

          <button
            type="button"
            (click)="closed.emit()"
            aria-label="Close side drawer"
            title="Collapse drawer"
            class="w-6 h-6 flex items-center justify-center rounded text-gray-400 hover:text-gray-800 hover:bg-gray-200/70 text-base leading-none cursor-pointer">
            ‹
          </button>
        </div>
      }

      <div class="flex-1 min-h-0 flex flex-col overflow-hidden">
        <ng-content></ng-content>
      </div>
    </aside>
  `,
})
export class LeftDrawerComponent {
  private hostEl = inject(ElementRef<HTMLElement>);

  public activeTabId = input<string | null>(null);
  public edgeTabs = input<LeftDrawerEdgeTab[]>([]);
  public ariaLabel = input<string>('Side Drawer');

  public tabSelected = output<string>();
  public closed = output<void>();

  public getPanelWidth(): number {
    const aside = this.hostEl.nativeElement.querySelector('aside') as HTMLElement | null;
    return aside?.offsetWidth || 0;
  }
}