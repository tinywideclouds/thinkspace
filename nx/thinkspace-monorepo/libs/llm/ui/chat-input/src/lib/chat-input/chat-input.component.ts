import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  input,
  linkedSignal,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { ContextSource } from '@org/llm-domain-chat';
import {
  ComposerCommand,
  ComposerModePreset,
  ContextStrategy,
  ThinkStateShortcut,
} from '@org/llm-domain-thinkspace';
import { SlashCommandDrawerComponent } from '../slash-command-drawer/slash-command-drawer.component';
import {
  SlashFilterContext,
  buildComposerCommandsFromShortcuts,
  filterComposerCommands,
  matchAutoStageSlashInput,
  normalizeSlashCommandToken,
  resolveSlashContext,
} from '../slash-command-drawer/slash-command-drawer.models';
import { BangCommandDrawerComponent } from '../bang-command-drawer/bang-command-drawer.component';
import {
  BangAutocompleteItem,
  BangFilterContext,
  BangPipeRequestEvent,
  BangProviderSpec,
  BangQueryEvent,
  DEFAULT_BANG_PROVIDERS,
  StagedSourceInspectionView,
  StagedSourceSectionView,
  buildBangOptionDomId,
  filterBangProviders,
  formatCompactTokens,
  isPipeableContextSource,
  resolveBangContext,
  toContextSource,
} from '../bang-command-drawer/bang-command-drawer.models';
import {
  SelectableModelOption,
  SendOptionsPanelComponent,
} from '../send-options-panel/send-options-panel.component';
import { StagedCommandCardComponent } from '../staged-command-card/staged-command-card.component';
import {
  ASIDE_COMPOSER_COMMAND,
  ChatInputSubmission,
  buildChatInputSubmission,
  isAsideComposerCommand,
} from './chat-input.models';

export type ComposerDrawerKind = 'none' | 'commands' | 'options';

@Component({
  selector: 'llm-chat-input',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    SlashCommandDrawerComponent,
    SendOptionsPanelComponent,
    BangCommandDrawerComponent,
    StagedCommandCardComponent,
  ],
  templateUrl: './chat-input.component.html',
})
export class ChatInputComponent {
  private static readonly MAX_HEIGHT_REM = 13;
  public readonly listboxId = 'llm-slash-command-listbox';
  public readonly bangListboxId = 'llm-bang-context-listbox';

  public commands = input<ComposerCommand[]>([]);
  public shortcuts = input<ThinkStateShortcut[]>([]);
  public modePresets = input<ReadonlyArray<ComposerModePreset>>([]);
  public availableModels = input<ReadonlyArray<SelectableModelOption>>([]);
  public activeModePresetId = input<string>('auto');
  public activeContextStrategy = input<ContextStrategy>('auto');

  public hasChatRole = input<boolean>(false);
  public phaseGateActive = input<boolean>(false);
  public unansweredPromptActive = input<boolean>(false);
  public asideModeActive = input<boolean>(false);
  public asideHintActive = input<boolean>(false);
  public enableAsideCommand = input<boolean>(false);
  public canSubmit = input<boolean>(true);
  public submitBlockedLabel = input<string>('Syncing…');

  public bangProviders = input<ReadonlyArray<BangProviderSpec>>(DEFAULT_BANG_PROVIDERS);
  public bangSuggestions = input<BangAutocompleteItem[]>([]);
  public isBangLoading = input<boolean>(false);
  public sourceInspections = input<Readonly<Record<string, StagedSourceInspectionView>>>({});
  public pipingSourceUrls = input<ReadonlySet<string>>(new Set());

  public retryLastPrompt = output<void>();
  public bangQueryChanged = output<BangQueryEvent | null>();
  public sourceStaged = output<ContextSource>();
  public pipeSourceRequested = output<BangPipeRequestEvent>();
  public asideModeExited = output<void>();
  public modePresetChanged = output<string>();
  public contextStrategyChanged = output<ContextStrategy>();

  public promptInput = viewChild<ElementRef<HTMLTextAreaElement>>('promptInput');
  public sendPrompt = output<ChatInputSubmission>();
  public userActivity = output<void>();

