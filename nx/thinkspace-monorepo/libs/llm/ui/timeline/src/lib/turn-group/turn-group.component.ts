import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { TagRibbonComponent } from '../tag-ribbon.component';

@Component({
  selector: 'llm-turn-group',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [TagRibbonComponent],
  host: { class: 'block w-full' },
  template: `
    <div
      [class]="(isEditMode()
        ? 'group/turn relative flex w-full transition-all duration-300 rounded-xl ring-2 ring-blue-400 bg-blue-50/30 shadow-sm my-2 p-2'
        : isHighlighted()
          ? 'group/turn relative flex w-full transition-all duration-300 rounded-xl ring-2 ring-indigo-400 bg-indigo-50/35 p-1.5'
          : 'group/turn relative flex w-full transition-all duration-300 rounded-xl')
        + (isEditMode() && !isSelected() ? ' opacity-50 grayscale' : '')">

      @if (isEditMode()) {
        <div class="absolute -left-6 top-6 z-20">
          <input
            type="checkbox"
            class="w-4 h-4 cursor-pointer accent-blue-600"
            [checked]="isSelected()"
            (change)="selectionToggled.emit()">
        </div>
      }

      @if (pinnedUI() || pinnedContext()) {
        <div
          [class]="isFocusMode()
            ? 'absolute right-2 -top-2.5 z-20 flex items-center gap-1 transition-opacity duration-150 opacity-0 group-hover/turn:opacity-100'
            : 'absolute right-2 -top-2.5 z-20 flex items-center gap-1 transition-opacity duration-150 opacity-100'">
          @if (pinnedContext()) {
            <span
              title="Pinned in LLM Context & UI"
              class="px-1.5 py-0.5 rounded-full text-[9px] font-mono font-bold bg-amber-100 text-amber-900 border border-amber-300 shadow-2xs">
              🧠 Pinned LLM
            </span>
          } @else {
            <span
              title="Pinned in UI (protected from DOM unload)"
              class="px-1.5 py-0.5 rounded-full text-[9px] font-mono font-bold bg-indigo-100 text-indigo-800 border border-indigo-200 shadow-2xs">
              📌 Pinned UI
            </span>
          }
        </div>
      }

      @if (tags().length > 0) {
        <div
          [class]="isFocusMode()
            ? 'absolute left-0 top-0 bottom-0 -ml-3 z-10 transition-opacity duration-150 opacity-0 group-hover/turn:opacity-100'
            : 'absolute left-0 top-0 bottom-0 -ml-3 z-10 transition-opacity duration-150 opacity-100'">
          <llm-tag-ribbon [tags]="tags()"></llm-tag-ribbon>
        </div>
      }

      <div class="flex-1 flex flex-col gap-2 w-full relative z-10 pl-2">
        <ng-content></ng-content>

        @if ((showTurnTagFooter() && tags().length > 0) || (allowAsideFork() && !isEditMode())) {
          <div
            [class]="isFocusMode()
              ? 'flex items-center justify-between gap-2 flex-wrap pt-0.5 transition-opacity duration-150 opacity-0 group-hover/turn:opacity-100'
              : 'flex items-center justify-between gap-2 flex-wrap pt-0.5 transition-opacity duration-150 opacity-100'">

            <div>
              @if (allowAsideFork() && !isEditMode()) {
                <button
                  type="button"
                  (click)="onAsideClick($event)"
                  title="Ask a side question from this point without polluting main context"
                  style="font-size: calc(0.64rem * var(--llm-font-scale, 1))"
                  class="opacity-0 group-hover/turn:opacity-100 focus:opacity-100 px-2 py-0.5 rounded-full font-mono font-semibold border bg-teal-50/80 hover:bg-teal-100 text-teal-800 border-teal-200 hover:border-teal-300 cursor-pointer transition-all">
                  ⑂ Aside
                </button>
              }
            </div>

            @if (showTurnTagFooter() && tags().length > 0) {
              <div class="flex gap-1.5 flex-wrap justify-end">
                @for (tag of tags(); track tag) {
                  <button
                    type="button"
                    (mouseenter)="tagHover.emit(tag)"
                    (mouseleave)="tagHover.emit(null)"
                    (click)="tagClick.emit(tag)"
                    style="font-size: calc(0.64rem * var(--llm-font-scale, 1))"
                    class="px-2 py-0.5 font-mono font-semibold rounded-full border bg-white text-gray-500 border-gray-200 hover:bg-indigo-50 hover:text-indigo-700 hover:border-indigo-300 cursor-pointer transition-colors">
                    #{{ tag }}
                  </button>
                }
              </div>
            }
          </div>
        }
      </div>
    </div>
  `,
})
export class TurnGroupComponent {
  public isEditMode = input.required<boolean>();
  public isSelected = input.required<boolean>();
  public tags = input<string[]>([]);
  public showTurnTagFooter = input<boolean>(false);
  public isHighlighted = input<boolean>(false);
  public pinnedUI = input<boolean>(false);
  public pinnedContext = input<boolean>(false);
  public isFocusMode = input<boolean>(false);
  public allowAsideFork = input<boolean>(false);

  public selectionToggled = output<void>();
  public tagHover = output<string | null>();
  public tagClick = output<string>();
  public asideForkRequested = output<void>();

  public onAsideClick(event: Event): void {
    event.stopPropagation();
    this.asideForkRequested.emit();
  }
}