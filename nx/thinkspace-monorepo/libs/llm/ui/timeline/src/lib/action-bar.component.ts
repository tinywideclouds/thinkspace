import {
  ChangeDetectionStrategy,
  Component,
  input,
  output,
  signal,
} from '@angular/core';

export type TimelineBulkAction =
  | 'tag'
  | 'tombstone'
  | 'detach'
  | 'fork'
  | 'pin_ui'
  | 'pin_context';

export interface TimelineBatchTagSubmitEvent {
  addTags?: string[];
  removeTags?: string[];
  replaceTags?: string[];
  clearExisting?: boolean;
}

function parseTagList(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,\n]+/)) {
    const cleaned = part
      .trim()
      .replace(/^\[|\]$/g, '')
      .replace(/^#+/, '')
      .trim()
      .toLowerCase();
    if (cleaned && !seen.has(cleaned)) {
      seen.add(cleaned);
      out.push(cleaned);
    }
  }
  return out;
}

@Component({
  selector: 'llm-action-bar',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div
      [class]="(position() === 'top' ? 'top-6 ' : 'bottom-6 ')
        + 'absolute left-1/2 -translate-x-1/2 z-50 flex flex-col gap-2 bg-gray-900 text-white px-5 py-2.5 rounded-2xl shadow-2xl transition-all duration-300 border border-gray-700 max-w-[95vw]'">

      <div class="flex items-center gap-3">
        <div class="flex items-center gap-2 pr-3 border-r border-gray-600 shrink-0">
          <span class="flex items-center justify-center bg-blue-600 w-6 h-6 rounded-full text-xs font-bold">
            {{ selectedCount() }}
          </span>
          <span class="text-xs font-bold tracking-wider uppercase text-gray-300">Turns Selected</span>
        </div>

        <div class="flex gap-1.5 items-center flex-wrap">
          <button
            type="button"
            (click)="onTagButtonClick()"
            [attr.aria-expanded]="isTagEditorOpen()"
            [class]="(isTagEditorOpen()
              ? 'bg-indigo-600 text-white'
              : 'bg-gray-800 hover:bg-gray-700')
              + ' px-3 py-1.5 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap'">
            🏷️ Tag Context
          </button>
          <button
            type="button"
            (click)="actionRequested.emit('tombstone')"
            title="Soft-hide turns (reversible via Restore; keeps graph index)"
            class="px-3 py-1.5 bg-gray-800 hover:bg-amber-900/50 hover:text-amber-200 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
            🪦 Tombstone
          </button>
          <button
            type="button"
            (click)="actionRequested.emit('detach')"
            title="Permanently excise turns from graph & lens indexes while preserving disk audit trail"
            class="px-3 py-1.5 bg-gray-800 hover:bg-red-900/60 hover:text-red-300 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
            ✂️ Detach
          </button>
          <button
            type="button"
            (click)="actionRequested.emit('fork')"
            class="px-3 py-1.5 bg-gray-800 hover:bg-blue-900/50 hover:text-blue-300 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
            🌿 Fork Branch
          </button>
          <button
            type="button"
            (click)="actionRequested.emit('pin_ui')"
            title="Keep selected turns mounted in the UI (never unload into a gap)"
            class="px-3 py-1.5 bg-gray-800 hover:bg-indigo-900/60 hover:text-indigo-200 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
            📌 Pin UI
          </button>
          <button
            type="button"
            (click)="actionRequested.emit('pin_context')"
            title="Keep selected turns in both the UI and the LLM prompt context"
            class="px-3 py-1.5 bg-gray-800 hover:bg-amber-900/60 hover:text-amber-200 rounded text-xs font-bold transition-colors cursor-pointer whitespace-nowrap">
            🧠 Pin LLM
          </button>
        </div>

        <button
          type="button"
          (click)="onCancel()"
          class="ml-1 pl-3 border-l border-gray-600 text-gray-400 hover:text-white text-xs font-bold tracking-widest uppercase transition-colors cursor-pointer">
          Cancel
        </button>
      </div>

      @if (isTagEditorOpen()) {
        <div
          role="region"
          aria-label="Batch update turn tags"
          class="pt-2 border-t border-gray-700 flex flex-col gap-2 text-xs">
          @if (existingTags().length > 0 && !replaceExisting()) {
            <div class="flex items-center gap-1.5 flex-wrap">
              <span class="text-[10px] font-bold uppercase tracking-wider text-gray-400">
                Existing (click to remove):
              </span>
              @for (tag of existingTags(); track tag) {
                @let markedRemove = markedForRemoval().has(tag);
                <button
                  type="button"
                  (click)="toggleRemoveTag(tag)"
                  [class]="(markedRemove
                    ? 'bg-red-900/80 text-red-200 border-red-500 line-through'
                    : 'bg-gray-800 text-gray-200 border-gray-600 hover:border-red-400')
                    + ' px-2 py-0.5 rounded-full font-mono text-[11px] border cursor-pointer transition-colors'">
                  #{{ tag }} {{ markedRemove ? '✕' : '×' }}
                </button>
              }
            </div>
          }

          <div class="flex items-center gap-2 flex-wrap">
            <input
              type="text"
              aria-label="Batch tags to add or replace"
              [value]="tagDraft()"
              (input)="onTagDraftInput($event)"
              (keydown.enter)="$event.preventDefault(); submitTagBatch()"
              [placeholder]="replaceExisting()
                ? 'Replace tags with (leave empty to clear all)...'
                : 'Add tags (comma-separated, e.g. sinners, blues)...'"
              class="flex-1 min-w-[220px] px-2.5 py-1 rounded bg-gray-800 border border-gray-600 text-white font-mono text-xs focus:outline-none focus:ring-2 focus:ring-indigo-500" />

            <label class="inline-flex items-center gap-1.5 text-[11px] text-gray-300 cursor-pointer select-none">
              <input
                type="checkbox"
                class="accent-indigo-500 cursor-pointer"
                [checked]="replaceExisting()"
                (change)="toggleReplaceExisting()" />
              <span>Replace existing</span>
            </label>

            <button
              type="button"
              (click)="submitTagBatch()"
              class="px-3 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white text-xs font-bold cursor-pointer transition-colors">
              Apply Tags
            </button>
          </div>
        </div>
      }
    </div>
  `,
})
export class ActionBarComponent {
  public selectedCount = input.required<number>();
  public position = input<'top' | 'bottom'>('top');
  public existingTags = input<ReadonlyArray<string>>([]);

  public actionRequested = output<TimelineBulkAction>();
  public tagBatchSubmitted = output<TimelineBatchTagSubmitEvent>();
  public cancelRequested = output<void>();

  public isTagEditorOpen = signal<boolean>(false);
  public tagDraft = signal<string>('');
  public replaceExisting = signal<boolean>(false);
  public markedForRemoval = signal<Set<string>>(new Set());

  public onTagButtonClick(): void {
    const next = !this.isTagEditorOpen();
    this.isTagEditorOpen.set(next);
    if (next) {
      this.tagDraft.set('');
      this.replaceExisting.set(false);
      this.markedForRemoval.set(new Set());
    }
    this.actionRequested.emit('tag');
  }

  public onTagDraftInput(event: Event): void {
    this.tagDraft.set((event.target as HTMLInputElement).value);
  }

  public toggleReplaceExisting(): void {
    this.replaceExisting.update((v) => !v);
  }

  public toggleRemoveTag(tag: string): void {
    this.markedForRemoval.update((cur) => {
      const next = new Set(cur);
      if (next.has(tag)) {
        next.delete(tag);
      } else {
        next.add(tag);
      }
      return next;
    });
  }

  public submitTagBatch(): void {
    const parsed = parseTagList(this.tagDraft());
    if (this.replaceExisting()) {
      this.tagBatchSubmitted.emit({
        replaceTags: parsed,
        clearExisting: true,
      });
    } else {
      const removeTags = Array.from(this.markedForRemoval());
      if (parsed.length === 0 && removeTags.length === 0) {
        return;
      }
      this.tagBatchSubmitted.emit({
        ...(parsed.length > 0 ? { addTags: parsed } : {}),
        ...(removeTags.length > 0 ? { removeTags } : {}),
      });
    }
    this.isTagEditorOpen.set(false);
    this.tagDraft.set('');
    this.markedForRemoval.set(new Set());
  }

  public onCancel(): void {
    this.isTagEditorOpen.set(false);
    this.cancelRequested.emit();
  }
}