  public openDrawer = signal<ComposerDrawerKind>('none');
  public isModelPinned = signal<boolean>(false);
  public selectedModePresetId = linkedSignal<string>(() => this.activeModePresetId() || 'auto');
  public selectedContextStrategy = linkedSignal<ContextStrategy>(
    () => this.activeContextStrategy() || 'auto'
  );
  public selectedRole = signal<'auto' | 'chat' | 'manager'>('auto');
  public modelOverride = signal<string>('');

  public activeCommand = signal<ComposerCommand | null>(null);
  public stagedSources = signal<ContextSource[]>([]);
  public sectionPickerSourceUrl = signal<string | null>(null);
  public sectionFilterText = signal<string>('');

  public shortcutPromptText = signal<string>('');
  public isEditingShortcutPrompt = signal<boolean>(false);
  public additionalText = signal<string>('');
  public highlightedIndex = signal<number>(0);
  public bangHighlightedIndex = signal<number>(0);

  private slashDismissedText = signal<string | null>(null);
  private bangDismissedText = signal<string | null>(null);
  private lastEmittedBangKey: string | null = null;
  private lastAsideModeSignal = false;

  public readonly formatCompactTokens = formatCompactTokens;
  public readonly isPipeableContextSource = isPipeableContextSource;

  constructor() {
    effect(() => {
      const externalAside = this.asideModeActive() && !this.phaseGateActive();
      const prev = this.lastAsideModeSignal;
      this.lastAsideModeSignal = externalAside;

      untracked(() => {
        if (externalAside && !this.activeCommand()) {
          this.activeCommand.set(ASIDE_COMPOSER_COMMAND);
        } else if (!externalAside && prev && isAsideComposerCommand(this.activeCommand())) {
          this.activeCommand.set(null);
        }
      });
    });

    effect(() => {
      const ctx = this.parsedBangInput();
      untracked(() => {
        const provider = ctx?.provider ?? null;
        if (provider) {
          const query = ctx?.query ?? '';
          const key = `${provider.id}:${query}`;
          if (this.lastEmittedBangKey !== key) {
            this.lastEmittedBangKey = key;
            this.bangQueryChanged.emit({ providerId: provider.id, query });
          }
          return;
        }

        if (this.lastEmittedBangKey !== null) {
          this.lastEmittedBangKey = null;
          this.bangQueryChanged.emit(null);
        }
      });
    });
  }

  public activePickerSource = computed<ContextSource | null>(() => {
    const url = this.sectionPickerSourceUrl();
    if (!url) {
      return null;
    }
    return this.stagedSources().find((s) => s.url === url) ?? null;
  });

  public activePickerInspection = computed<StagedSourceInspectionView | null>(() => {
    const url = this.sectionPickerSourceUrl();
    if (!url) {
      return null;
    }
    return this.inspectionForSourceUrl(url);
  });

  public filteredPickerSections = computed<ReadonlyArray<StagedSourceSectionView>>(() => {
    const insp = this.activePickerInspection();
    const all = insp?.sections ?? [];
    const q = this.sectionFilterText().trim().toLowerCase();
    if (!q) {
      return all;
    }
    return all.filter(
      (sec) =>
        sec.heading.toLowerCase().includes(q) || sec.id.toLowerCase().includes(q)
    );
  });

  public inspectionForSourceUrl(url: string): StagedSourceInspectionView | null {
    const map = this.sourceInspections();
    if (map[url]) {
      return map[url];
    }
    const base = url.split('#')[0];
    return map[base] ?? null;
  }

  public hasExplicitResolutionFragment(url: string): boolean {
    const idx = url.indexOf('#');
    return idx !== -1 && idx + 1 < url.length;
  }

  public isSourceOversizedUnresolved(src: ContextSource): boolean {
    if (this.hasExplicitResolutionFragment(src.url)) {
      return false;
    }
    const insp = this.inspectionForSourceUrl(src.url);
    return Boolean(insp?.status === 'ready' && insp.oversized);
  }

  public isSourcePiping(url: string): boolean {
    return this.pipingSourceUrls().has(url);
  }

  public toggleSectionPicker(url: string): void {
    if (this.sectionPickerSourceUrl() === url) {
      this.sectionPickerSourceUrl.set(null);
      this.sectionFilterText.set('');
      return;
    }
    this.sectionPickerSourceUrl.set(url);
    this.sectionFilterText.set('');
    this.userActivity.emit();
  }

  public closeSectionPicker(): void {
    this.sectionPickerSourceUrl.set(null);
    this.sectionFilterText.set('');
  }

