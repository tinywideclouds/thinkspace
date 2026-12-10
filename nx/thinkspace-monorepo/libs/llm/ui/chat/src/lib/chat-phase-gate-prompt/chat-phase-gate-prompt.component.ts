import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  input,
  output,
  signal,
} from '@angular/core';
import { PhaseGateAction, PhaseGateState } from '@org/llm-core-facade';

export interface PhaseGateDecisionEvent {
  action: PhaseGateAction;
  guidance?: string;
}

@Component({
  selector: 'llm-chat-phase-gate-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-phase-gate-prompt.component.html',
})
export class ChatPhaseGatePromptComponent {
  public gate = input.required<PhaseGateState>();

  public decision = output<PhaseGateDecisionEvent>();
  public pauseToggled = output<boolean>();

  public remainingSeconds = signal<number>(0);

  public hasTimer = computed<boolean>(() => {
    const g = this.gate();
    return g.autoContinueAt !== null || g.remainingSeconds > 0;
  });

  public formattedCountdown = computed<string>(() => {
    const total = Math.max(0, this.remainingSeconds());
    const mins = Math.floor(total / 60);
    const secs = total % 60;
    return `${mins}:${secs.toString().padStart(2, '0')}`;
  });

  constructor() {
    effect((onCleanup) => {
      const current = this.gate();

      const syncRemaining = (): void => {
        if (current.paused || !current.autoContinueAt) {
          this.remainingSeconds.set(Math.max(0, current.remainingSeconds));
          return;
        }
        const nowMs = Temporal.Now.instant().epochMilliseconds;
        const targetMs = current.autoContinueAt.epochMilliseconds;
        const diffSec = Math.max(0, Math.ceil((targetMs - nowMs) / 1000));
        this.remainingSeconds.set(diffSec);
      };

      syncRemaining();

      if (!current.paused && current.autoContinueAt) {
        const timerId = setInterval(syncRemaining, 1000);
        onCleanup(() => clearInterval(timerId));
      }
    });
  }

  public onContinue(): void {
    this.decision.emit({ action: PhaseGateAction.CONTINUE });
  }

  public onStop(): void {
    this.decision.emit({ action: PhaseGateAction.STOP });
  }

  public onTogglePause(): void {
    this.pauseToggled.emit(!this.gate().paused);
  }
}