import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import {
  ChangeBlock,
  ChangeKind,
  LineHighlightRange,
  blocksToNewLineRanges,
  blocksToOldLineRanges,
  reconstructOldLines,
} from '@org/core-file-utils';
import { MarkdownComponent } from '../markdown/markdown.component';
import {
  FileViewerDefaultTextMode,
  LEGACY_FILE_VIEWER_FONT_SCALE_KEY,
  LEGACY_FILE_VIEWER_PANEL_ZOOM_KEY,
  MAX_FILE_VIEWER_FONT_SCALE,
  MAX_FILE_VIEWER_PANEL_ZOOM,
  MIN_FILE_VIEWER_FONT_SCALE,
  MIN_FILE_VIEWER_PANEL_ZOOM,
  loadUiPreferences,
  patchUiPreferences,
} from '../preferences/ui-preferences';

export type FileViewerMode = 'preview' | 'new' | 'split';

export interface NumberedCodeLine {
  lineNumber: number;
  text: string;
  highlightKind: 'added' | 'removed' | 'replaced' | null;
}

export interface ParsedMarkdownFrontmatter {
  title?: string;
  overview?: string;
  tags: string[];
  body: string;
}

export const FILE_VIEWER_FONT_SCALE_KEY = LEGACY_FILE_VIEWER_FONT_SCALE_KEY;
export const FILE_VIEWER_PANEL_ZOOM_KEY = LEGACY_FILE_VIEWER_PANEL_ZOOM_KEY;

const FONT_SCALE_STEP = 10;
const PANEL_ZOOM_STEP = 15;
const BASE_PREVIEW_WIDTH_REM = 50;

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

function buildLineHighlightLookup(
  ranges: LineHighlightRange[]
): Map<number, 'added' | 'removed' | 'replaced'> {
  const map = new Map<number, 'added' | 'removed' | 'replaced'>();
  for (const r of ranges) {
    for (let ln = r.startLine; ln <= r.endLine; ln++) {
      if (!map.has(ln)) {
        map.set(ln, r.kind);
      }
    }
  }
  return map;
}

function stripQuotes(raw: string): string {
  const trimmed = raw.trim();
  if (
    (trimmed.startsWith('"') && trimmed.endsWith('"')) ||
    (trimmed.startsWith("'") && trimmed.endsWith("'"))
  ) {
    return trimmed.slice(1, -1).trim();
  }
  return trimmed;
}

export function formatLeftEllipsisPath(rawPath: string, maxChars = 30): string {
  const clean = (rawPath || '').trim();
  if (!clean || clean.length <= maxChars) {
    return clean;
  }

  const slashIdx = clean.lastIndexOf('/');
  if (slashIdx === -1) {
    return clean;
  }

  const fileName = clean.slice(slashIdx + 1);
  if (fileName.length + 2 >= maxChars) {
    return `…/${fileName}`;
  }

  const remaining = maxChars - 1;
  const tail = clean.slice(clean.length - remaining);
  const nextSlash = tail.indexOf('/');
  if (nextSlash !== -1 && tail.slice(nextSlash + 1).length >= fileName.length) {
    return `…${tail.slice(nextSlash)}`;
  }
  return `…/${fileName}`;
}

