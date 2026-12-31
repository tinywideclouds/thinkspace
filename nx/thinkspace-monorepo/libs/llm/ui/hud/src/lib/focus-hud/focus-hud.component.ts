import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  inject,
  input,
  linkedSignal,
  output,
  signal,
} from '@angular/core';
import { AttentionFocus, BranchTagState } from '@org/llm-domain-chat';
import {
  ApplyStrategyInput,
  GraphStrategyConfig,
  StrategyPreset,
} from '@org/llm-domain-thinkspace';

export type HudTagActionKind = 'set' | 'fast' | 'update' | 'pin' | 'unpin' | 'warm';
export type HudQuickComposeMode = 'set' | 'fast' | 'pin';

export interface HudTagCommandEvent {
  kind: HudTagActionKind;
  commandText: string;
}

const EMPTY_STRING_SET: ReadonlySet<string> = new Set<string>();

function parseCommaTags(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,\n]+/)) {
    const cleaned = part
      .trim()
      .replace(/^\[|\]$/g, '')
      .replace(/^#+/, '')
      .trim()
      .toLowerCase();
    if (cleaned && !seen.has(cleaned)) {
      seen.add(cleaned);
      out.push(cleaned);
    }
  }
  return out;
}

@Component({
  selector: 'llm-focus-hud',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './focus-hud.component.html',
  styleUrl: './focus-hud.component.scss',
  host: {
    class: 'block min-w-0',
    '(document:click)': 'onDocumentClick($event)',
    '(document:keydown.escape)': 'closePopovers()',
  },
})
export class FocusHudComponent {
  private hostEl = inject(ElementRef<HTMLElement>);

  public readonly focus = input<AttentionFocus | null>(null);
  public readonly tagState = input<BranchTagState | null>(null);
  public readonly tagWarmTurns = input<number>(0);
  public readonly activeHoverTag = input<string | null>(null);
  public readonly activeTagFilters = input<ReadonlySet<string>>(EMPTY_STRING_SET);
  public readonly tagFilterMode = input<'visual' | 'context'>('visual');

  public readonly effectiveStrategy = input<GraphStrategyConfig | null>(null);
  public readonly strategyPresets = input<ReadonlyArray<StrategyPreset>>([]);
  public readonly isApplyingStrategy = input<boolean>(false);

  public readonly tagHovered = output<string | null>();
  public readonly tagClicked = output<string>();
  public readonly tagFilterModeChanged = output<'visual' | 'context'>();
  public readonly tagCommandRequested = output<HudTagCommandEvent>();
  public readonly chatStrategyApplied = output<ApplyStrategyInput>();

  public isQuickTagOpen = signal<boolean>(false);
  public quickTagMode = signal<HudQuickComposeMode>('set');
  public quickTagInput = signal<string>('');

  public isStrategyOpen = signal<boolean>(false);
  public selectedPresetId = linkedSignal<string>(() => {
    const eff = this.effectiveStrategy();
    const presets = this.strategyPresets();
    if (!eff) {
      return presets[0]?.id || 'cohesive_architecture';
    }
    const matched = presets.find(
      (p) =>
        p.taggingProfile === eff.taggingProfile &&
        p.digestProfile === eff.digestProfile
    );
    return matched?.id || presets[0]?.id || 'cohesive_architecture';
  });
  public strategyPinnedInput = signal<string>('');
  public strategyIntentInput = signal<string>('');

  public pinnedTags = computed<string[]>(() => this.tagState()?.pinnedTags ?? []);

  public fastTags = computed<string[]>(() => {
    const pinnedSet = new Set(this.pinnedTags());
    return (this.tagState()?.fastTags ?? []).filter((t) => !pinnedSet.has(t));
  });

  public epochTags = computed<string[]>(() => {
    const ts = this.tagState();
    const pinnedSet = new Set(this.pinnedTags());
    const fastSet = new Set(this.fastTags());
    if (ts) {
      const explicitEpoch = (ts.epochTags ?? []).filter(
        (t) => !pinnedSet.has(t) && !fastSet.has(t)
      );
      if (
        explicitEpoch.length > 0 ||
        this.pinnedTags().length > 0 ||
        this.fastTags().length > 0
      ) {
        return explicitEpoch;
      }
    }
    return (this.focus()?.primaryFocus ?? []).filter(
      (t) => !pinnedSet.has(t) && !fastSet.has(t)
    );
  });

  public relatedTags = computed<string[]>(() => {
    const activeSet = new Set([
      ...this.pinnedTags(),
      ...this.epochTags(),
      ...this.fastTags(),
    ]);
    return (this.focus()?.relatedContext ?? []).filter((t) => !activeSet.has(t));
  });

