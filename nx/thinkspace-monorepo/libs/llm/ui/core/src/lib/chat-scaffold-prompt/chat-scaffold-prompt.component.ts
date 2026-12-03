import { Component, computed, input, output } from '@angular/core';
import { CommonModule } from '@angular/common';
import { PendingScaffoldRequest } from '@org/llm-state-chat';

@Component({
  selector: 'llm-chat-scaffold-prompt',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './chat-scaffold-prompt.component.html',
})
export class ChatScaffoldPromptComponent {
  public request = input.required<PendingScaffoldRequest>();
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