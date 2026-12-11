import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { EpicGraphPlan, FanInMode } from '@org/llm-core-facade';
import { CollapsibleScopePanel } from '@org/llm-ui-node-inspector';

@Component({
  selector: 'llm-epic-overview-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './epic-overview-panel.component.html',
  host: {
    class: 'block w-full',
  },
})
export class EpicOverviewPanelComponent implements CollapsibleScopePanel {
  public readonly plan = input.required<EpicGraphPlan>();
  public readonly editable = input<boolean>(false);
  public readonly collapsed = input<boolean>(false);
  public readonly isGoalEditing = input<boolean>(false);
  public readonly isInvariantsEditing = input<boolean>(false);

  public readonly collapseToggled = output<void>();
  public readonly goalEditToggled = output<void>();
  public readonly invariantsEditToggled = output<void>();
  public readonly goalChanged = output<string>();
  public readonly invariantsChanged = output<string>();
  public readonly defaultFanInModeChanged = output<FanInMode>();

  public defaultFanInMode = computed<FanInMode>(
    () => this.plan().defaultFanInMode ?? 'timeline_review'
  );

  public onGoalInput(event: Event): void {
    if (!this.editable()) return;
    this.goalChanged.emit((event.target as HTMLTextAreaElement).value);
  }

  public onInvariantsInput(event: Event): void {
    if (!this.editable()) return;
    this.invariantsChanged.emit((event.target as HTMLTextAreaElement).value);
  }

  public selectDefaultFanInMode(mode: FanInMode): void {
    if (!this.editable()) return;
    this.defaultFanInModeChanged.emit(mode);
  }
}