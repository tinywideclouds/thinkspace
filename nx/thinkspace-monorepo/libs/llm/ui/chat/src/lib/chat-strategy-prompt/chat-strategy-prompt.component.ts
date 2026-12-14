import { ChangeDetectionStrategy, Component, input, output, signal } from '@angular/core';
import { DelegationStrategy } from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';

export interface StrategySelectionEvent {
  strategy: DelegationStrategy;
  autoAccept: boolean;
  challengeRetention?: ChallengeRetention | '';
}

@Component({
  selector: 'llm-chat-strategy-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="mt-4 p-4 rounded-xl border border-amber-200 bg-amber-50/80 shadow-2xs flex flex-col gap-3">
      <div class="flex items-center justify-between flex-wrap gap-2">
        <div class="flex flex-col gap-0.5">
          <strong class="text-xs font-bold uppercase tracking-wider text-amber-950">Select Next Step</strong>
          @if (hasVerificationFailure()) {
            <span class="text-xs text-red-700 font-bold">⚠️ Sub-agent verification failed. Review required.</span>
          }
        </div>
        <label class="flex items-center gap-1.5 text-xs text-amber-900 cursor-pointer">
          <input
            type="checkbox"
            class="accent-amber-700"
            [checked]="autoAccept()"
            (change)="toggleAutoAccept($event)"
          />
          <span>Auto-accept merged/synthesized result (skip final approval)</span>
        </label>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        @if (canMerge()) {
          <button
            type="button"
            (click)="select(DelegationStrategy.MERGE)"
            title="Mechanically combine non-competing candidate files into one branch with zero LLM synthesis"
            class="px-3 py-1.5 rounded-md text-xs font-bold bg-emerald-700 hover:bg-emerald-800 text-white border border-emerald-800 cursor-pointer transition-colors shadow-2xs">
            🔀 Merge Disjoint
          </button>
        }

        <button
          type="button"
          (click)="select(DelegationStrategy.MANUAL)"
          class="px-3 py-1.5 rounded-md text-xs font-bold bg-white hover:bg-gray-50 text-gray-800 border border-gray-300 cursor-pointer transition-colors">
          [1] Manual Review
        </button>
        <button
          type="button"
          (click)="select(DelegationStrategy.REVIEW)"
          class="px-3 py-1.5 rounded-md text-xs font-bold bg-white hover:bg-gray-50 text-gray-800 border border-gray-300 cursor-pointer transition-colors">
          [2] Assisted Review
        </button>
        <button
          type="button"
          (click)="select(DelegationStrategy.REFINE)"
          class="px-3 py-1.5 rounded-md text-xs font-bold bg-white hover:bg-gray-50 text-gray-800 border border-gray-300 cursor-pointer transition-colors">
          [3] Auto-Refine
        </button>

        @if (canChallenge()) {
          <div class="inline-flex items-center rounded-md border border-indigo-300 bg-indigo-50 overflow-hidden">
            <button
              type="button"
              (click)="select(DelegationStrategy.CHALLENGE)"
              title="Run blindfolded black-box adversarial tests against the public API surface"
              class="px-3 py-1.5 text-xs font-bold text-indigo-900 hover:bg-indigo-100 cursor-pointer transition-colors">
              🛡️ Adversarial Audit
            </button>
            <select
              aria-label="Adversarial test retention"
              [value]="challengeRetention()"
              (change)="onRetentionChange($event)"
              class="px-2 py-1.5 text-[11px] font-semibold bg-white text-indigo-800 border-l border-indigo-200 focus:outline-none cursor-pointer">
              <option value="">Default retention</option>
              <option value="ephemeral">Probe & strip</option>
              <option value="keep_on_fix">Keep if bug found</option>
              <option value="keep_always">Keep suite</option>
            </select>
          </div>
        }

        <button
          type="button"
          (click)="select(DelegationStrategy.SKIP)"
          class="px-3 py-1.5 rounded-md text-xs font-bold bg-white hover:bg-red-50 text-red-700 border border-red-200 cursor-pointer transition-colors">
          [0] Skip / Abort
        </button>
      </div>
    </div>
  `,
})
export class ChatStrategyPromptComponent {
  public readonly DelegationStrategy = DelegationStrategy;
  public autoAccept = signal<boolean>(false);
  public challengeRetention = signal<ChallengeRetention | ''>('');
  public hasVerificationFailure = input<boolean>(false);
  public canChallenge = input<boolean>(false);
  public canMerge = input<boolean>(false);
  public strategySelected = output<StrategySelectionEvent>();

  public toggleAutoAccept(event: Event): void {
    const target = event.target as HTMLInputElement;
    this.autoAccept.set(target.checked);
  }

  public onRetentionChange(event: Event): void {
    const val = (event.target as HTMLSelectElement).value as ChallengeRetention | '';
    this.challengeRetention.set(val);
  }

  public select(strategy: DelegationStrategy): void {
    const supportsAutoAccept =
      strategy === DelegationStrategy.REFINE || strategy === DelegationStrategy.MERGE;
    const out: StrategySelectionEvent = {
      strategy,
      autoAccept: supportsAutoAccept ? this.autoAccept() : false,
    };
    if (strategy === DelegationStrategy.CHALLENGE && this.challengeRetention()) {
      out.challengeRetention = this.challengeRetention();
    }
    this.strategySelected.emit(out);
  }
}