  public applySectionChoice(
    originalUrl: string,
    targetUri: string,
    labelSuffix: string,
    estimatedTokens?: number
  ): void {
    this.stagedSources.update((current) =>
      current.map((src) => {
        if (src.url !== originalUrl) {
          return src;
        }
        const baseTitle = src.title.split(' · ')[0];
        const tokHint = formatCompactTokens(estimatedTokens);
        return {
          ...src,
          title: `${baseTitle} · ${labelSuffix}`,
          url: targetUri,
          retrievalUrl: targetUri,
          description: tokHint ? `${labelSuffix} (${tokHint})` : labelSuffix,
        };
      })
    );
    this.closeSectionPicker();
    this.userActivity.emit();
  }

  public replaceStagedSource(oldUrl: string, replacement: ContextSource): void {
    this.stagedSources.update((current) => {
      const hasReplacement = current.some(
        (s) => s.url === replacement.url && s.url !== oldUrl
      );
      if (hasReplacement) {
        return current.filter((s) => s.url !== oldUrl);
      }
      return current.map((s) => (s.url === oldUrl ? replacement : s));
    });
    if (this.sectionPickerSourceUrl() === oldUrl) {
      this.closeSectionPicker();
    }
  }

  public requestPipeStagedSource(src: ContextSource): void {
    if (!isPipeableContextSource(src) || this.isSourcePiping(src.url)) {
      return;
    }
    this.pipeSourceRequested.emit({
      source: src,
      replaceStagedUrl: src.url,
    });
    this.userActivity.emit();
  }

  public showAsideHint = computed<boolean>(
    () =>
      this.asideHintActive() &&
      !this.phaseGateActive() &&
      this.activeCommand() === null &&
      !this.isDrawerVisible() &&
      !this.isBangActive()
  );

  public activateAsideFromHint(): void {
    this.selectCommand(ASIDE_COMPOSER_COMMAND);
  }

  public effectiveCommands = computed<ComposerCommand[]>(() => {
    const provided = this.commands();
    const base =
      provided.length > 0
        ? provided
        : buildComposerCommandsFromShortcuts(this.shortcuts(), this.hasChatRole());

    if (!this.enableAsideCommand() && !this.asideModeActive() && !this.asideHintActive()) {
      return base;
    }
    if (base.some((cmd) => isAsideComposerCommand(cmd))) {
      return base;
    }
    return [ASIDE_COMPOSER_COMMAND, ...base];
  });

  public activeShortcut = computed<ThinkStateShortcut | null>(() => {
    const cmd = this.activeCommand();
    if (!cmd || cmd.kind !== 'template') {
      return null;
    }
    const rawId = cmd.id.startsWith('shortcut:') ? cmd.id.slice('shortcut:'.length) : cmd.id;
    return {
      id: rawId,
      slash: cmd.slash,
      label: cmd.label,
      description: cmd.description,
      role: cmd.role,
      flow: cmd.flow,
      prompt: cmd.prompt || '',
    };
  });

  public parsedSlashInput = computed<SlashFilterContext | null>(() => {
    if (this.phaseGateActive()) {
      return null;
    }
    const raw = this.additionalText();
    if (this.slashDismissedText() === raw) {
      return null;
    }
    return resolveSlashContext(this.effectiveCommands(), raw);
  });

  public parsedBangInput = computed<BangFilterContext | null>(() => {
    if (this.phaseGateActive()) {
      return null;
    }
    const raw = this.additionalText();
    if (this.bangDismissedText() === raw) {
      return null;
    }
    return resolveBangContext(this.bangProviders(), raw);
  });

  public isBangActive = computed<boolean>(() => {
    return this.parsedBangInput() !== null && this.bangProviders().length > 0;
  });

  public activeBangProvider = computed<BangProviderSpec | null>(() => {
    return this.parsedBangInput()?.provider ?? null;
  });

  public bangQuery = computed<string>(() => {
    return this.parsedBangInput()?.query ?? '';
  });

  public bangPipeToWorkbench = computed<boolean>(() => {
    return Boolean(this.parsedBangInput()?.pipeToWorkbench);
  });

  public bangPipePath = computed<string>(() => {
    return this.parsedBangInput()?.pipePath ?? '';
  });

