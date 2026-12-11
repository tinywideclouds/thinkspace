import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
  signal,
} from '@angular/core';
import {
  ModelFallbackAction,
  ModelFallbackRequest,
  ModelFallbackScope,
} from '@org/llm-domain-chat';

export interface ModelFallbackDecisionEvent {
  action: ModelFallbackAction;
  scope: ModelFallbackScope;
}

@Component({
  selector: 'llm-chat-fallback-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-fallback-prompt.component.html',
})
export class ChatFallbackPromptComponent {
  public request = input.required<ModelFallbackRequest>();
  public fallbackDecided = output<ModelFallbackDecisionEvent>();

  public selectedScope = signal<ModelFallbackScope>('ask');

  public readonly scopeOptions: ReadonlyArray<{
    value: ModelFallbackScope;
    label: string;
  }> = [
    { value: 'ask', label: 'Always ask' },
    { value: 'next_hour', label: 'Next hour' },
    { value: 'today', label: 'For today' },
    { value: 'always', label: 'Always' },
  ];

  public hasFallbackModel = computed<boolean>(
    () => Boolean(this.request().fallbackModel?.trim())
  );

  public choose(action: ModelFallbackAction): void {
    this.fallbackDecided.emit({
      action,
      scope: action === 'use_fallback' ? this.selectedScope() : 'ask',
    });
  }
}