import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
  signal,
} from '@angular/core';
import { FileChangeRecord } from '@org/core-file-utils';
import { WorkbenchEntry } from '@org/llm-domain-workbench';
import { WorkbenchTreeRow, buildWorkbenchTreeRows } from './workbench-tree.models';

type StringSet = Set<string>;
type ReadonlyStringSet = ReadonlySet<string>;
type ChangeMap = ReadonlyMap<string, FileChangeRecord>;

const EMPTY_STRING_SET: ReadonlyStringSet = new Set<string>();

export interface WorkbenchTreePinToggleEvent {
  path: string;
  pinned: boolean;
}

@Component({
  selector: 'llm-workbench-tree',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './workbench-tree.component.html',
  host: { class: 'block h-full w-full' },
})
export class WorkbenchTreeComponent {
  public entries = input<WorkbenchEntry[]>([]);
  public selectedPath = input<string | null>(null);
  public pinnedPaths = input<ReadonlyStringSet>(EMPTY_STRING_SET);
  public changesByPath = input<ChangeMap>(new Map());
  public isLoading = input<boolean>(false);

  public fileSelected = output<string>();
  public filePinToggled = output<WorkbenchTreePinToggleEvent>();

  public filterQuery = signal<string>('');
  public showChangedOnly = signal<boolean>(false);
  public collapsedDirs = signal<StringSet>(new Set());

  public hasCandidateChanges = computed<boolean>(() => this.changesByPath().size > 0);

  public rows = computed<WorkbenchTreeRow[]>(() =>
    buildWorkbenchTreeRows({
      entries: this.entries(),
      collapsedDirs: this.collapsedDirs(),
      pinnedPaths: this.pinnedPaths(),
      filterQuery: this.filterQuery(),
      changesByPath: this.changesByPath(),
      changedOnly: this.showChangedOnly(),
    })
  );

  public onFilterInput(event: Event): void {
    this.filterQuery.set((event.target as HTMLInputElement).value);
  }

  public clearFilter(): void {
    this.filterQuery.set('');
  }

  public toggleChangedOnly(): void {
    this.showChangedOnly.update((v) => !v);
  }

  public onRowClick(row: WorkbenchTreeRow): void {
    if (row.isDir) {
      this.collapsedDirs.update((prev) => {
        const next = new Set(prev);
        if (next.has(row.path)) {
          next.delete(row.path);
        } else {
          next.add(row.path);
        }
        return next;
      });
      return;
    }
    this.fileSelected.emit(row.path);
  }

  public onFileIconPinClick(event: MouseEvent, row: WorkbenchTreeRow): void {
    event.stopPropagation();
    if (row.isDir) return;
    const nextPinned = !row.pinned;
    this.filePinToggled.emit({
      path: row.path,
      pinned: nextPinned,
    });
  }
}