  public filteredBangProviders = computed<BangProviderSpec[]>(() => {
    const ctx = this.parsedBangInput();
    if (!ctx || ctx.provider !== null) {
      return [];
    }
    return filterBangProviders(this.bangProviders(), ctx.query);
  });

  public clampedBangIndex = computed<number>(() => {
    const provider = this.activeBangProvider();
    const len = provider
      ? this.bangSuggestions().length
      : this.filteredBangProviders().length;
    if (len === 0) {
      return 0;
    }
    return Math.max(0, Math.min(this.bangHighlightedIndex(), len - 1));
  });

  public activeSlashParent = computed<ComposerCommand | null>(() => {
    return this.parsedSlashInput()?.parentCommand ?? null;
  });

  public isSlashFiltering = computed<boolean>(() => {
    return this.parsedSlashInput() !== null && this.effectiveCommands().length > 0;
  });

  public slashFilterQuery = computed<string>(() => {
    return this.parsedSlashInput()?.query ?? '';
  });

  public filteredCommands = computed<ComposerCommand[]>(() => {
    const parent = this.activeSlashParent();
    const pool =
      parent?.subcommands && parent.subcommands.length > 0
        ? parent.subcommands
        : this.effectiveCommands();
    return filterComposerCommands(pool, this.slashFilterQuery());
  });

  public clampedHighlightedIndex = computed<number>(() => {
    const list = this.filteredCommands();
    if (list.length === 0) {
      return 0;
    }
    return Math.max(0, Math.min(this.highlightedIndex(), list.length - 1));
  });

  public isCommandsDrawerOpen = computed<boolean>(() => {
    if (this.phaseGateActive() || this.isBangActive()) {
      return false;
    }
    return this.isSlashFiltering() || this.openDrawer() === 'commands';
  });

  public isOptionsDrawerOpen = computed<boolean>(() => {
    if (this.phaseGateActive() || this.isBangActive() || this.isSlashFiltering()) {
      return false;
    }
    return this.openDrawer() === 'options';
  });

  public isDrawerVisible = computed<boolean>(() => {
    return this.isCommandsDrawerOpen() || this.isOptionsDrawerOpen();
  });

  public activeDescendantId = computed<string | null>(() => {
    if (this.isBangActive()) {
      const provider = this.activeBangProvider();
      if (provider) {
        const target = this.bangSuggestions()[this.clampedBangIndex()];
        return target ? buildBangOptionDomId(this.bangListboxId, target) : null;
      }
      const targetProv = this.filteredBangProviders()[this.clampedBangIndex()];
      return targetProv ? `${this.bangListboxId}-prov-${targetProv.id}` : null;
    }

    if (!this.isSlashFiltering()) {
      return null;
    }
    const list = this.filteredCommands();
    const target = list[this.clampedHighlightedIndex()];
    if (!target) {
      return null;
    }
    const safeId = target.id.replace(/[^a-zA-Z0-9_-]/g, '-');
    return `${this.listboxId}-opt-${safeId}`;
  });

  public hasCommandsButton = computed<boolean>(() => {
    return this.effectiveCommands().length > 0;
  });

  public hasNonDefaultDispatchOptions = computed<boolean>(() => {
    return (
      this.selectedModePresetId() !== 'auto' ||
      this.selectedRole() !== 'auto' ||
      this.selectedContextStrategy() !== 'auto' ||
      Boolean(this.modelOverride().trim())
    );
  });

  public hasStagedCommandOrSource = computed<boolean>(() => {
    return this.activeCommand() !== null || this.stagedSources().length > 0;
  });

  public sendOptionsSummaryLabel = computed<string>(() => {
    const parts: string[] = [];
    const presetId = this.selectedModePresetId();
    if (presetId && presetId !== 'auto') {
      const preset = this.modePresets().find((p) => p.id === presetId);
      parts.push(preset?.label || presetId);
    }

    const strat = this.selectedContextStrategy();
    if (strat && strat !== 'auto') {
      parts.push(strat === 'medium' ? 'Med' : strat.charAt(0).toUpperCase() + strat.slice(1));
    }

    const modelOv = this.modelOverride().trim();
    if (modelOv) {
      const matched = this.availableModels().find(
        (m) => m.id === modelOv || m.name === modelOv
      );
      const shortLabel = matched
        ? matched.id
        : modelOv.replace(/^gemini-\d+(?:\.\d+)?-/i, '');
      parts.push(shortLabel);
    }

    return parts.length > 0 ? parts.join(' · ') : 'Auto';
  });

