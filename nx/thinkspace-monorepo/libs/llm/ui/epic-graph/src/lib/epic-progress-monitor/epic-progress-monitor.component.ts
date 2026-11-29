import { Component, computed, input, output, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  EpicGraphPlan,
  PhaseGateAction,
  PhaseGateState,
} from '@org/llm-core-facade';
import { FlowAgentState } from '@org/llm-state-chat';
import {
  ChatPhaseGatePromptComponent,
  PhaseGateDecisionEvent,
} from '@org/llm-ui-core';
import { WaveLaneColumn } from '@org/llm-ui-graph';

export interface ActivePackageActivity {
  id: string;
  title: string;
  detail: string;
  isIssue: boolean;
}

@Component({
  selector: 'llm-epic-progress-monitor',
  standalone: true,
  imports: [CommonModule, ChatPhaseGatePromptComponent],
  templateUrl: './epic-progress-monitor.component.html',
  host: {
    class: 'block w-full',
  },
})
export class EpicProgressMonitorComponent {
  public plan = input.required<EpicGraphPlan>();
  public lanes = input<WaveLaneColumn[]>([]);
  public liveAgentMap = input<ReadonlyMap<string, FlowAgentState>>(new Map());
  public pendingPhaseGate = input<PhaseGateState | null>(null);
  public docked = input<boolean>(true);
  public collapsed = input<boolean>(false);

  public dockToggled = output<void>();
  public collapseToggled = output<void>();
  public phaseClicked = output<number>();
  public phaseGateDecision = output<PhaseGateDecisionEvent>();
  public phaseGatePauseToggled = output<boolean>();

  public steerDraft = signal<string>('');

  public totalCount = computed<number>(() => this.plan().packages.length);

  public completedCount = computed<number>(() => {
    return this.plan().packages.filter((p) => p.status === 'completed').length;
  });

  public progressPercent = computed<number>(() => {
    const total = this.totalCount();
    if (total === 0) return 0;
    return Math.round((this.completedCount() / total) * 100);
  });

  public activeActivities = computed<ActivePackageActivity[]>(() => {
    const agents = this.liveAgentMap();
    const list: ActivePackageActivity[] = [];

    for (const pkg of this.plan().packages) {
      const hasReworkNote =
        pkg.status !== 'completed' &&
        Boolean(
          pkg.recoveryGuidance &&
            pkg.recoveryGuidance.toLowerCase().includes('wave_reviewer')
        );

      if (pkg.status === 'running') {
        const live = agents.get(pkg.id);
        const rawStatus = live?.status ? live.status.split('_').join(' ') : 'Executing...';
        list.push({
          id: pkg.id,
          title: pkg.title || pkg.id,
          detail: rawStatus,
          isIssue: false,
        });
      } else if (pkg.status === 'failed' || pkg.status === 'blocked' || hasReworkNote) {
        list.push({
          id: pkg.id,
          title: pkg.title || pkg.id,
          detail: pkg.recoveryGuidance || pkg.failureTrace || 'Needs attention',
          isIssue: true,
        });
      }
    }
    return list;
  });

  public isComplete = computed<boolean>(() => {
    const total = this.totalCount();
    return total > 0 && this.completedCount() === total;
  });

  public onSteerInput(event: Event): void {
    const val = (event.target as HTMLInputElement).value;
    this.steerDraft.set(val);
    const gate = this.pendingPhaseGate();
    if (gate && !gate.paused && gate.autoContinueAt !== null) {
      this.phaseGatePauseToggled.emit(true);
    }
  }

  public submitSteer(): void {
    const text = this.steerDraft().trim();
    if (!text) return;
    this.steerDraft.set('');
    this.phaseGateDecision.emit({
      action: PhaseGateAction.STEER,
      guidance: text,
    });
  }

  public getPhaseChipClass(lane: WaveLaneColumn): string {
    switch (lane.status) {
      case 'done':
        return 'bg-emerald-50 text-emerald-800 border-emerald-200 hover:bg-emerald-100';
      case 'running':
        return 'bg-blue-50 text-blue-800 border-blue-300 ring-1 ring-blue-200 hover:bg-blue-100';
      case 'has_issue':
      case 'cycle':
        return 'bg-red-50 text-red-800 border-red-300 hover:bg-red-100';
      default:
        return 'bg-gray-50 text-gray-600 border-gray-200 hover:bg-gray-100';
    }
  }
}