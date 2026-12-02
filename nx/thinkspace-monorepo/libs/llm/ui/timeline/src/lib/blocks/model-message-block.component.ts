import { Component, computed, inject, input, output, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  ContextInspectionMode,
  ContextInspectorComponent,
  MarkdownComponent,
} from '@org/llm-ui-core';
import { FileDeltaBlockComponent } from './file-delta-block/file-delta-block.component';
import {
  ChatItem,
  ContextRecipeComparison,
  FileDeltaChatItem,
} from '@org/llm-state-chat';
import { TimelineFacade } from '../timeline.facade';
import { ScrollViewportComponent } from '../scroll-viewport/scroll-viewport.component';

@Component({
  selector: 'llm-model-message-block',
  standalone: true,
  imports: [CommonModule, MarkdownComponent, FileDeltaBlockComponent, ContextInspectorComponent],
  host: { class: 'block w-full' },
  template: `
    <div
      class="rounded-xl border shadow-sm transition-all duration-300 overflow-hidden"
      [ngClass]="{
        'bg-gray-50 border-gray-200 p-4 hover:shadow-md': !isCollapsed(),
        'bg-gray-100 border-transparent p-1 h-2 opacity-40 cursor-pointer': isCollapsed(),
        'opacity-30 scale-[0.98]': isDimmed() && !isCollapsed(),
        'opacity-100 scale-100 ring-2 ring-blue-300': !isDimmed() && hasActiveTag()
      }"
    >
      @if (!isCollapsed()) {
        <div class="flex justify-between items-start gap-2 mb-3">
          <div class="flex items-center gap-2">
            <strong class="text-[11px] font-bold uppercase tracking-wider text-gray-500">
              {{ source() }}
            </strong>

            @if (recipeId()) {
              <button
                type="button"
                (click)="toggleRecipeAccordion()"
                class="px-2 py-0.5 text-[10px] font-bold rounded-full border cursor-pointer transition-colors"
                [ngClass]="isRecipeExpanded()
                  ? 'bg-indigo-600 text-white border-indigo-600'
                  : 'bg-indigo-50 text-indigo-700 border-indigo-200 hover:bg-indigo-100'">
                🧠 {{ isRecipeExpanded() ? 'Hide Context' : 'Context' }}
              </button>
            }
          </div>

          <!-- Tag Group -->
          @if (tags().length > 0) {
            <div class="flex gap-1.5 flex-wrap justify-end">
              @for (tag of tags(); track tag) {
                <span
                  class="px-2 py-0.5 text-[10px] font-mono font-semibold rounded-full border cursor-pointer transition-colors"
                  [ngClass]="activeTag() === tag ? 'bg-blue-100 text-blue-800 border-blue-300' : 'bg-white text-gray-500 border-gray-200 hover:bg-gray-100'"
                  role="button"
                  tabindex="0"
                  (mouseenter)="tagHover.emit(tag)"
                  (mouseleave)="tagHover.emit(null)"
                  (click)="tagClick.emit(tag)"
                  (keydown.enter)="tagClick.emit(tag)">
                  #{{ tag }}
                </span>
              }
            </div>
          }
        </div>

        @if (content()) {
          <div
            class="text-gray-800 leading-relaxed"
            style="font-size: calc(0.875rem * var(--llm-font-scale, 1))">
            <llm-markdown [content]="content()"></llm-markdown>
          </div>
        } @else {
          <!-- Empty Model Node indicates an in-flight tool call or pending response -->
          <div class="flex items-center gap-2 text-blue-600 font-mono text-[10px] font-bold uppercase tracking-widest animate-pulse my-2">
            <div class="w-2 h-2 bg-blue-500 rounded-full"></div>
            <span>Thinking...</span>
          </div>
        }

        <!-- Inline Accordion Context Recipe Inspector (with Pop-Out to Shell Overlay) -->
        @if (isRecipeExpanded() && recipeId(); as recId) {
          <div class="mt-3 pt-3 border-t border-gray-200">
            <llm-context-inspector
              [compact]="true"
              [allowExpandOverlay]="true"
              [inspection]="recipeData()"
              [preferredMode]="accordionMode()"
              [isLoadingInspection]="isLoadingRecipe()"
              [inspectionError]="recipeError()"
              (modeChange)="onAccordionModeChange(recId, $event)"
              (expandToOverlay)="onExpandToOverlay($event)"
              (closed)="isRecipeExpanded.set(false)">
            </llm-context-inspector>
          </div>
        }

        <!-- Render Nested Workspace Attachments -->
        @if (attachments().length > 0) {
          <div class="mt-4 flex flex-col gap-2 border-t border-gray-200 pt-3">
            @for (att of attachments(); track att.id) {
              @if (att.type === 'file_delta') {
                @let fileItem = asFileDelta(att);
                <llm-file-delta-block
                  [path]="fileItem.path"
                  [summary]="fileItem.content"
                  [previewSnippet]="fileItem.previewSnippet"
                  [fileRef]="fileItem.fileRef">
                </llm-file-delta-block>
              }
            }
          </div>
        }
      }
    </div>
  `,
})
export class ModelMessageBlockComponent {
  private facade = inject(TimelineFacade, { optional: true });
  private viewport = inject(ScrollViewportComponent, { optional: true });

