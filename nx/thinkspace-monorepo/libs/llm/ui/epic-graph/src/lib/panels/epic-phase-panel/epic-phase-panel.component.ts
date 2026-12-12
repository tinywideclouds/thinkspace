import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FanInMode, WorkPackage } from '@org/llm-domain-chat';
import { WaveLaneColumn } from '@org/core-ui-graph';
import { CollapsibleScopePanel } from '@org/llm-ui-node-inspector';

@Component({
  selector: 'llm-epic-phase-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './epic-phase-panel.component.html',
  host: {
    class: 'block w-full',
  },
})
export class EpicPhasePanelComponent implements CollapsibleScopePanel {
  public readonly waveIndex = input.required<number>();
  public readonly lane = input<WaveLaneColumn | null>(null);
  public readonly packages = input<WorkPackage[]>([]);
  public readonly fanInMode = input<FanInMode>('timeline_review');
  public readonly gateEnabled = input<boolean>(false);
  public readonly editable = input<boolean>(false);
  public readonly collapsed = input<boolean>(false);

  public readonly collapseToggled = output<void>();
  public readonly closed = output<void>();
  public readonly fanInModeChanged = output<FanInMode>();
  public readonly phaseGateToggled = output<void>();
  public readonly packageSelected = output<WorkPackage>();

  public selectFanInMode(mode: FanInMode): void {
    if (!this.editable()) return;
    this.fanInModeChanged.emit(mode);
  }
}