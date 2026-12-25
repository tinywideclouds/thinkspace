import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
  signal,
} from '@angular/core';
import {
  ComposerModePreset,
  ContextStrategy,
} from '@org/llm-domain-thinkspace';

export interface SelectableModelOption {
  id: string;
  name: string;
  family?: string;
  description?: string;
}

export interface StrategyPillOption {
  value: ContextStrategy;
  label: string;
  hint: string;
}

export type SendOptionsTab = 'model' | 'memory' | 'role';

@Component({
  selector: 'llm-send-options-panel',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './send-options-panel.component.html',
})
export class SendOptionsPanelComponent {
  public modePresets = input<ReadonlyArray<ComposerModePreset>>([]);
  public availableModels = input<ReadonlyArray<SelectableModelOption>>([]);
  public hasChatRole = input<boolean>(false);
  public showRoleToggle = input<boolean>(true);
  public selectedModePresetId = input<string>('auto');
  public selectedContextStrategy = input<ContextStrategy>('auto');
  public modelOverride = input<string>('');
  public isModelPinned = input<boolean>(false);

  public modePresetSelected = output<ComposerModePreset>();
  public contextStrategyChanged = output<ContextStrategy>();
  public modelOverrideChanged = output<string>();
  public modelPinToggled = output<void>();
  public resetRequested = output<void>();

  public activeTab = signal<SendOptionsTab>('model');
  public hoveredModelId = signal<string | null>(null);

  public isMemoryInfoHover = signal<boolean>(false);
  public isMemoryInfoPinned = signal<boolean>(false);
  public isRoleInfoHover = signal<boolean>(false);
  public isRoleInfoPinned = signal<boolean>(false);

  public isMemoryInfoVisible = computed<boolean>(
    () => this.isMemoryInfoHover() || this.isMemoryInfoPinned()
  );

  public isRoleInfoVisible = computed<boolean>(
    () => this.isRoleInfoHover() || this.isRoleInfoPinned()
  );

  public readonly strategyOptions: ReadonlyArray<StrategyPillOption> = [
    { value: 'auto', label: 'Auto', hint: 'Use active role default memory window' },
    { value: 'short', label: 'Short', hint: 'No mapbook · 2 recent turns · 1 recalled digest' },
    { value: 'medium', label: 'Med', hint: 'Compact mapbook · 4 recent turns · 3 recalled digests' },
    { value: 'long', label: 'Long', hint: 'Full AST contracts · all post-horizon turns & focused digests' },
  ];

  public effectiveModePresets = computed<ReadonlyArray<ComposerModePreset>>(() => {
    const provided = this.modePresets();
    if (provided.length > 0) {
      return provided;
    }
    if (!this.hasChatRole()) {
      return [
        { id: 'auto', label: 'Auto', defaultStrategy: 'long' },
        { id: 'architect', label: 'Architect', role: 'manager', defaultStrategy: 'long' },
      ];
    }
    return [
      { id: 'auto', label: 'Auto', defaultStrategy: 'medium' },
      { id: 'chat', label: 'Chat', role: 'chat', defaultStrategy: 'medium' },
      { id: 'architect', label: 'Architect', role: 'manager', defaultStrategy: 'long' },
    ];
  });

  public activePreset = computed<ComposerModePreset | null>(() => {
    const presets = this.effectiveModePresets();
    const targetId = this.selectedModePresetId();
    return presets.find((p) => p.id === targetId) ?? presets[0] ?? null;
  });

  public effectiveModelOptions = computed<ReadonlyArray<SelectableModelOption>>(() => {
    const explicit = this.availableModels();
    if (explicit.length > 0) {
      return explicit;
    }

    const seen = new Set<string>();
    const derived: SelectableModelOption[] = [];
    for (const preset of this.modePresets()) {
      const model = (preset.model || '').trim();
      if (!model || seen.has(model)) {
        continue;
      }
      seen.add(model);
      derived.push({
        id: model,
        name: model,
        description: `${preset.label} preset model`,
      });
    }
    return derived;
  });

  public selectedModelOption = computed<SelectableModelOption | null>(() => {
    const current = this.modelOverride().trim();
    if (!current) {
      return null;
    }
    return (
      this.effectiveModelOptions().find(
        (m) => m.id === current || m.name === current
      ) ?? null
    );
  });

  public previewedModelCaption = computed<string>(() => {
    const hoveredId = this.hoveredModelId();
    if (hoveredId !== null) {
      if (hoveredId === '') {
        const presetModel = this.activePreset()?.model?.trim();
        return presetModel
          ? `Default uses role model (${presetModel})`
          : 'Default lets the active role choose its configured model';
      }
      const hovered = this.effectiveModelOptions().find((m) => m.id === hoveredId);
      if (hovered) {
        return hovered.description
          ? `${hovered.name} — ${hovered.description}`
          : hovered.name;
      }
    }

    const active = this.selectedModelOption();
    if (active) {
      return active.description
        ? `${active.name} — ${active.description}`
        : active.name;
    }

    const presetModel = this.activePreset()?.model?.trim();
    const presetThinking = this.activePreset()?.thinking?.trim();
    if (presetModel) {
      return `Role default: ${presetModel}${presetThinking ? ' · ' + presetThinking : ''}`;
    }
    return 'Auto-selects model from active role in models.yaml';
  });

  public modelTabSummary = computed<string>(() => {
    const active = this.selectedModelOption();
    if (active) {
      return this.hasDistinctTierAlias(active)
        ? active.id
        : this.shortModelName(active.name);
    }
    const raw = this.modelOverride().trim();
    return raw ? this.shortModelName(raw) : 'Default';
  });

  public memoryTabSummary = computed<string>(() => {
    const strat = this.selectedContextStrategy();
    if (strat === 'auto') {
      return 'Auto';
    }
    return strat === 'medium' ? 'Med' : strat.charAt(0).toUpperCase() + strat.slice(1);
  });

  public roleTabSummary = computed<string>(() => {
    return this.activePreset()?.label || 'Auto';
  });

  public effectiveTab = computed<SendOptionsTab>(() => {
    const tab = this.activeTab();
    if (tab === 'role' && (!this.showRoleToggle() || this.effectiveModePresets().length === 0)) {
      return 'model';
    }
    return tab;
  });

  public hasDistinctTierAlias(option: SelectableModelOption): boolean {
    return option.id.trim().toLowerCase() !== option.name.trim().toLowerCase();
  }

  public shortModelName(rawName: string): string {
    return rawName.trim().replace(/^gemini-\d+(?:\.\d+)?-/i, '');
  }

  public hasNonDefaultOptions = computed<boolean>(() => {
    return (
      this.selectedModePresetId() !== 'auto' ||
      this.selectedContextStrategy() !== 'auto' ||
      Boolean(this.modelOverride().trim())
    );
  });

  public selectTab(tab: SendOptionsTab): void {
    this.activeTab.set(tab);
  }

  public toggleMemoryInfoPinned(): void {
    this.isMemoryInfoPinned.update((v) => !v);
  }

  public toggleRoleInfoPinned(): void {
    this.isRoleInfoPinned.update((v) => !v);
  }

  public selectModel(modelId: string): void {
    const next = modelId.trim();
    const current = this.modelOverride().trim();
    if (next && next === current) {
      this.modelOverrideChanged.emit('');
      return;
    }
    this.modelOverrideChanged.emit(next);
  }
}