  public source = input.required<string>();
  public content = input.required<string>();
  public tags = input<string[]>([]);
  public attachments = input<ChatItem[]>([]);
  public metadata = input<Record<string, string>>({});

  public isDimmed = input<boolean>(false);
  public isCollapsed = input<boolean>(false);
  public activeTag = input<string | null>(null);

  public tagHover = output<string | null>();
  public tagClick = output<string>();

  public isRecipeExpanded = signal<boolean>(false);
  public isLoadingRecipe = signal<boolean>(false);
  public recipeError = signal<string | null>(null);
  public recipeData = signal<ContextRecipeComparison | null>(null);
  public accordionMode = signal<ContextInspectionMode>('compare');

  public recipeId = computed<string | null>(() => {
    const id = this.metadata()?.['context_recipe_id']?.trim();
    return id ? id : null;
  });

  public asFileDelta(item: ChatItem): FileDeltaChatItem {
    return item as FileDeltaChatItem;
  }

  public hasActiveTag(): boolean {
    const active = this.activeTag();
    return active !== null && this.tags().includes(active);
  }

  public async toggleRecipeAccordion(): Promise<void> {
    const nextState = !this.isRecipeExpanded();
    if (nextState) {
      this.viewport?.scrollState.set('manual');
    }
    this.isRecipeExpanded.set(nextState);

    const recId = this.recipeId();
    if (!nextState || !recId || !this.facade) {
      return;
    }

    const mode: 'compare' | 'sent' =
      this.accordionMode() === 'sent' ? 'sent' : 'compare';
    const cached = this.facade.getCachedContextRecipe?.(recId, mode);
    if (cached) {
      this.recipeData.set(cached);
    }

    this.recipeError.set(null);
    this.isLoadingRecipe.set(!cached);
    try {
      const loaded = await this.facade.inspectContextRecipe(recId, mode);
      this.recipeData.set(loaded);
    } catch {
      if (!this.recipeData()) {
        this.recipeError.set('Failed to load context recipe.');
      }
    } finally {
      this.isLoadingRecipe.set(false);
    }
  }

  public async onAccordionModeChange(
    recId: string,
    mode: ContextInspectionMode
  ): Promise<void> {
    this.accordionMode.set(mode);
    if (!this.facade) return;
    const reqMode: 'compare' | 'sent' = mode === 'sent' ? 'sent' : 'compare';
    try {
      const loaded = await this.facade.inspectContextRecipe(recId, reqMode);
      this.recipeData.set(loaded);
    } catch {
      // Keep existing loaded data if refresh fails
    }
  }

  public onExpandToOverlay(mode: ContextInspectionMode): void {
    const current = this.recipeData();
    if (current && this.facade) {
      this.facade.openRecipeModal(current, mode);
    }
  }
}