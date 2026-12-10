import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

export interface ScaffoldRequestView {
  targetThinkState: string;
  reasoning: string;
  runtime?: string;
  image?: string;
  scaffoldDirectories?: string[];
}

@Component({
  selector: 'llm-chat-scaffold-prompt',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './chat-scaffold-prompt.component.html',
})
export class ChatScaffoldPromptComponent {
  public request = input.required<ScaffoldRequestView>();
  public scaffoldDecided = output<boolean>();

  public isContainerRuntime = computed<boolean>(
    () => (this.request().runtime || '').toLowerCase() === 'container'
  );

  public directories = computed<string[]>(
    () => this.request().scaffoldDirectories ?? []
  );

  public hasInfrastructureDetails = computed<boolean>(
    () => Boolean(this.request().image) || this.directories().length > 0
  );

  public decide(approved: boolean): void {
    this.scaffoldDecided.emit(approved);
  }
}