  public effectiveRoleForSubmission = computed<'auto' | 'chat' | 'manager'>(() => {
    const manualRole = this.selectedRole();
    if (manualRole !== 'auto') {
      return manualRole;
    }
    const presetId = this.selectedModePresetId();
    const preset = this.modePresets().find((p) => p.id === presetId);
    if (preset?.role === 'manager' || presetId === 'architect') {
      return 'manager';
    }
    if (preset?.role === 'chat' || presetId === 'chat') {
      return 'chat';
    }
    return 'auto';
  });

  public isShortcutModified = computed<boolean>(() => {
    const cmd = this.activeCommand();
    return (
      cmd !== null &&
      cmd.kind === 'template' &&
      this.shortcutPromptText() !== (cmd.prompt || '')
    );
  });

  public placeholderText = computed<string>(() => {
    if (this.phaseGateActive()) {
      return 'Type steering instructions for the next phase... (Shift+Enter for new line)';
    }
    const cmd = this.activeCommand();
    if (cmd) {
      if (cmd.placeholder) {
        return cmd.placeholder;
      }
      if (cmd.kind === 'template') {
        return 'Add extra context, target files, or constraints... (optional)';
      }
      return `Type instructions for ${cmd.label}... (Shift+Enter for new line)`;
    }
    if (this.stagedSources().length > 0) {
      return 'Ask about your attached context, or type ! for another source...';
    }
    if (this.unansweredPromptActive()) {
      return 'Append follow-up text to your unanswered prompt, or click Retry...';
    }
    if (this.asideHintActive()) {
      return 'Type /aside for an off-record side question while deep thinking runs...';
    }
    if (this.effectiveCommands().length > 0) {
      return 'Type your message, / for commands, or ! for files, Wikipedia & Gutenberg... (Shift+Enter for new line)';
    }
    return 'Type your message or ! for files, Wikipedia & Gutenberg... (Shift+Enter for new line)';
  });

  public onModePresetSelected(preset: ComposerModePreset): void {
    this.selectedModePresetId.set(preset.id);
    if (preset.role === 'manager') {
      this.selectedRole.set('manager');
    } else if (preset.role === 'chat') {
      this.selectedRole.set('chat');
    } else {
      this.selectedRole.set('auto');
    }
    this.modePresetChanged.emit(preset.id);
    this.userActivity.emit();
  }

  public onContextStrategyChanged(strategy: ContextStrategy): void {
    this.selectedContextStrategy.set(strategy);
    this.contextStrategyChanged.emit(strategy);
    this.userActivity.emit();
  }

  public toggleModelPinned(): void {
    this.isModelPinned.update((pinned) => !pinned);
    this.userActivity.emit();
  }

  public resetNonModelDispatchOptions(): void {
    this.selectedModePresetId.set('auto');
    this.selectedRole.set('auto');
    this.selectedContextStrategy.set('auto');
    this.modePresetChanged.emit('auto');
    this.contextStrategyChanged.emit('auto');
  }

  public resetDispatchOptions(): void {
    this.resetNonModelDispatchOptions();
    this.modelOverride.set('');
    this.isModelPinned.set(false);
    this.userActivity.emit();
  }

  public selectBangProvider(provider: BangProviderSpec): void {
    const inputEl = this.promptInput()?.nativeElement;
    const prefix = `${provider.bang} `;
    this.openDrawer.set('none');
    this.bangDismissedText.set(null);
    this.additionalText.set(prefix);
    this.bangHighlightedIndex.set(0);
    if (inputEl) {
      inputEl.value = prefix;
      inputEl.focus();
    }
    this.userActivity.emit();
  }

  public returnToBangProviders(): void {
    const inputEl = this.promptInput()?.nativeElement;
    this.bangDismissedText.set(null);
    this.additionalText.set('!');
    this.bangHighlightedIndex.set(0);
    if (inputEl) {
      inputEl.value = '!';
      inputEl.focus();
    }
    this.userActivity.emit();
  }

