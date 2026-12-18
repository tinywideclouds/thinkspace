import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { DEFAULT_SOURCE_ROOT_ID, SourceRoot, normalizeSourceRootId } from '@org/llm-domain-workbench';

@Component({
  selector: 'llm-workbench-root-bar',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block shrink-0' },
  template: `
    <div class="px-2.5 py-1.5 bg-slate-50 border-b border-gray-200 flex items-center justify-between gap-2">
      <div class="flex items-center gap-1.5 min-w-0 flex-1">
        <span class="text-xs shrink-0" aria-hidden="true">📦</span>

        @if (hasMultipleRoots()) {
          <select
            aria-label="Select workbench source root"
            [value]="normalizedActiveRoot()"
            (change)="onRootChange($event)"
            class="min-w-0 flex-1 px-2 py-1 text-xs font-semibold text-gray-800 bg-white border border-gray-300 rounded-md focus:outline-none focus:ring-2 focus:ring-indigo-500 cursor-pointer truncate">
            @for (root of effectiveRoots(); track root.id) {
              <option [value]="root.id">
                {{ root.name || root.id }} ({{ root.id }})
              </option>
            }
          </select>
        } @else {
          <div class="flex items-center gap-1.5 min-w-0 truncate">
            <span class="text-xs font-bold text-gray-800 truncate">
              {{ currentRoot().name || currentRoot().id }}
            </span>
            <code class="text-[10px] font-mono text-gray-500 bg-white px-1.5 py-0.5 rounded border border-gray-200">
              {{ currentRoot().id }}
            </code>
          </div>
        }

        @if (currentRoot().runtime === 'container') {
          <span
            title="Containerized workbench runtime"
            class="px-1.5 py-0.5 rounded text-[9.5px] font-mono font-bold uppercase bg-indigo-50 text-indigo-700 border border-indigo-200 shrink-0">
            🐳
          </span>
        } @else {
          <span
            title="Local host workbench runtime"
            class="px-1.5 py-0.5 rounded text-[9.5px] font-mono font-bold uppercase bg-emerald-50 text-emerald-800 border border-emerald-200 shrink-0">
            💻
          </span>
        }
      </div>

      <button
        type="button"
        (click)="organizeToggled.emit()"
        [attr.aria-pressed]="isOrganizing()"
        aria-label="Organize workbench roots and ThinkStates"
        title="Manage source roots, Git mounts, runtimes, and ThinkState YAML"
        [class]="(isOrganizing()
          ? 'bg-indigo-600 text-white border-indigo-600 shadow-2xs'
          : 'bg-white text-gray-700 border-gray-300 hover:bg-indigo-50 hover:text-indigo-700 hover:border-indigo-300')
          + ' px-2 py-1 rounded-md border text-[11px] font-bold cursor-pointer transition-colors flex items-center gap-1 shrink-0'">
        <span>⚙️</span>
        <span>Organize</span>
      </button>
    </div>
  `,
})
export class WorkbenchRootBarComponent {
  public roots = input<ReadonlyArray<SourceRoot>>([]);
  public activeRootId = input<string>(DEFAULT_SOURCE_ROOT_ID);
  public isOrganizing = input<boolean>(false);

  public rootSelected = output<string>();
  public organizeToggled = output<void>();

  public normalizedActiveRoot = computed<string>(() =>
    normalizeSourceRootId(this.activeRootId())
  );

  public effectiveRoots = computed<ReadonlyArray<SourceRoot>>(() => {
    const list = this.roots();
    if (list.length > 0) {
      return list;
    }
    return [{ id: DEFAULT_SOURCE_ROOT_ID, name: 'Main', thinkStates: [] }];
  });

  public hasMultipleRoots = computed<boolean>(() => this.effectiveRoots().length > 1);

  public currentRoot = computed<SourceRoot>(() => {
    const active = this.normalizedActiveRoot();
    return (
      this.effectiveRoots().find((r) => normalizeSourceRootId(r.id) === active) ??
      this.effectiveRoots()[0]
    );
  });

  public onRootChange(event: Event): void {
    const value = normalizeSourceRootId((event.target as HTMLSelectElement).value);
    this.rootSelected.emit(value);
  }
}