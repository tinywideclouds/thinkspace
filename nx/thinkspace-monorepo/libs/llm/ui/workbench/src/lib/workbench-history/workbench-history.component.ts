import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  inject,
  input,
  output,
  signal,
} from '@angular/core';
import { FileChangeRecord } from '@org/core-file-utils';
import {
  WorkbenchBatchFileSelection,
  WorkbenchHistoryEntry,
} from './workbench-history.models';

type FilesByRefMap = ReadonlyMap<string, FileChangeRecord[]>;
type LoadingRefSet = ReadonlySet<string>;

@Component({
  selector: 'llm-workbench-history',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './workbench-history.component.html',
  host: {
    class: 'flex-1 flex flex-col min-h-0 overflow-hidden',
    '(document:click)': 'onDocumentClick($event)',
    '(document:keydown.escape)': 'closeOptionsMenu()',
  },
})
export class WorkbenchHistoryComponent {
  private hostEl = inject(ElementRef<HTMLElement>);

  public entries = input<WorkbenchHistoryEntry[]>([]);
  public includeRejected = input<boolean>(false);
  public expandedRef = input<string | null>(null);
  public selectedPath = input<string | null>(null);
  public activeRef = input<string>('');
  public filesByRef = input<FilesByRefMap>(new Map());
  public loadingRefs = input<LoadingRefSet>(new Set());

  public includeRejectedToggled = output<void>();
  public batchToggled = output<string>();
  public alternativeToggled = output<string>();
  public fileSelected = output<WorkbenchBatchFileSelection>();

  public isOptionsOpen = signal<boolean>(false);
  public expandedAlternativeRefs = signal(new Set<string>());

  public toggleOptionsMenu(): void {
    this.isOptionsOpen.update((open) => !open);
  }

  public closeOptionsMenu(): void {
    this.isOptionsOpen.set(false);
  }

  public onDocumentClick(event: MouseEvent): void {
    if (!this.isOptionsOpen()) return;
    const target = event.target as Node | null;
    if (target && !this.hostEl.nativeElement.contains(target)) {
      this.isOptionsOpen.set(false);
    }
  }

  public isAlternativeExpanded(ref: string): boolean {
    return this.expandedAlternativeRefs().has(ref);
  }

  public onToggleAlternative(ref: string): void {
    const isCurrentlyOpen = this.expandedAlternativeRefs().has(ref);
    this.expandedAlternativeRefs.update((prev) => {
      const next = new Set(prev);
      if (isCurrentlyOpen) {
        next.delete(ref);
      } else {
        next.add(ref);
      }
      return next;
    });
    if (!isCurrentlyOpen) {
      this.alternativeToggled.emit(ref);
    }
  }

  public getBatchFiles(ref: string): FileChangeRecord[] {
    return this.filesByRef().get(ref) ?? [];
  }

  public isBatchLoading(ref: string): boolean {
    return this.loadingRefs().has(ref);
  }
}