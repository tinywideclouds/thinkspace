import {
  ChangeDetectionStrategy,
  Component,
  computed,
  inject,
  input,
  output,
  signal,
} from '@angular/core';
import {
  ChatItem,
  CitationSpan,
  ContextRecipeComparison,
  FileDeltaChatItem,
  UrlSourceStatus,
  parseCitationsMetadata,
  parseUrlSourcesMetadata,
} from '@org/llm-domain-chat';
import {
  ContextInspectionMode,
  ContextInspectorComponent,
} from '@org/llm-ui-core';
import {
  MarkdownComponent,
  NumberedCitationSource,
  buildNumberedCitationSources,
} from '@org/core-ui';
import {
  FileDeltaBlockComponent,
  FileDeltaOpenWorkbenchEvent,
  TimelineFileContentLoader,
} from '../file-delta-block/file-delta-block.component';
import { ScrollViewportComponent } from '../../scroll-viewport/scroll-viewport.component';

export type TimelineCachedRecipeLookup = (
  recipeId: string,
  mode: 'compare' | 'sent'
) => ContextRecipeComparison | null;

export type TimelineRecipeLoader = (
  recipeId: string,
  mode: 'compare' | 'sent'
) => Promise<ContextRecipeComparison>;

export interface OpenRecipeModalEvent {
  inspection: ContextRecipeComparison;
  mode: ContextInspectionMode;
}

@Component({
  selector: 'llm-model-message-block',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    MarkdownComponent,
    FileDeltaBlockComponent,
    ContextInspectorComponent,
  ],
  host: { class: 'block w-full' },
  templateUrl: './model-message-block.component.html',
  styleUrl: './model-message-block.component.scss',
})
export class ModelMessageBlockComponent {
  private viewport = inject(ScrollViewportComponent, { optional: true });

  public source = input.required<string>();
  public content = input.required<string>();
  public tags = input<string[]>([]);
  public attachments = input<ChatItem[]>([]);
  public metadata = input<Record<string, string>>({});

  public isDimmed = input<boolean>(false);
  public isCollapsed = input<boolean>(false);
  public activeTag = input<string | null>(null);
  public isFocusMode = input<boolean>(false);
  public isDebugMode = input<boolean>(false);

  public loadFileContent = input<TimelineFileContentLoader | null>(null);
  public getCachedRecipe = input<TimelineCachedRecipeLookup | null>(null);
  public loadRecipe = input<TimelineRecipeLoader | null>(null);

  public tagHover = output<string | null>();
  public tagClick = output<string>();
  public openRecipeModalRequested = output<OpenRecipeModalEvent>();
  public openFileInWorkbenchRequested = output<FileDeltaOpenWorkbenchEvent>();

  public isRecipeExpanded = signal<boolean>(false);
  public isLoadingRecipe = signal<boolean>(false);
  public recipeError = signal<string | null>(null);
  public recipeData = signal<ContextRecipeComparison | null>(null);
  public accordionMode = signal<ContextInspectionMode>('compare');
  public hoveredSourceIndex = signal<number | null>(null);

  private recipeLoadNonce = 0;

  public recipeId = computed<string | null>(() => {
    const id = this.metadata()?.['context_recipe_id']?.trim();
    return id ? id : null;
  });

  public isInterrupted = computed<boolean>(
    () => this.metadata()?.['stream_interrupted'] === 'true'
  );

  public streamError = computed<string>(() =>
    (this.metadata()?.['stream_error'] || '').trim()
  );

  public urlSources = computed<UrlSourceStatus[]>(() =>
    parseUrlSourcesMetadata(this.metadata())
  );

  public citations = computed<CitationSpan[]>(() =>
    parseCitationsMetadata(this.metadata())
  );

  public numberedSources = computed<NumberedCitationSource[]>(() =>
    buildNumberedCitationSources(this.urlSources(), this.citations())
  );

  public isSourceRetrievedOk(src: NumberedCitationSource): boolean {
    if (!src.status) {
      return true;
    }
    const upper = src.status.trim().toUpperCase();
    return upper.includes('SUCCESS') || upper === 'OK' || upper.endsWith('_OK');
  }

  public setHoveredSource(index: number | null): void {
    this.hoveredSourceIndex.set(index);
  }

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
    const loader = this.loadRecipe();
    if (!nextState || !recId || !loader) {
      this.recipeLoadNonce++;
      return;
    }

    const reqNonce = ++this.recipeLoadNonce;
    const mode: 'compare' | 'sent' =
      this.accordionMode() === 'sent' ? 'sent' : 'compare';
    const cached = this.getCachedRecipe()?.(recId, mode) ?? null;
    if (cached) {
      this.recipeData.set(cached);
    }

    this.recipeError.set(null);
    this.isLoadingRecipe.set(!cached);
    try {
      const loaded = await loader(recId, mode);
      if (reqNonce === this.recipeLoadNonce) {
        this.recipeData.set(loaded);
      }
    } catch {
      if (reqNonce === this.recipeLoadNonce && !this.recipeData()) {
        this.recipeError.set('Failed to load context recipe.');
      }
    } finally {
      if (reqNonce === this.recipeLoadNonce) {
        this.isLoadingRecipe.set(false);
      }
    }
  }

  public async onAccordionModeChange(
    recId: string,
    mode: ContextInspectionMode
  ): Promise<void> {
    this.accordionMode.set(mode);
    const loader = this.loadRecipe();
    if (!loader) return;
    const reqNonce = ++this.recipeLoadNonce;
    const reqMode: 'compare' | 'sent' = mode === 'sent' ? 'sent' : 'compare';
    try {
      const loaded = await loader(recId, reqMode);
      if (reqNonce === this.recipeLoadNonce) {
        this.recipeData.set(loaded);
      }
    } catch {
      // Keep existing loaded data if refresh fails
    }
  }

  public onExpandToOverlay(mode: ContextInspectionMode): void {
    const current = this.recipeData();
    if (current) {
      this.openRecipeModalRequested.emit({ inspection: current, mode });
    }
  }
}