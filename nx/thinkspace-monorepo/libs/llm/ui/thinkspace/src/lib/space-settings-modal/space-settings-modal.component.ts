import { Component, effect, input, output, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  ChallengeRetention,
  ChallengeTrigger,
  LLMFallbackConfig,
  LLMFallbackPolicy,
  SpaceSettings,
} from '@org/llm-core-facade';

@Component({
  selector: 'llm-space-settings-modal',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './space-settings-modal.component.html',
})
export class SpaceSettingsModalComponent {
  public spaceName = input<string>('');
  public settings = input.required<SpaceSettings>();
  public supportsChallenge = input<boolean>(false);

  public saved = output<SpaceSettings>();
  public closed = output<void>();

  public allowGuidedEpic = signal<boolean>(true);
  public allowAgenticEpic = signal<boolean>(false);
  public guidedAutoContinueSeconds = signal<number>(300);
  public challengeTrigger = signal<ChallengeTrigger | ''>('');
  public challengeRetention = signal<ChallengeRetention | ''>('');
  public fallbackPolicy = signal<LLMFallbackPolicy>('ask');
  public fallbackUntil = signal<string>('');

  public readonly timerPresets = [
    { label: 'Manual (Off)', seconds: 0 },
    { label: '1 min', seconds: 60 },
    { label: '5 min', seconds: 300 },
    { label: '10 min', seconds: 600 },
  ];

  constructor() {
    effect(() => {
      const s = this.settings();
      this.allowGuidedEpic.set(s.allowGuidedEpic);
      this.allowAgenticEpic.set(s.allowAgenticEpic);
      this.guidedAutoContinueSeconds.set(s.guidedAutoContinueSeconds);
      this.challengeTrigger.set(s.challengeTrigger || '');
      this.challengeRetention.set(s.challengeRetention || '');

      const fb = s.llmFallback;
      if (fb?.disabled || fb?.policy === 'disabled') {
        this.fallbackPolicy.set('disabled');
        this.fallbackUntil.set('');
      } else if (fb?.policy === 'lease' && fb.until) {
        this.fallbackPolicy.set('lease');
        this.fallbackUntil.set(fb.until);
      } else if (fb?.policy === 'always') {
        this.fallbackPolicy.set('always');
        this.fallbackUntil.set('');
      } else {
        this.fallbackPolicy.set('ask');
        this.fallbackUntil.set('');
      }
    });
  }

  public onTimerInput(event: Event): void {
    const val = Number((event.target as HTMLInputElement).value);
    this.guidedAutoContinueSeconds.set(Number.isFinite(val) && val >= 0 ? Math.round(val) : 0);
  }

  public onTriggerChange(event: Event): void {
    this.challengeTrigger.set((event.target as HTMLSelectElement).value as ChallengeTrigger | '');
  }

  public onRetentionChange(event: Event): void {
    this.challengeRetention.set(
      (event.target as HTMLSelectElement).value as ChallengeRetention | ''
    );
  }

  public onFallbackPolicyChange(event: Event): void {
    const next = (event.target as HTMLSelectElement).value as LLMFallbackPolicy;
    this.fallbackPolicy.set(next);
    if (next !== 'lease') {
      this.fallbackUntil.set('');
    }
  }

  private buildSavedFallback(base: SpaceSettings): LLMFallbackConfig | undefined {
    const policy = this.fallbackPolicy();
    if (policy === 'disabled') {
      return { disabled: true, policy: 'disabled' };
    }
    if (policy === 'always') {
      return { policy: 'always' };
    }
    if (policy === 'lease' && this.fallbackUntil()) {
      return { policy: 'lease', until: this.fallbackUntil() };
    }
    if (base.llmFallback !== undefined) {
      return { policy: 'ask' };
    }
    return undefined;
  }

  public onSave(): void {
    const base = this.settings();
    const nextFallback = this.buildSavedFallback(base);
    const out: SpaceSettings = {
      ...base,
      allowGuidedEpic: this.allowGuidedEpic(),
      allowAgenticEpic: this.allowAgenticEpic(),
      guidedAutoContinueSeconds: Math.max(0, this.guidedAutoContinueSeconds()),
      challengeTrigger: this.challengeTrigger(),
      challengeRetention: this.challengeRetention(),
    };
    if (nextFallback !== undefined) {
      out.llmFallback = nextFallback;
    } else {
      delete out.llmFallback;
    }
    this.saved.emit(out);
  }
}