  public selectBangSuggestion(item: BangAutocompleteItem): void {
    const source = toContextSource(item);
    const activeCtx = this.parsedBangInput();
    const shouldPipe = Boolean(activeCtx?.pipeToWorkbench && isPipeableContextSource(source));
    const rawCmd = activeCtx?.rawToken?.trim() || '';
    const pipePath = activeCtx?.pipePath;

    const inputEl = this.promptInput()?.nativeElement;
    this.additionalText.set('');
    this.bangDismissedText.set(null);
    this.bangHighlightedIndex.set(0);
    if (inputEl) {
      inputEl.value = '';
      this.resetHeight(inputEl);
      inputEl.focus();
    }

    if (shouldPipe) {
      this.pipeSourceRequested.emit({
        source,
        ...(rawCmd ? { rawCommand: rawCmd } : {}),
        ...(pipePath ? { path: pipePath } : {}),
      });
      this.userActivity.emit();
      return;
    }

    let added = false;
    this.stagedSources.update((current) => {
      if (current.some((s) => s.url === source.url)) {
        return current;
      }
      added = true;
      return [...current, source];
    });
    if (added) {
      this.sourceStaged.emit(source);
    }
    this.userActivity.emit();
  }

  public removeStagedSource(url: string): void {
    this.stagedSources.update((current) => current.filter((s) => s.url !== url));
    if (this.sectionPickerSourceUrl() === url) {
      this.closeSectionPicker();
    }
    this.userActivity.emit();
  }

  public dismissBangFilter(): void {
    const current = this.additionalText();
    if (current) {
      this.bangDismissedText.set(current);
    }
  }

  public toggleCommandsDrawer(): void {
    if (this.isBangActive()) {
      this.dismissBangFilter();
    }
    if (this.isSlashFiltering()) {
      this.dismissSlashFilter();
      this.userActivity.emit();
      return;
    }
    this.openDrawer.update((cur) => (cur === 'commands' ? 'none' : 'commands'));
    this.userActivity.emit();
  }

  public toggleOptionsDrawer(): void {
    if (this.isBangActive()) {
      this.dismissBangFilter();
    }
    if (this.isSlashFiltering()) {
      this.dismissSlashFilter();
      this.openDrawer.set('options');
      this.userActivity.emit();
      return;
    }
    this.openDrawer.update((cur) => (cur === 'options' ? 'none' : 'options'));
    this.userActivity.emit();
  }

  public toggleToolbar(section: 'commands' | 'options' = 'commands'): void {
    if (section === 'options') {
      this.toggleOptionsDrawer();
      return;
    }
    this.toggleCommandsDrawer();
  }

  public returnToRootCommands(): void {
    const inputEl = this.promptInput()?.nativeElement;
    this.slashDismissedText.set(null);
    this.openDrawer.set('none');
    this.additionalText.set('/');
    this.highlightedIndex.set(0);
    if (inputEl) {
      inputEl.value = '/';
      inputEl.focus();
    }
    this.userActivity.emit();
  }

  public selectCommand(cmd: ComposerCommand, remainderText?: string): void {
    const inputEl = this.promptInput()?.nativeElement;

    if (cmd.subcommands && cmd.subcommands.length > 0) {
      const drillPrefix = `${cmd.slash} `;
      this.openDrawer.set('none');
      this.slashDismissedText.set(null);
      this.additionalText.set(drillPrefix);
      this.highlightedIndex.set(0);
      if (inputEl) {
        inputEl.value = drillPrefix;
        inputEl.focus();
      }
      this.userActivity.emit();
      return;
    }

    this.activeCommand.set(cmd);
    this.shortcutPromptText.set(cmd.kind === 'template' ? cmd.prompt || '' : '');
    this.isEditingShortcutPrompt.set(false);

    this.openDrawer.set('none');
    this.slashDismissedText.set(null);
    this.highlightedIndex.set(0);
    this.userActivity.emit();

    if (remainderText !== undefined) {
      this.additionalText.set(remainderText);
      if (inputEl) {
        inputEl.value = remainderText;
        if (remainderText) {
          this.autoResize(inputEl);
        } else {
          this.resetHeight(inputEl);
        }
      }
    } else if (this.parsedSlashInput() !== null) {
      this.additionalText.set('');
      if (inputEl) {
        inputEl.value = '';
        this.resetHeight(inputEl);
      }
    }

    if (inputEl) {
      inputEl.focus();
    }
  }

