import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

export interface ThinkStateTransitionInspectEvent {
  thinkState: string;
  sourceRoot?: string;
}

@Component({
  selector: 'llm-thinkstate-transition-block',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block w-full my-1.5' },
  template: `
    <div class="flex items-center gap-3 w-full py-1 select-none">
      <div class="flex-1 border-t border-dashed border-amber-300/90"></div>

      <button
        type="button"
        (click)="onInspectClick()"
        [disabled]="!targetThinkState()"
        [title]="tooltipText()"
        class="px-3.5 py-1 rounded-full bg-amber-50/90 hover:bg-amber-100 disabled:opacity-60 disabled:cursor-default border border-amber-300 text-xs font-mono font-semibold text-amber-950 shadow-2xs cursor-pointer transition-colors flex items-center gap-2 max-w-full">
        <span class="font-bold">🏗️ Scaffolded</span>

        @if (targetThinkState(); as ts) {
          <span class="px-1.5 py-0.2 rounded bg-white border border-amber-200 text-amber-900 font-bold">
            {{ ts }}
          </span>
        } @else {
          <span class="truncate max-w-[32ch]">{{ content() }}</span>
        }

        @if (sourceRoot() && sourceRoot() !== 'main') {
          <span class="text-[11px] text-amber-800/90">
            · 📦 {{ sourceRoot() }}
          </span>
        }

        @if (postureBadge(); as badge) {
          <span class="px-1.5 py-0.2 rounded-full text-[10px] uppercase tracking-wider bg-white/90 border border-amber-200 text-amber-900">
            {{ badge }}
          </span>
        }

        @if (targetThinkState()) {
          <span class="text-[10px] font-sans font-bold uppercase tracking-wider text-amber-800 pl-0.5">
            Configure ▸
          </span>
        }
      </button>

      <div class="flex-1 border-t border-dashed border-amber-300/90"></div>
    </div>
  `,
})
export class ThinkStateTransitionBlockComponent {
  public content = input<string>('');
  public metadata = input<Record<string, string>>({});

  public inspectRequested = output<ThinkStateTransitionInspectEvent>();

  public targetThinkState = computed<string>(() =>
    (
      this.metadata()?.['to_think_state'] ||
      this.metadata()?.['transitioned_to'] ||
      ''
    ).trim()
  );

  public fromThinkState = computed<string>(() =>
    (this.metadata()?.['from_think_state'] || '').trim()
  );

  public sourceRoot = computed<string>(() =>
    (this.metadata()?.['source_root'] || '').trim()
  );

  public postureBadge = computed<string | null>(() => {
    const runtime = (this.metadata()?.['runtime'] || '').trim().toLowerCase();
    const verify = (this.metadata()?.['local_verify'] || '').trim().toLowerCase();

    if (runtime === 'container') {
      return '🐳 Container';
    }
    if (runtime === 'local') {
      if (verify === 'none') return '📝 Draft';
      if (verify === 'safe') return '🛡️ Safe Local';
      if (verify === 'full') return '⚠️ Full Local';
      return '💻 Local';
    }
    if (verify === 'none') return '📝 Draft';
    if (verify === 'safe') return '🛡️ Safe Local';
    if (verify === 'full') return '⚠️ Full Local';
    return null;
  });

  public tooltipText = computed<string>(() => {
    const target = this.targetThinkState();
    if (!target) {
      return this.content();
    }
    const cfgPath = (this.metadata()?.['config_path'] || '').trim();
    const from = this.fromThinkState();
    const prefix = from
      ? `Transitioned ${from} → ${target}`
      : `Initialized ${target} ThinkState`;
    return cfgPath
      ? `${prefix} (${cfgPath}) — click to inspect or update runtime & YAML`
      : `${prefix} — click to inspect or update runtime & YAML`;
  });

  public onInspectClick(): void {
    const target = this.targetThinkState();
    if (!target) {
      return;
    }
    const root = this.sourceRoot();
    this.inspectRequested.emit({
      thinkState: target,
      ...(root ? { sourceRoot: root } : {}),
    });
  }
}