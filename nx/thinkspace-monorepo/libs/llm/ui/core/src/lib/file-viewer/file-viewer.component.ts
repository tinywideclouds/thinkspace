import {
  Component,
  ElementRef,
  computed,
  effect,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  ChangeBlock,
  ChangeKind,
  LineHighlightRange,
  blocksToNewLineRanges,
  blocksToOldLineRanges,
  reconstructOldLines,
} from '@org/core-file-utils';

export type FileViewerMode = 'new' | 'split';

export interface NumberedCodeLine {
  lineNumber: number;
  text: string;
  highlightKind: 'added' | 'removed' | 'replaced' | null;
}

type HtmlScrollRef = ElementRef<HTMLElement>;

function splitCodeLines(raw: string): string[] {
  if (!raw) return [];
  const normalized = raw.replace(/\r\n/g, '\n');
  const lines = normalized.split('\n');
  if (lines.length > 0 && lines[lines.length - 1] === '') {
    lines.pop();
  }
  return lines;
}

function findRangeKind(
  ranges: LineHighlightRange[],
  lineNumber: number
): 'added' | 'removed' | 'replaced' | null {
  const hit = ranges.find((r) => lineNumber >= r.startLine && lineNumber <= r.endLine);
  return hit ? hit.kind : null;
}

@Component({
  selector: 'llm-file-viewer',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './file-viewer.component.html',
  styleUrl: './file-viewer.component.scss',
  host: {
    class: 'block w-full h-full',
    '(document:keydown.escape)': 'onEscape()',
  },
})
export class FileViewerComponent {
  public path = input.required<string>();
  public oldPath = input<string | undefined>(undefined);
  public status = input<ChangeKind | string>('modified');
  public content = input<string>('');
  public baselineContent = input<string | null>(null);
  public refLabel = input<string>('');
  public language = input<string>('');
  public additions = input<number>(0);
  public deletions = input<number>(0);
  public blocks = input<ChangeBlock[]>([]);
  public isLoading = input<boolean>(false);
  public error = input<string | null>(null);

  public closed = output<void>();

  public viewMode = signal<FileViewerMode>('new');
  public copied = signal<boolean>(false);

  public scrollContainer = viewChild<HtmlScrollRef>('scrollContainer');

  private copyResetTimer: ReturnType<typeof setTimeout> | null = null;

  constructor() {
    effect(() => {
      this.path();
      this.refLabel();
      const el = this.scrollContainer()?.nativeElement;
      if (el) {
        el.scrollTop = 0;
        el.scrollLeft = 0;
      }
    });
  }

  public isAddedFile = computed<boolean>(() => this.status() === 'added');
  public isDeletedFile = computed<boolean>(() => this.status() === 'deleted');

  public newRanges = computed<LineHighlightRange[]>(() => {
    const currentBlocks = this.blocks();
    if (currentBlocks.length === 0) return [];
    return blocksToNewLineRanges(currentBlocks);
  });

  public oldRanges = computed<LineHighlightRange[]>(() => {
    const currentBlocks = this.blocks();
    if (currentBlocks.length === 0) return [];
    return blocksToOldLineRanges(currentBlocks);
  });

  public newLines = computed<NumberedCodeLine[]>(() => {
    if (this.isDeletedFile()) {
      return [];
    }
    const rawContent = this.content();
    const lines = splitCodeLines(rawContent);
    const ranges = this.newRanges();
    const wholeFileAdded = this.isAddedFile();

    return lines.map((text, idx) => {
      const lineNumber = idx + 1;
      const highlightKind = wholeFileAdded ? 'added' : findRangeKind(ranges, lineNumber);
      return { lineNumber, text, highlightKind };
    });
  });

  public hasBaselineSnapshot = computed<boolean>(() => {
    if (this.isAddedFile()) {
      return true;
    }
    if (this.baselineContent() !== null && this.baselineContent() !== undefined) {
      return true;
    }
    return this.blocks().length > 0 && Boolean(this.content() || this.isDeletedFile());
  });

  public oldLines = computed<NumberedCodeLine[]>(() => {
    if (this.isAddedFile()) {
      return [];
    }
    const explicitBaseline = this.baselineContent();
    const currentBlocks = this.blocks();
    const rawNew = this.content();

    let lines: string[] = [];
    if (explicitBaseline !== null && explicitBaseline !== undefined) {
      lines = splitCodeLines(explicitBaseline);
    } else if (currentBlocks.length > 0 && (rawNew || this.isDeletedFile())) {
      lines = reconstructOldLines(rawNew, currentBlocks);
    } else {
      // Never copy rawNew into the Old pane when baseline and diff blocks are unavailable
      return [];
    }

    const ranges = this.oldRanges();
    return lines.map((text, idx) => {
      const lineNumber = idx + 1;
      const highlightKind = this.isDeletedFile() ? 'removed' : findRangeKind(ranges, lineNumber);
      return { lineNumber, text, highlightKind };
    });
  });

  public statusBadgeClass = computed<string>(() => {
    switch (this.status()) {
      case 'added':
        return 'bg-emerald-500/20 text-emerald-300 border-emerald-500/40';
      case 'deleted':
        return 'bg-red-500/20 text-red-300 border-red-500/40';
      case 'renamed':
        return 'bg-amber-500/20 text-amber-300 border-amber-500/40';
      default:
        return 'bg-blue-500/20 text-blue-300 border-blue-500/40';
    }
  });

  public async copyToClipboard(): Promise<void> {
    const textToCopy = this.content();
    if (!textToCopy || !navigator?.clipboard) return;

    try {
      await navigator.clipboard.writeText(textToCopy);
      this.copied.set(true);
      if (this.copyResetTimer) {
        clearTimeout(this.copyResetTimer);
      }
      this.copyResetTimer = setTimeout(() => {
        this.copied.set(false);
      }, 1800);
    } catch {
      // Clipboard write unavailable in restricted context
    }
  }

  public onEscape(): void {
    this.closed.emit();
  }
}