  public hasAnyActiveTags = computed<boolean>(
    () =>
      this.pinnedTags().length > 0 ||
      this.epochTags().length > 0 ||
      this.fastTags().length > 0 ||
      this.relatedTags().length > 0
  );

  public effectiveWarmTurns = computed<number>(() => {
    const direct = this.tagWarmTurns();
    if (direct > 0) return direct;
    return Math.max(0, this.tagState()?.warmTurnsRemaining ?? 0);
  });

  public strategyBadgeLabel = computed<string>(() => {
    const eff = this.effectiveStrategy();
    if (!eff) {
      return 'Strategy';
    }
    const matched = this.strategyPresets().find(
      (p) =>
        p.taggingProfile === eff.taggingProfile &&
        p.digestProfile === eff.digestProfile
    );
    if (matched) {
      if (matched.id === 'episodic_salon') return 'Episodic';
      if (matched.id === 'cohesive_architecture') return 'Cohesive';
      if (matched.id === 'research_synthesis') return 'Research';
      if (matched.id === 'manual_curated') return 'Manual';
      return matched.label;
    }
    const prof = eff.taggingProfile || 'cohesive';
    return prof.charAt(0).toUpperCase() + prof.slice(1);
  });

  public isTagSelected(tag: string): boolean {
    return this.activeTagFilters().has(tag);
  }

  public toggleQuickTagComposer(mode: HudQuickComposeMode = 'set'): void {
    const wasOpenSameMode = this.isQuickTagOpen() && this.quickTagMode() === mode;
    this.isStrategyOpen.set(false);
    if (wasOpenSameMode) {
      this.isQuickTagOpen.set(false);
      return;
    }
    this.quickTagMode.set(mode);
    this.quickTagInput.set('');
    this.isQuickTagOpen.set(true);
  }

  public onQuickTagInput(event: Event): void {
    this.quickTagInput.set((event.target as HTMLInputElement).value);
  }

  public submitQuickTag(): void {
    const tags = parseCommaTags(this.quickTagInput());
    if (tags.length === 0) {
      return;
    }
    const mode = this.quickTagMode();
    const arg = tags.join(', ');
    this.tagCommandRequested.emit({
      kind: mode,
      commandText: `/tag ${mode} ${arg}`,
    });
    this.quickTagInput.set('');
    this.isQuickTagOpen.set(false);
  }

  public onUnpinTag(event: Event, tag: string): void {
    event.stopPropagation();
    this.tagCommandRequested.emit({
      kind: 'unpin',
      commandText: `/tag unpin ${tag}`,
    });
  }

  public toggleWarmAutoTagging(): void {
    const warm = this.effectiveWarmTurns();
    if (warm > 0) {
      this.tagCommandRequested.emit({
        kind: 'warm',
        commandText: '/tag warm 0',
      });
    } else {
      this.tagCommandRequested.emit({
        kind: 'warm',
        commandText: '/tag warm',
      });
    }
  }

  public toggleStrategyPopover(): void {
    const next = !this.isStrategyOpen();
    this.isQuickTagOpen.set(false);
    if (next) {
      this.strategyPinnedInput.set(this.pinnedTags().join(', '));
      this.strategyIntentInput.set('');
    }
    this.isStrategyOpen.set(next);
  }

  public onStrategyPinnedInput(event: Event): void {
    this.strategyPinnedInput.set((event.target as HTMLInputElement).value);
  }

  public onStrategyIntentInput(event: Event): void {
    this.strategyIntentInput.set((event.target as HTMLTextAreaElement).value);
  }

  public applyChatStrategy(): void {
    const presetId = this.selectedPresetId();
    const pinned = parseCommaTags(this.strategyPinnedInput());
    const userIntent = this.strategyIntentInput().trim();

    this.chatStrategyApplied.emit({
      scope: 'chat',
      ...(presetId ? { presetId } : {}),
      ...(pinned.length > 0 ? { pinnedTags: pinned } : {}),
      ...(userIntent ? { userIntent } : {}),
    });
    this.isStrategyOpen.set(false);
  }

  public closePopovers(): void {
    this.isQuickTagOpen.set(false);
    this.isStrategyOpen.set(false);
  }

  public onDocumentClick(event: MouseEvent): void {
    if (!this.isQuickTagOpen() && !this.isStrategyOpen()) {
      return;
    }
    const target = event.target as Node | null;
    if (target && !this.hostEl.nativeElement.contains(target)) {
      this.closePopovers();
    }
  }
}