  public selectShortcut(shortcut: ThinkStateShortcut): void {
    const slash =
      normalizeSlashCommandToken(shortcut.slash || shortcut.id || shortcut.label) ||
      `/${shortcut.id}`;
    this.selectCommand({
      id: `shortcut:${shortcut.id}`,
      slash,
      label: shortcut.label,
      description: shortcut.description || shortcut.prompt,
      placeholder: 'Add extra context, target files, or constraints... (optional)',
      kind: 'template',
      role: shortcut.role,
      flow: shortcut.flow && shortcut.flow.toLowerCase() !== 'auto' ? shortcut.flow : undefined,
      prompt: shortcut.prompt,
    });
  }

  public clearCommand(): void {
    const wasAside = isAsideComposerCommand(this.activeCommand());
    this.activeCommand.set(null);
    this.shortcutPromptText.set('');
    this.isEditingShortcutPrompt.set(false);
    if (wasAside) {
      this.asideModeExited.emit();
    }
  }

  public clearShortcut(): void {
    this.clearCommand();
  }

  public dismissSlashFilter(): void {
    const current = this.additionalText();
    if (current) {
      this.slashDismissedText.set(current);
    }
    this.openDrawer.set('none');
  }

  public toggleEditShortcutPrompt(): void {
    this.isEditingShortcutPrompt.update((editing) => !editing);
    this.userActivity.emit();
  }

  public resetShortcutPrompt(): void {
    const cmd = this.activeCommand();
    if (cmd && cmd.kind === 'template') {
      this.shortcutPromptText.set(cmd.prompt || '');
    }
  }

  public onShortcutPromptChange(nextText: string): void {
    this.shortcutPromptText.set(nextText);
    this.userActivity.emit();
  }

  public onSectionFilterInput(event: Event): void {
    const target = event.target as HTMLInputElement | null;
    this.sectionFilterText.set(target?.value || '');
  }

  public onAdditionalInput(textarea: HTMLTextAreaElement): void {
    const raw = textarea.value;

    if (!this.phaseGateActive() && this.slashDismissedText() !== raw) {
      const stagedMatch = matchAutoStageSlashInput(this.effectiveCommands(), raw);
      if (stagedMatch) {
        this.selectCommand(stagedMatch.command, stagedMatch.remainder);
        return;
      }
    }

    if (this.slashDismissedText() !== null && this.slashDismissedText() !== raw) {
      this.slashDismissedText.set(null);
    }
    if (this.bangDismissedText() !== null && this.bangDismissedText() !== raw) {
      this.bangDismissedText.set(null);
    }

    this.additionalText.set(raw);
    this.highlightedIndex.set(0);
    this.bangHighlightedIndex.set(0);
    this.autoResize(textarea);
    this.userActivity.emit();
  }

  public onFocus(): void {
    this.userActivity.emit();
  }

  private handleBangKeydown(event: KeyboardEvent): boolean {
    if (event.key === 'Escape') {
      event.preventDefault();
      this.dismissBangFilter();
      return true;
    }

    const activeProvider = this.activeBangProvider();
    if (activeProvider) {
      const items = this.bangSuggestions();
      if (items.length > 0) {
        if (event.key === 'ArrowDown') {
          event.preventDefault();
          this.bangHighlightedIndex.update((idx) => (idx + 1) % items.length);
          return true;
        }
        if (event.key === 'ArrowUp') {
          event.preventDefault();
          this.bangHighlightedIndex.update((idx) => (idx - 1 + items.length) % items.length);
          return true;
        }
        if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
          event.preventDefault();
          const chosen = items[this.clampedBangIndex()];
          if (chosen) {
            this.selectBangSuggestion(chosen);
          }
          return true;
        }
      } else if (event.key === 'Enter' && !event.shiftKey) {
        event.preventDefault();
        return true;
      }
      return false;
    }

