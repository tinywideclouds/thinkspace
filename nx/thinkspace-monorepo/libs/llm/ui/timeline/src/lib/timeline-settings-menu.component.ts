import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  inject,
  input,
  output,
  signal,
} from '@angular/core';

@Component({
  selector: 'llm-timeline-settings-menu',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class: 'block',
    '(document:click)': 'onDocumentClick($event)',
    '(document:keydown.escape)': 'closeMenu()',
  },
  template: `
    <div class="relative">
      <button
        type="button"
        (click)="toggleMenu()"
        [attr.aria-expanded]="isOpen()"
        aria-label="Timeline display settings"
        title="Timeline settings"
        class="flex items-center justify-center w-8 h-8 rounded-lg bg-white/85 backdrop-blur-sm border border-gray-200 text-gray-500 hover:text-gray-800 hover:bg-white shadow-sm transition-colors cursor-pointer">
        <svg class="w-4 h-4" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true">
          <path fill-rule="evenodd" d="M7.84 1.804A1 1 0 0 1 8.82 1h2.36a1 1 0 0 1 .98.804l.331 1.652a6.993 6.993 0 0 1 1.929 1.115l1.598-.54a1 1 0 0 1 1.186.447l1.18 2.044a1 1 0 0 1-.205 1.251l-1.267 1.113a7.047 7.047 0 0 1 0 2.228l1.267 1.113a1 1 0 0 1 .206 1.25l-1.18 2.045a1 1 0 0 1-1.187.447l-1.598-.54a6.993 6.993 0 0 1-1.929 1.115l-.33 1.652a1 1 0 0 1-.98.804H8.82a1 1 0 0 1-.98-.804l-.331-1.652a6.993 6.993 0 0 1-1.929-1.115l-1.598.54a1 1 0 0 1-1.186-.447l-1.18-2.044a1 1 0 0 1 .205-1.251l1.267-1.114a7.05 7.05 0 0 1 0-2.227L1.821 7.773a1 1 0 0 1-.206-1.25l1.18-2.045a1 1 0 0 1 1.187-.447l1.598.54A6.992 6.992 0 0 1 7.51 3.456l.33-1.652ZM10 13a3 3 0 1 0 0-6 3 3 0 0 0 0 6Z" clip-rule="evenodd" />
        </svg>
      </button>

      @if (isOpen()) {
        <div
          role="menu"
          class="absolute right-0 mt-1.5 w-48 rounded-xl bg-white border border-gray-200 shadow-lg p-2.5 z-50 flex flex-col gap-2">
          <div class="flex items-center justify-between gap-2">
            <span class="text-[11px] font-bold uppercase tracking-wider text-gray-500 select-none">
              Font
            </span>

            <div class="inline-flex items-center rounded-lg border border-gray-200 bg-gray-50 p-0.5">
              <button
                type="button"
                aria-label="Decrease chat font size"
                [disabled]="fontScale() <= minScale()"
                (click)="decreaseFont.emit()"
                class="w-7 h-6 flex items-center justify-center rounded-md text-xs font-bold text-gray-700 hover:bg-white hover:shadow-xs disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer transition-all">
                A−
              </button>

              <button
                type="button"
                aria-label="Reset chat font size"
                title="Click to reset to 100%"
                (click)="resetFont.emit()"
                class="px-2 h-6 text-[11px] font-mono font-semibold text-gray-600 hover:text-blue-600 cursor-pointer transition-colors">
                {{ fontScale() }}%
              </button>

              <button
                type="button"
                aria-label="Increase chat font size"
                [disabled]="fontScale() >= maxScale()"
                (click)="increaseFont.emit()"
                class="w-7 h-6 flex items-center justify-center rounded-md text-xs font-bold text-gray-700 hover:bg-white hover:shadow-xs disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer transition-all">
                A+
              </button>
            </div>
          </div>
        </div>
      }
    </div>
  `,
})
export class TimelineSettingsMenuComponent {
  private hostEl = inject(ElementRef<HTMLElement>);

  public fontScale = input.required<number>();
  public minScale = input<number>(80);
  public maxScale = input<number>(150);

  public increaseFont = output<void>();
  public decreaseFont = output<void>();
  public resetFont = output<void>();

  public isOpen = signal<boolean>(false);

  public toggleMenu(): void {
    this.isOpen.update((open) => !open);
  }

  public closeMenu(): void {
    this.isOpen.set(false);
  }

  public onDocumentClick(event: MouseEvent): void {
    if (!this.isOpen()) return;
    const target = event.target as Node | null;
    if (target && !this.hostEl.nativeElement.contains(target)) {
      this.isOpen.set(false);
    }
  }
}