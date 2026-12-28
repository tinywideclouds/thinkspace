import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { ScrollViewportComponent } from '../../scroll-viewport/scroll-viewport.component';

export type TimelineFileContentLoader = (path: string, ref: string) => Promise<string>;

export interface FileDeltaOpenWorkbenchEvent {
  path: string;
  ref?: string;
  sourceRoot?: string;
}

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
  public previewSnippet = input<string>('');
  public fileRef = input<string>('');
  public metadata = input<Record<string, string>>({});
  public highlightLines = input<number[]>([]);
  public isDebugMode = input<boolean>(false);
  public loadFileContent = input<TimelineFileContentLoader | null>(null);

  public openInWorkbenchRequested = output<FileDeltaOpenWorkbenchEvent>();

  public containerRef = viewChild.required<ElementRef<HTMLElement>>('blockContainer');
  private viewport = inject(ScrollViewportComponent, { optional: true });

  public isExpanded = signal<boolean>(false);
  public isLoading = signal<boolean>(false);
  public fullContent = signal<string | null>(null);

  public isWorkbenchPipe = computed<boolean>(
    () => (this.metadata()?.['action'] || '').trim().toLowerCase() === 'workbench_pipe'
  );

  public effectivePath = computed<string>(() => {
    const direct = (this.path() || '').trim();
    if (direct) {
      return direct;
    }
    return (this.metadata()?.['target_path'] || '').trim();
  });

  public sourceRoot = computed<string>(() =>
    (this.metadata()?.['target_root'] || '').trim()
  );

  public sourceUrl = computed<string>(() =>
    (this.metadata()?.['source_url'] || '').trim()
  );

  public revisionId = computed<string>(() =>
    (this.metadata()?.['revision_id'] || '').trim()
  );

  public formattedTokens = computed<string>(() => {
    const raw = Number.parseInt((this.metadata()?.['tokens'] || '').trim(), 10);
    if (Number.isNaN(raw) || raw <= 0) {
      return '';
    }
    if (raw >= 1000) {
      const k = raw >= 10000 ? Math.round(raw / 1000) : Math.round(raw / 100) / 10;
      return `~${k}k tok`;
    }
    return `~${raw} tok`;
  });

  public pipeCommand = computed<string>(() =>
    (this.metadata()?.['command'] || '').trim()
  );

  public displayLines = computed<string[]>(() => {
    const content = this.fullContent() || this.previewSnippet();
    return content ? content.split('\n') : [];
  });

  public onPrimaryHeaderClick(): void {
    if (this.isWorkbenchPipe()) {
      this.emitOpenInWorkbench();
      return;
    }
    void this.toggleExpand();
  }

  public emitOpenInWorkbench(event?: Event): void {
    event?.stopPropagation();
    const targetPath = this.effectivePath();
    if (!targetPath) {
      return;
    }
    const ref =
      (this.fileRef() || '').trim() ||
      (this.metadata()?.['commit_sha'] || '').trim() ||
      undefined;
    const root = this.sourceRoot() || undefined;
    this.openInWorkbenchRequested.emit({
      path: targetPath,
      ...(ref ? { ref } : {}),
      ...(root ? { sourceRoot: root } : {}),
    });
  }

  public async toggleExpand(): Promise<void> {
    if (this.isWorkbenchPipe()) {
      this.emitOpenInWorkbench();
      return;
    }

    const willExpand = !this.isExpanded();

    if (willExpand) {
      this.viewport?.scrollState.set('manual');
    }

    this.isExpanded.set(willExpand);

    const loader = this.loadFileContent();
    if (willExpand && !this.fullContent() && loader) {
      this.isLoading.set(true);
      try {
        const content = await loader(this.effectivePath(), this.fileRef());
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