    const providers = this.filteredBangProviders();
    if (providers.length > 0) {
      if (event.key === 'ArrowDown') {
        event.preventDefault();
        this.bangHighlightedIndex.update((idx) => (idx + 1) % providers.length);
        return true;
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault();
        this.bangHighlightedIndex.update((idx) => (idx - 1 + providers.length) % providers.length);
        return true;
      }
      if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
        event.preventDefault();
        const chosenProv = providers[this.clampedBangIndex()];
        if (chosenProv) {
          this.selectBangProvider(chosenProv);
        }
        return true;
      }
    }
    return false;
  }

  private handleSlashKeydown(event: KeyboardEvent): boolean {
    const matches = this.filteredCommands();

    if (event.key === 'Escape') {
      event.preventDefault();
      this.dismissSlashFilter();
      return true;
    }

    if (matches.length > 0) {
      if (event.key === 'ArrowDown') {
        event.preventDefault();
        this.highlightedIndex.update((idx) => (idx + 1) % matches.length);
        return true;
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault();
        this.highlightedIndex.update((idx) => (idx - 1 + matches.length) % matches.length);
        return true;
      }
      if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
        event.preventDefault();
        const chosen = matches[this.clampedHighlightedIndex()];
        if (chosen) {
          this.selectCommand(chosen, '');
        }
        return true;
      }
    }
    return false;
  }

  public onKeydown(event: KeyboardEvent, textarea: HTMLTextAreaElement): void {
    if (event.key === 'Escape' && this.sectionPickerSourceUrl() !== null) {
      event.preventDefault();
      this.closeSectionPicker();
      return;
    }

    if (this.isBangActive() && this.handleBangKeydown(event)) {
      return;
    }

    if (this.isSlashFiltering()) {
      if (this.handleSlashKeydown(event)) {
        return;
      }
    } else if (event.key === 'Escape' && this.openDrawer() !== 'none') {
      event.preventDefault();
      this.openDrawer.set('none');
      return;
    }

    if (
      event.key === 'Backspace' &&
      !textarea.value &&
      isAsideComposerCommand(this.activeCommand())
    ) {
      event.preventDefault();
      this.clearCommand();
      return;
    }

    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      this.submitAndReset(textarea);
    }
  }

  public submitAndReset(textarea: HTMLTextAreaElement): void {
    const rawExtra = textarea.value;
    this.additionalText.set(rawExtra);
    const { submitted, keepAsideStaged } = this.submitInternal(rawExtra);
    if (submitted) {
      textarea.value = '';
      this.additionalText.set('');
      this.slashDismissedText.set(null);
      this.bangDismissedText.set(null);
      this.stagedSources.set([]);
      this.closeSectionPicker();
      if (keepAsideStaged) {
        this.activeCommand.set(ASIDE_COMPOSER_COMMAND);
      } else {
        this.clearCommand();
      }

      if (
        this.selectedModePresetId() !== 'auto' ||
        this.selectedRole() !== 'auto' ||
        this.selectedContextStrategy() !== 'auto'
      ) {
        this.resetNonModelDispatchOptions();
      }
      if (!this.isModelPinned() && this.modelOverride().trim()) {
        this.modelOverride.set('');
      }
      if (!this.isModelPinned() && this.openDrawer() === 'options') {
        this.openDrawer.set('none');
      }
      this.resetHeight(textarea);
    }
  }

  public submit(rawText: string): boolean {
    return this.submitInternal(rawText).submitted;
  }

  private submitInternal(rawText: string): {
    submitted: boolean;
    keepAsideStaged: boolean;
  } {
    if (!this.canSubmit()) {
      return { submitted: false, keepAsideStaged: false };
    }

    const { submission, matchedInlineTemplatePrompt } = buildChatInputSubmission({
      rawText,
      activeCommand: this.activeCommand(),
      shortcutPromptText: this.shortcutPromptText(),
      effectiveCommands: this.effectiveCommands(),
      phaseGateActive: this.phaseGateActive(),
      hasChatRole: this.hasChatRole(),
      selectedRole: this.effectiveRoleForSubmission(),
      contextStrategy: this.selectedContextStrategy(),
      modelOverride: this.modelOverride(),
      stagedSources: this.stagedSources(),
    });

    if (matchedInlineTemplatePrompt !== undefined) {
      this.shortcutPromptText.set(matchedInlineTemplatePrompt);
    }
    if (!submission) {
      return { submitted: false, keepAsideStaged: false };
    }

    this.sendPrompt.emit(submission);
    return {
      submitted: true,
      keepAsideStaged: Boolean(submission.isAside),
    };
  }

  public autoResize(textarea: HTMLTextAreaElement): void {
    if (typeof document === 'undefined' || typeof getComputedStyle === 'undefined') {
      return;
    }
    const rootFontSize = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
    const rawScale =
      parseFloat(getComputedStyle(textarea).getPropertyValue('--llm-font-scale')) || 1;
    const maxHeightPx = ChatInputComponent.MAX_HEIGHT_REM * rootFontSize * rawScale;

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