export function extractMarkdownFrontmatter(raw: string): ParsedMarkdownFrontmatter {
  if (!raw) {
    return { tags: [], body: '' };
  }
  const normalized = raw.replace(/\r\n/g, '\n');
  const match = /^---\n([\s\S]*?)\n---\n?([\s\S]*)$/.exec(normalized);
  if (!match) {
    return { tags: [], body: raw };
  }

  const yamlBlock = match[1];
  const body = match[2];
  let title: string | undefined;
  let overview: string | undefined;
  const tags: string[] = [];
  let inTagsList = false;

  for (const line of yamlBlock.split('\n')) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith('#')) continue;

    if (inTagsList) {
      if (trimmed.startsWith('- ')) {
        const tagVal = stripQuotes(trimmed.slice(2));
        if (tagVal) tags.push(tagVal);
        continue;
      }
      inTagsList = false;
    }

    const colonIdx = trimmed.indexOf(':');
    if (colonIdx === -1) continue;

    const key = trimmed.slice(0, colonIdx).trim().toLowerCase();
    const rest = trimmed.slice(colonIdx + 1).trim();

    if (key === 'title' && rest) {
      title = stripQuotes(rest);
    } else if (key === 'overview' && rest) {
      overview = stripQuotes(rest);
    } else if (key === 'tags') {
      if (!rest) {
        inTagsList = true;
      } else if (rest.startsWith('[') && rest.endsWith(']')) {
        const inner = rest.slice(1, -1);
        for (const part of inner.split(',')) {
          const clean = stripQuotes(part);
          if (clean) tags.push(clean);
        }
      }
    }
  }

  return { title, overview, tags, body };
}

@Component({
  selector: 'ui-file-viewer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [MarkdownComponent],
  templateUrl: './file-viewer.component.html',
  styleUrl: './file-viewer.component.scss',
  host: {
    class: 'block w-full h-full',
    '(document:keydown.escape)': 'onEscape($event)',
  },
})
export class FileViewerComponent {
  private destroyRef = inject(DestroyRef);
  private initialPrefs = loadUiPreferences();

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

  /** Controlled or initial full-screen state (survives reload when bound to URL query param). */
  public fullScreen = input<boolean | undefined>(undefined);
  /** Backwards-compatible alias for one-shot initial full-screen hydration. */
  public initialFullScreen = input<boolean>(false);
  /** Optional externally requested mode (e.g. from `?mode=split` URL query param). */
  public preferredMode = input<FileViewerMode | null>(null);
  /** Controls whether the docked `[×]` button is rendered (false when managed by Workbench tab strip). */
  public closable = input<boolean>(true);

  public closed = output<void>();
  public fullScreenChange = output<boolean>();
  public viewModeChange = output<FileViewerMode>();

  public viewMode = signal<FileViewerMode>('new');
  public isFullScreen = signal<boolean>(false);
  public fontScale = signal<number>(this.initialPrefs.fileViewer.fontScale);
  public panelZoom = signal<number>(this.initialPrefs.fileViewer.panelZoom);
  public markdownDefaultMode = signal<FileViewerDefaultTextMode>(
    this.initialPrefs.fileViewer.defaultModes.markdown
  );
  public copied = signal<boolean>(false);
  public copiedPath = signal<boolean>(false);

  public readonly minFontScale = MIN_FILE_VIEWER_FONT_SCALE;
  public readonly maxFontScale = MAX_FILE_VIEWER_FONT_SCALE;
  public readonly minPanelZoom = MIN_FILE_VIEWER_PANEL_ZOOM;
  public readonly maxPanelZoom = MAX_FILE_VIEWER_PANEL_ZOOM;

  public scrollContainer = viewChild<HtmlScrollRef>('scrollContainer');

  private copyResetTimer: ReturnType<typeof setTimeout> | null = null;
  private copyPathResetTimer: ReturnType<typeof setTimeout> | null = null;

  public isAddedFile = computed<boolean>(() => this.status() === 'added');
  public isDeletedFile = computed<boolean>(() => this.status() === 'deleted');

  public isMarkdown = computed<boolean>(() => {
    const lang = (this.language() || '').trim().toLowerCase();
    if (lang === 'markdown' || lang === 'md') {
      return true;
    }
    const cleanPath = (this.path() || '').trim().toLowerCase();
    return cleanPath.endsWith('.md') || cleanPath.endsWith('.markdown');
  });

  public compactDisplayPath = computed<string>(() =>
    formatLeftEllipsisPath(this.path(), this.isFullScreen() ? 56 : 28)
  );

