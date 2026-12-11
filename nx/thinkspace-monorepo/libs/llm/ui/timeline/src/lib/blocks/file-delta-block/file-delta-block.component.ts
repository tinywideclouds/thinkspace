import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  inject,
  input,
  signal,
  viewChild,
} from '@angular/core';
import { ScrollViewportComponent } from '../../scroll-viewport/scroll-viewport.component';

export type TimelineFileContentLoader = (path: string, ref: string) => Promise<string>;

@Component({
  selector: 'llm-file-delta-block',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './file-delta-block.component.html',
  styleUrl: './file-delta-block.component.scss',
})
export class FileDeltaBlockComponent {
  public path = input.required<string>();
  public summary = input.required<string>();
  public previewSnippet = input.required<string>();
  public fileRef = input.required<string>();
  public highlightLines = input<number[]>([]);
  public isDebugMode = input<boolean>(false);
  public loadFileContent = input<TimelineFileContentLoader | null>(null);

  public containerRef = viewChild.required<ElementRef<HTMLElement>>('blockContainer');
  private viewport = inject(ScrollViewportComponent, { optional: true });

  public isExpanded = signal<boolean>(false);
  public isLoading = signal<boolean>(false);
  public fullContent = signal<string | null>(null);

  public displayLines = computed<string[]>(() => {
    const content = this.fullContent() || this.previewSnippet();
    return content ? content.split('\n') : [];
  });

  public async toggleExpand(): Promise<void> {
    const willExpand = !this.isExpanded();

    if (willExpand) {
      this.viewport?.scrollState.set('manual');
    }

    this.isExpanded.set(willExpand);

    const loader = this.loadFileContent();
    if (willExpand && !this.fullContent() && loader) {
      this.isLoading.set(true);
      try {
        const content = await loader(this.path(), this.fileRef());
        this.fullContent.set(content);
      } catch (error) {
        console.error('[FileDeltaBlockComponent] Failed to fetch full file content:', error);
        this.fullContent.set(
          '// Error: Could not load full file content from workspace.\n' + this.previewSnippet()
        );
      } finally {
        this.isLoading.set(false);
      }
    }
  }

  public isLineHighlighted(index: number): boolean {
    return this.highlightLines().includes(index + 1);
  }
}