import { Component, ElementRef, computed, input, output, signal, viewChild } from '@angular/core';
import { CommonModule } from '@angular/common';
import {
  EscalationFlow,
  SubmitPromptOptions,
  ThinkStateShortcut,
  parseShortcutEscalationFlow,
} from '@org/llm-core-facade';

export interface ChatComposerSubmission extends SubmitPromptOptions {
  text: string;
}

@Component({
  selector: 'llm-chat-input',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './chat-input.component.html',
})
export class ChatInputComponent {
  private static readonly MAX_HEIGHT_REM = 13;

  public shortcuts = input<ThinkStateShortcut[]>([]);
  public hasChatRole = input<boolean>(false);
  public phaseGateActive = input<boolean>(false);

  public promptInput = viewChild<ElementRef<HTMLTextAreaElement>>('promptInput');
  public sendPrompt = output<ChatComposerSubmission>();
  public userActivity = output<void>();

  public isToolbarOpen = signal<boolean>(false);
  public selectedRole = signal<'chat' | 'manager'>('chat');
  public activeShortcut = signal<ThinkStateShortcut | null>(null);
  public shortcutPromptText = signal<string>('');
  public isEditingShortcutPrompt = signal<boolean>(false);
  public additionalText = signal<string>('');

  public hasToolbarOptions = computed<boolean>(() => {
    return this.shortcuts().length > 0 || this.hasChatRole();
  });

  public hasNonDefaultMode = computed<boolean>(() => {
    return (
      this.activeShortcut() !== null ||
      (this.hasChatRole() && this.selectedRole() === 'manager')
    );
  });

  public isShortcutModified = computed<boolean>(() => {
    const sc = this.activeShortcut();
    return sc !== null && this.shortcutPromptText() !== sc.prompt;
  });

  public placeholderText = computed<string>(() => {
    if (this.phaseGateActive()) {
      return 'Type steering instructions for the next phase... (Shift+Enter for new line)';
    }
    if (this.activeShortcut()) {
      return 'Add extra context, target files, or constraints... (optional)';
    }
    return 'Type your message... (Shift+Enter for new line)';
  });

  public toggleToolbar(): void {
    this.isToolbarOpen.update((open) => !open);
    this.userActivity.emit();
  }

  public selectShortcut(shortcut: ThinkStateShortcut): void {
    this.activeShortcut.set(shortcut);
    this.shortcutPromptText.set(shortcut.prompt);
    this.isEditingShortcutPrompt.set(false);
    this.userActivity.emit();

    const inputEl = this.promptInput()?.nativeElement;
    if (inputEl) {
      inputEl.focus();
    }
  }

  public clearShortcut(): void {
    this.activeShortcut.set(null);
    this.shortcutPromptText.set('');
    this.isEditingShortcutPrompt.set(false);
  }

  public toggleEditShortcutPrompt(): void {
    this.isEditingShortcutPrompt.update((editing) => !editing);
    this.userActivity.emit();
  }

  public resetShortcutPrompt(): void {
    const sc = this.activeShortcut();
    if (sc) {
      this.shortcutPromptText.set(sc.prompt);
    }
  }

  public onShortcutPromptInput(event: Event): void {
    const target = event.target as HTMLTextAreaElement;
    this.shortcutPromptText.set(target.value);
    this.userActivity.emit();
  }

  public onAdditionalInput(textarea: HTMLTextAreaElement): void {
    this.additionalText.set(textarea.value);
    this.autoResize(textarea);
    this.userActivity.emit();
  }

  public onFocus(): void {
    this.userActivity.emit();
  }

  public onKeydown(event: KeyboardEvent, textarea: HTMLTextAreaElement): void {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      this.submitAndReset(textarea);
    }
  }

  public submitAndReset(textarea: HTMLTextAreaElement): void {
    const rawExtra = textarea.value;
    this.additionalText.set(rawExtra);
    const submitted = this.submit(rawExtra);
    if (submitted) {
      textarea.value = '';
      this.additionalText.set('');
      this.clearShortcut();
      this.resetHeight(textarea);
    }
  }

  public submit(rawText: string): boolean {
    const shortcut = this.activeShortcut();
    const extra = rawText.trim();

    if (shortcut) {
      const coreText = this.shortcutPromptText().trim();
      if (!coreText && !extra) {
        return false;
      }

      const flowOverride = parseShortcutEscalationFlow(shortcut.flow);
      this.sendPrompt.emit({
        text: coreText,
        additionalContext: extra || undefined,
        roleOverride: shortcut.role || undefined,
        flowOverride: flowOverride !== EscalationFlow.UNSPECIFIED ? flowOverride : undefined,
      });
      return true;
    }

    if (!extra) {
      return false;
    }

    const roleOverride =
      this.hasChatRole() && this.selectedRole() === 'manager' ? 'manager' : undefined;

    this.sendPrompt.emit({
      text: extra,
      roleOverride,
    });
    return true;
  }

  public autoResize(textarea: HTMLTextAreaElement): void {
    const rootFontSize = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
    const maxHeightPx = ChatInputComponent.MAX_HEIGHT_REM * rootFontSize;

    textarea.style.height = 'auto';
    const nextRem = Math.min(textarea.scrollHeight, maxHeightPx) / rootFontSize;
    textarea.style.height = `${nextRem}rem`;
    textarea.style.overflowY = textarea.scrollHeight > maxHeightPx ? 'auto' : 'hidden';
  }

  private resetHeight(textarea: HTMLTextAreaElement): void {
    textarea.style.height = 'auto';
    textarea.style.overflowY = 'hidden';
  }
}