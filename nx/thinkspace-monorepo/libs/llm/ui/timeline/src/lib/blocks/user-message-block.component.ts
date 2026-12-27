import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
  signal,
} from '@angular/core';
import { ContextSource, parseContextSourcesMetadata } from '@org/llm-domain-chat';
import { InlineEditComposerComponent } from '../inline-edit-composer.component';

export interface PromptInlineEditEvent {
  eventId: string;
  newText: string;
}

@Component({
  selector: 'llm-user-message-block',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [InlineEditComposerComponent],
  host: { class: 'block w-full' },
  template: `
    @if (isEditing()) {
      <llm-inline-edit-composer
        [initialText]="content()"
        (save)="onSave($event)"
        (exit)="isEditing.set(false)">
      </llm-inline-edit-composer>
    } @else {
      <div class="flex flex-col">
        <div
          [class]="showRetryBanner()
            ? 'p-4 rounded-xl border ml-8 shadow-sm relative group transition-all duration-200 bg-amber-50/60 border-amber-300'
            : 'p-4 rounded-xl border ml-8 shadow-sm relative group transition-all duration-200 bg-blue-50 border-blue-200'">
          <div class="flex justify-between items-start gap-2 mb-2">
            <div class="flex items-center gap-2 flex-wrap">
              <strong
                [class]="showRetryBanner()
                  ? 'block text-[11px] font-bold uppercase tracking-wider text-amber-800'
                  : 'block text-[11px] font-bold uppercase tracking-wider text-blue-700'">
                User
              </strong>

              @if (showRetryBanner()) {
                <span
                  [title]="deliveryError() || 'This prompt has no model response yet.'"
                  class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-bold bg-amber-100 text-amber-900 border border-amber-300">
                  <span>!</span>
                  <span>{{ failureBadgeLabel() }}</span>
                </span>
              }
            </div>

            <div class="flex items-center gap-2">
              @if (showRetryBanner()) {
                <button
                  type="button"
                  (click)="onRetry()"
                  aria-label="Retry unanswered prompt"
                  [title]="deliveryError() || 'Retry this prompt without duplicating it'"
                  class="px-2.5 py-1 rounded-md bg-white hover:bg-amber-100 border border-amber-300 text-[10px] font-bold uppercase tracking-wider text-amber-900 shadow-2xs cursor-pointer transition-colors flex items-center gap-1">
                  <span>↻ Retry</span>
                </button>
              }

              @if (isEditMode()) {
                <div class="flex gap-2 opacity-0 group-hover:opacity-100 transition-opacity">
                  <button
                    type="button"
                    (click)="isEditing.set(true)"
                    class="px-2 py-1 bg-white border border-blue-200 rounded text-[10px] font-bold text-blue-600 hover:bg-blue-100 transition-colors shadow-sm cursor-pointer">
                    ✏️ Edit
                  </button>
                  <button
                    type="button"
                    (click)="onFork()"
                    class="px-2 py-1 bg-white border border-blue-200 rounded text-[10px] font-bold text-blue-600 hover:bg-blue-100 transition-colors shadow-sm cursor-pointer">
                    🌿 Fork
                  </button>
                </div>
              }
            </div>
          </div>

          <div
            [class]="showRetryBanner()
              ? 'whitespace-pre-wrap leading-relaxed text-amber-950'
              : 'whitespace-pre-wrap leading-relaxed text-blue-900'"
            style="font-size: calc(0.875rem * var(--llm-font-scale, 1))">
            {{ content() }}
          </div>

          @if (deliveryError()) {
            <div class="mt-2.5 text-[11px] font-mono text-amber-800/90 bg-white/75 border border-amber-200/80 rounded-md px-2.5 py-1.5 line-clamp-2">
              {{ deliveryError() }}
            </div>
          }

          @if (transitionedTo(); as targetState) {
            <div class="mt-3 flex items-center">
              <span class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md bg-blue-100 text-blue-800 text-[10px] font-bold uppercase tracking-wider border border-blue-200 shadow-sm select-none">
                ⚡ Transitioned to: {{ targetState }}
              </span>
            </div>
          }
        </div>

        @if (attachedSources().length > 0) {
          <div
            aria-label="Attached context sources"
            class="ml-8 mt-1.5 px-1 flex items-center justify-end gap-1.5 flex-wrap">
            @for (src of attachedSources(); track src.url) {
              <a
                [href]="src.url"
                target="_blank"
                rel="noopener noreferrer"
                [title]="src.description || src.url"
                style="font-size: calc(0.68rem * var(--llm-font-scale, 1))"
                class="inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full bg-sky-50/90 hover:bg-sky-100 text-sky-900 border border-sky-200 hover:border-sky-300 font-semibold no-underline shadow-2xs transition-colors max-w-full">
                <span class="px-1 rounded bg-white border border-sky-200 font-serif text-[9px] font-bold text-sky-800 shrink-0">
                  {{ src.kind === 'wikipedia' ? 'W' : '🌐' }}
                </span>
                <span class="truncate max-w-[30ch]">{{ src.title || src.url }}</span>
                <span class="text-[10px] text-sky-600 shrink-0">↗</span>
              </a>
            }
          </div>
        }
      </div>
    }
  `,
})
export class UserMessageBlockComponent {
  public id = input.required<string>();
  public content = input.required<string>();
  public metadata = input<Record<string, string>>({});
  public isEditMode = input<boolean>(false);
  public isUnanswered = input<boolean>(false);
  public suppressTransitionBadge = input<boolean>(false);

  public retryRequested = output<string>();
  public inlineEditSaved = output<PromptInlineEditEvent>();
  public forkRequested = output<string>();

  public isEditing = signal<boolean>(false);

  public attachedSources = computed<ContextSource[]>(() =>
    parseContextSourcesMetadata(this.metadata())
  );

  public transitionedTo = computed<string | null>(() => {
    if (this.suppressTransitionBadge()) {
      return null;
    }
    return this.metadata()?.['transitioned_to']?.trim() || null;
  });

  public deliveryStatus = computed<string>(() =>
    (this.metadata()?.['delivery_status'] || '').trim().toLowerCase()
  );

  public isExplicitFailure = computed<boolean>(() => {
    const st = this.deliveryStatus();
    return st === 'failed' || st === 'interrupted';
  });

  public failureBadgeLabel = computed<string>(() => {
    const st = this.deliveryStatus();
    if (st === 'interrupted') {
      return 'Interrupted';
    }
    if (st === 'failed') {
      return 'Not delivered';
    }
    return 'No response';
  });

  public deliveryError = computed<string>(
    () => (this.metadata()?.['delivery_error'] || '').trim()
  );

  public showRetryBanner = computed<boolean>(
    () => this.isExplicitFailure() || this.isUnanswered()
  );

  public onRetry(): void {
    this.retryRequested.emit(this.id());
  }

  public onSave(newText: string): void {
    this.inlineEditSaved.emit({ eventId: this.id(), newText });
    this.isEditing.set(false);
  }

  public onFork(): void {
    this.forkRequested.emit(this.id());
  }
}