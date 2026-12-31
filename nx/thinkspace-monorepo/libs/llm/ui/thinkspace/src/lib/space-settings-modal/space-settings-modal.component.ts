import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  linkedSignal,
  output,
  signal,
} from '@angular/core';
import {
  ApplyStrategyInput,
  ChallengeRetention,
  ChallengeTrigger,
  LLMFallbackConfig,
  LLMFallbackPolicy,
  SpaceSettings,
  SpaceStrategiesCatalog,
} from '@org/llm-domain-thinkspace';

export type SpaceSettingsTab = 'workflow' | 'strategy';

function resolveInitialFallback(
  s: SpaceSettings
): { policy: LLMFallbackPolicy; until: string } {
  const fb = s.llmFallback;
  if (fb?.disabled || fb?.policy === 'disabled') {
    return { policy: 'disabled', until: '' };
  }
  if (fb?.policy === 'lease' && fb.until) {
    return { policy: 'lease', until: fb.until };
  }
  if (fb?.policy === 'always') {
    return { policy: 'always', until: '' };
  }
  return { policy: 'ask', until: '' };
}

@Component({
  selector: 'llm-space-settings-modal',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './space-settings-modal.component.html',
  host: {
    '(document:keydown.escape)': 'onEscape($event)',
  },
})
export class SpaceSettingsModalComponent {
  public spaceName = input<string>('');
  public settings = input.required<SpaceSettings>();
  public supportsChallenge = input<boolean>(false);
  public strategiesCatalog = input<SpaceStrategiesCatalog | null>(null);
  public isApplyingStrategy = input<boolean>(false);

  public saved = output<SpaceSettings>();
  public spaceStrategyApplied = output<ApplyStrategyInput>();
  public closed = output<void>();

  public activeTab = signal<SpaceSettingsTab>('workflow');

  public allowGuidedEpic = linkedSignal<boolean>(() => this.settings().allowGuidedEpic);
  public allowAgenticEpic = linkedSignal<boolean>(() => this.settings().allowAgenticEpic);
  public guidedAutoContinueSeconds = linkedSignal<number>(
    () => this.settings().guidedAutoContinueSeconds
  );
  public challengeTrigger = linkedSignal<ChallengeTrigger | ''>(
    () => this.settings().challengeTrigger || ''
  );
  public challengeRetention = linkedSignal<ChallengeRetention | ''>(
    () => this.settings().challengeRetention || ''
  );
  public fallbackPolicy = linkedSignal<LLMFallbackPolicy>(
    () => resolveInitialFallback(this.settings()).policy
  );
  public fallbackUntil = linkedSignal<string>(
    () => resolveInitialFallback(this.settings()).until
  );

  public selectedSpacePresetId = linkedSignal<string>(() => {
    const cat = this.strategiesCatalog();
    if (!cat) {
      return 'cohesive_architecture';
    }
    const sp = cat.spaceStrategy;
    const matched = cat.presets.find(
      (p) =>
        p.taggingProfile === sp.taggingProfile &&
        p.digestProfile === sp.digestProfile
    );
    return matched?.id || cat.presets[0]?.id || 'cohesive_architecture';
  });

  public spaceStrategyIntent = signal<string>('');

  public hasStrategiesCatalog = computed<boolean>(() => {
    const cat = this.strategiesCatalog();
    return Boolean(cat && cat.presets.length > 0);
  });

  public readonly timerPresets = [
    { label: 'Manual (Off)', seconds: 0 },
    { label: '1 min', seconds: 60 },
    { label: '5 min', seconds: 300 },
    { label: '10 min', seconds: 600 },
  ];

  public selectTab(tab: SpaceSettingsTab): void {
    this.activeTab.set(tab);
  }

  public onTimerInput(event: Event): void {
    const val = Number((event.target as HTMLInputElement).value);
    this.guidedAutoContinueSeconds.set(
      Number.isFinite(val) && val >= 0 ? Math.round(val) : 0
    );
  }

  public onTriggerChange(event: Event): void {
    this.challengeTrigger.set(
      (event.target as HTMLSelectElement).value as ChallengeTrigger | ''
    );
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

  public onSpaceIntentInput(event: Event): void {
    this.spaceStrategyIntent.set((event.target as HTMLTextAreaElement).value);
  }

  public onApplySpaceStrategy(): void {
    const presetId = this.selectedSpacePresetId();
    const userIntent = this.spaceStrategyIntent().trim();
    this.spaceStrategyApplied.emit({
      scope: 'space',
      ...(presetId ? { presetId } : {}),
      ...(userIntent ? { userIntent } : {}),
    });
  }

  public onEscape(event?: Event): void {
    if (event?.defaultPrevented) return;
    event?.preventDefault();
    event?.stopPropagation();
    this.closed.emit();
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