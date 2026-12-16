import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
  signal,
} from '@angular/core';
import {
  FlowRecoveryDecision,
  FlowRecoveryRequest,
  RecoveryAction,
  WorkPackage,
} from '@org/llm-domain-chat';

@Component({
  selector: 'llm-chat-flow-recovery-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-flow-recovery-prompt.component.html',
})
export class ChatFlowRecoveryPromptComponent {
  public request = input.required<FlowRecoveryRequest>();
  public recoveryDecided = output<FlowRecoveryDecision>();

  public guidance = signal<string>('');

  public failedPackages = computed<WorkPackage[]>(
    () => this.request().failedPackages ?? []
  );

  public headlinePrompt = computed<string>(() => {
    const raw = (this.request().prompt || '').trim();
    return (
      raw ||
      'The automatic retry could not complete the planned sub-agent tasks. Retry again or cancel?'
    );
  });

  public updateGuidance(event: Event): void {
    this.guidance.set((event.target as HTMLInputElement).value);
  }

  public choose(action: RecoveryAction): void {
    const pkgs = this.failedPackages();
    const targetIds = pkgs.map((p) => p.id.trim()).filter(Boolean);
    const trimmedGuidance = this.guidance().trim();

    this.recoveryDecided.emit({
      action,
      ...(targetIds.length > 0 ? { targetPackageIds: targetIds } : {}),
      ...(trimmedGuidance ? { guidance: trimmedGuidance } : {}),
    });
  }
}