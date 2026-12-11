import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FileChangeRecord } from '@org/core-file-utils';
import {
  WorkbenchBatchFileSelection,
  WorkbenchOpenEntry,
  WorkbenchOpenResolveEvent,
} from '../workbench-history/workbench-history.models';

type FilesByRefMap = ReadonlyMap<string, FileChangeRecord[]>;

@Component({
  selector: 'llm-workbench-open-flows',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './workbench-open-flows.component.html',
  host: { class: 'flex-1 flex flex-col min-h-0 overflow-hidden' },
})
export class WorkbenchOpenFlowsComponent {
  public entries = input<WorkbenchOpenEntry[]>([]);
  public expandedRef = input<string | null>(null);
  public filesByRef = input<FilesByRefMap>(new Map());

  public batchToggled = output<string>();
  public fileSelected = output<WorkbenchBatchFileSelection>();
  public resolveRequested = output<WorkbenchOpenResolveEvent>();

  public getBatchFiles(ref: string): FileChangeRecord[] {
    return this.filesByRef().get(ref) ?? [];
  }
}