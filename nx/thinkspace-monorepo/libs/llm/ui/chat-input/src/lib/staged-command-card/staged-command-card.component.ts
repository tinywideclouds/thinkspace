import { Component, computed, input, output } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ComposerCommand } from '@org/llm-core-facade';

@Component({
  selector: 'llm-staged-command-card',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './staged-command-card.component.html',
})
export class StagedCommandCardComponent {
  public command = input.required<ComposerCommand>();
  public promptText = input<string>('');
  public isEditingPrompt = input<boolean>(false);

  public promptTextChange = output<string>();
  public editToggled = output<void>();
  public resetRequested = output<void>();
  public cleared = output<void>();

  public isModified = computed<boolean>(() => {
    const cmd = this.command();
    return cmd.kind === 'template' && this.promptText() !== (cmd.prompt || '');
  });

  public onTextareaInput(event: Event): void {
    const target = event.target as HTMLTextAreaElement;
    this.promptTextChange.emit(target.value);
  }
}