  public parsedMarkdown = computed<ParsedMarkdownFrontmatter>(() =>
    extractMarkdownFrontmatter(this.content())
  );

  public effectiveFontScaleRatio = computed<number>(() => {
    const fontRatio = this.isFullScreen() ? this.fontScale() / 100 : 1;
    const zoomRatio = this.isFullScreen() ? this.panelZoom() / 100 : 1;
    return Number((fontRatio * zoomRatio).toFixed(4));
  });

  public previewPanelMaxWidthRem = computed<number>(() =>
    Math.round(BASE_PREVIEW_WIDTH_REM * (this.panelZoom() / 100))
  );

  constructor() {
    this.destroyRef.onDestroy(() => {
      if (this.copyResetTimer !== null) clearTimeout(this.copyResetTimer);
      if (this.copyPathResetTimer !== null) clearTimeout(this.copyPathResetTimer);
    });

    effect(() => {
      const controlled = this.fullScreen();
      const legacyInitial = this.initialFullScreen();
      untracked(() => {
        if (controlled !== undefined) {
          this.isFullScreen.set(controlled);
        } else if (legacyInitial) {
          this.isFullScreen.set(true);
        }
      });
    });

    effect(() => {
      this.path();
      this.refLabel();
      const explicitMode = this.preferredMode();
      const markdown = this.isMarkdown();
      const deleted = this.isDeletedFile();

      untracked(() => {
        const nextMode = this.resolveEffectiveMode(explicitMode, markdown, deleted);
        this.viewMode.set(nextMode);

        const el = this.scrollContainer()?.nativeElement;
        if (el) {
          el.scrollTop = 0;
          el.scrollLeft = 0;
        }
      });
    });
  }

  private resolveEffectiveMode(
    explicitMode: FileViewerMode | null,
    isMd: boolean,
    isDeleted: boolean
  ): FileViewerMode {
    if (explicitMode === 'split') {
      return 'split';
    }
    if (explicitMode === 'new') {
      return 'new';
    }
    if (explicitMode === 'preview') {
      return isMd && !isDeleted ? 'preview' : 'new';
    }
    if (isMd && !isDeleted) {
      return this.markdownDefaultMode();
    }
    return loadUiPreferences().fileViewer.defaultModes.code;
  }

  public setMode(mode: FileViewerMode): void {
    const validMode: FileViewerMode =
      mode === 'preview' && (!this.isMarkdown() || this.isDeletedFile()) ? 'new' : mode;

    this.viewMode.set(validMode);
    this.viewModeChange.emit(validMode);

    if (this.isMarkdown() && (validMode === 'preview' || validMode === 'new')) {
      this.markdownDefaultMode.set(validMode);
      patchUiPreferences((cur) => ({
        ...cur,
        fileViewer: {
          ...cur.fileViewer,
          defaultModes: {
            ...cur.fileViewer.defaultModes,
            markdown: validMode,
          },
        },
      }));
    }
  }

  public toggleFullScreen(): void {
    const next = !this.isFullScreen();
    this.isFullScreen.set(next);
    this.fullScreenChange.emit(next);
  }

  public increaseFontScale(): void {
    this.persistFontScale(
      Math.min(MAX_FILE_VIEWER_FONT_SCALE, this.fontScale() + FONT_SCALE_STEP)
    );
  }

  public decreaseFontScale(): void {
    this.persistFontScale(
      Math.max(MIN_FILE_VIEWER_FONT_SCALE, this.fontScale() - FONT_SCALE_STEP)
    );
  }

  public resetFontScale(): void {
    this.persistFontScale(100);
  }

  public increasePanelZoom(): void {
    this.persistPanelZoom(
      Math.min(MAX_FILE_VIEWER_PANEL_ZOOM, this.panelZoom() + PANEL_ZOOM_STEP)
    );
  }

