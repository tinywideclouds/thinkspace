import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { ComposerCommand } from '@org/llm-domain-thinkspace';

@Component({
  selector: 'llm-staged-command-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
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