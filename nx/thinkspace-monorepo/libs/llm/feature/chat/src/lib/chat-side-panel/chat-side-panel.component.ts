import { ChangeDetectionStrategy, Component, inject, output } from '@angular/core';
import { CognitiveStore, FlowStore } from '@org/llm-state-chat';
import { FlowTrackerComponent } from '@org/llm-ui-flow';
import { DeskComponent } from '@org/llm-ui-workbench';

@Component({
  selector: 'feature-chat-side-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [DeskComponent, FlowTrackerComponent],
  host: { class: 'block h-full' },
  template: `
    <aside
      aria-label="Workbench and Manager Logs"
      class="w-80 h-full flex flex-col shrink-0 bg-white z-30 relative shadow-[-4px_0_15px_rgba(0,0,0,0.03)]">
      <div class="h-1/2 min-h-[280px] border-b border-gray-200">
        <llm-desk
          [items]="cognitive.activeWorkbench()"
          (fileSelected)="onFileSelected($event)">
        </llm-desk>
      </div>

      <div class="flex-1 overflow-hidden bg-gray-50">
        <llm-flow-tracker
          [systemLogs]="flow.systemLogs()"
          [flows]="flow.flowStates()"
          [retainLogs]="flow.retainLogs()"
          (toggleRetainLogs)="onToggleRetainLogs()"
          (manualClearLogs)="flow.manualClearLogs()">
        </llm-flow-tracker>
      </div>
    </aside>
  `,
})
export class ChatSidePanelComponent {
  public cognitive = inject(CognitiveStore);
  public flow = inject(FlowStore);

  public workbenchFileRequested = output<string>();

  public onFileSelected(path: string): void {
    if (path) {
      this.workbenchFileRequested.emit(path);
    }
  }

  public onToggleRetainLogs(): void {
    if (this.flow.toggleRetainLogs) {
      this.flow.toggleRetainLogs();
    } else {
      this.flow.retainLogs.update((v) => !v);
    }
  }
}