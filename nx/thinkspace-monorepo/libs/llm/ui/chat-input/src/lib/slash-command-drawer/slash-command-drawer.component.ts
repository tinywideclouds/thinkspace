import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
  signal,
} from '@angular/core';
import { ComposerCommand } from '@org/llm-domain-thinkspace';
import { filterComposerCommands } from './slash-command-drawer.models';

@Component({
  selector: 'llm-slash-command-drawer',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './slash-command-drawer.component.html',
})
export class SlashCommandDrawerComponent {
  public commands = input<ComposerCommand[]>([]);
  public parentCommand = input<ComposerCommand | null>(null);
  public isOpen = input<boolean>(false);
  public slashActive = input<boolean>(false);
  public filterQuery = input<string>('');
  public highlightedIndex = input<number>(0);
  public activeCommandId = input<string | null>(null);
  public hasChatRole = input<boolean>(false);
  public selectedRole = input<'chat' | 'manager'>('chat');
  public showRoleToggle = input<boolean>(true);
  public listboxId = input<string>('llm-slash-command-listbox');

  public commandSelected = output<ComposerCommand>();
  public roleChanged = output<'chat' | 'manager'>();
  public backToRootRequested = output<void>();
  public dismissed = output<void>();

  public hoveredCommand = signal<ComposerCommand | null>(null);
  public isHelpHover = signal<boolean>(false);
  public isHelpPinned = signal<boolean>(false);

  public isHelpVisible = computed<boolean>(
    () => this.isHelpHover() || this.isHelpPinned()
  );

  public normalizedQuery = computed<string>(() =>
    this.filterQuery().trim().replace(/^\/+/, '')
  );

  public activeCommandPool = computed<ComposerCommand[]>(() => {
    const parent = this.parentCommand();
    if (parent?.subcommands && parent.subcommands.length > 0) {
      return parent.subcommands;
    }
    return this.commands();
  });

  public filteredCommands = computed<ComposerCommand[]>(() =>
    filterComposerCommands(this.activeCommandPool(), this.filterQuery())
  );

  public modeCommands = computed<ComposerCommand[]>(() =>
    this.filteredCommands().filter((cmd) => cmd.kind === 'mode')
  );

  public templateCommands = computed<ComposerCommand[]>(() =>
    this.filteredCommands().filter((cmd) => cmd.kind === 'template')
  );

  public highlightedCommand = computed<ComposerCommand | null>(() => {
    const list = this.filteredCommands();
    if (list.length === 0) {
      return null;
    }
    const idx = Math.max(0, Math.min(this.highlightedIndex(), list.length - 1));
    return list[idx] ?? null;
  });

  public previewedCommand = computed<ComposerCommand | null>(() => {
    const hovered = this.hoveredCommand();
    if (hovered) {
      return hovered;
    }
    if (this.slashActive()) {
      return this.highlightedCommand();
    }
    return null;
  });

  public hasSubcommands(cmd: ComposerCommand): boolean {
    return Boolean(cmd.subcommands && cmd.subcommands.length > 0);
  }

  public isOptionHighlighted(cmd: ComposerCommand): boolean {
    if (!this.slashActive()) {
      return false;
    }
    return this.highlightedCommand()?.id === cmd.id;
  }

  public optionDomId(cmd: ComposerCommand): string {
    const safeId = cmd.id.replace(/[^a-zA-Z0-9_-]/g, '-');
    return `${this.listboxId()}-opt-${safeId}`;
  }

  public selectCommand(cmd: ComposerCommand): void {
    this.commandSelected.emit(cmd);
  }

  public toggleHelpPinned(): void {
    this.isHelpPinned.update((pinned) => !pinned);
  }
}