  public decreasePanelZoom(): void {
    this.persistPanelZoom(
      Math.max(MIN_FILE_VIEWER_PANEL_ZOOM, this.panelZoom() - PANEL_ZOOM_STEP)
    );
  }

  public resetPanelZoom(): void {
    this.persistPanelZoom(100);
  }

  private persistFontScale(value: number): void {
    const saved = patchUiPreferences((cur) => ({
      ...cur,
      fileViewer: {
        ...cur.fileViewer,
        fontScale: value,
      },
    }));
    this.fontScale.set(saved.fileViewer.fontScale);
  }

  private persistPanelZoom(value: number): void {
    const saved = patchUiPreferences((cur) => ({
      ...cur,
      fileViewer: {
        ...cur.fileViewer,
        panelZoom: value,
      },
    }));
    this.panelZoom.set(saved.fileViewer.panelZoom);
  }

  public newRanges = computed<LineHighlightRange[]>(() => {
    const currentBlocks = this.blocks();
    return currentBlocks.length === 0 ? [] : blocksToNewLineRanges(currentBlocks);
  });

  public oldRanges = computed<LineHighlightRange[]>(() => {
    const currentBlocks = this.blocks();
    return currentBlocks.length === 0 ? [] : blocksToOldLineRanges(currentBlocks);
  });

  public newLines = computed<NumberedCodeLine[]>(() => {
    if (this.isDeletedFile()) {
      return [];
    }
    const lines = splitCodeLines(this.content());
    const wholeFileAdded = this.isAddedFile();
    const lookup = wholeFileAdded ? null : buildLineHighlightLookup(this.newRanges());

    return lines.map((text, idx) => {
      const lineNumber = idx + 1;
      const highlightKind = wholeFileAdded ? 'added' : (lookup?.get(lineNumber) ?? null);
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
      return [];
    }

    const wholeFileDeleted = this.isDeletedFile();
    const lookup = wholeFileDeleted ? null : buildLineHighlightLookup(this.oldRanges());
    return lines.map((text, idx) => {
      const lineNumber = idx + 1;
      const highlightKind = wholeFileDeleted ? 'removed' : (lookup?.get(lineNumber) ?? null);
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

  public async copyPathToClipboard(event?: Event): Promise<void> {
    event?.stopPropagation();
    const rawPath = this.path();
    if (!rawPath || typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return;

    try {
      await navigator.clipboard.writeText(rawPath);
      this.copiedPath.set(true);
      if (this.copyPathResetTimer !== null) {
        clearTimeout(this.copyPathResetTimer);
      }
      this.copyPathResetTimer = setTimeout(() => {
        this.copiedPath.set(false);
        this.copyPathResetTimer = null;
      }, 1600);
    } catch {
      // Ignore restricted clipboard errors
    }
  }

  public async copyToClipboard(): Promise<void> {
    const textToCopy = this.content();
    if (!textToCopy || typeof navigator === 'undefined' || !navigator.clipboard?.writeText) return;

    try {
      await navigator.clipboard.writeText(textToCopy);
      this.copied.set(true);
      if (this.copyResetTimer !== null) {
        clearTimeout(this.copyResetTimer);
      }
      this.copyResetTimer = setTimeout(() => {
        this.copied.set(false);
        this.copyResetTimer = null;
      }, 1800);
    } catch {
      // Clipboard write unavailable in restricted context
    }
  }

  public onEscape(event?: Event): void {
    if (event?.defaultPrevented) {
      return;
    }
    const target = event?.target as HTMLElement | null;
    const tagName = target?.tagName?.toLowerCase();
    if (tagName === 'input' || tagName === 'textarea' || tagName === 'select') {
      return;
    }

    if (this.isFullScreen()) {
      event?.stopImmediatePropagation?.();
      event?.preventDefault?.();
      this.toggleFullScreen();
      return;
    }
    if (this.closable()) {
      this.closed.emit();
    }
  }
}