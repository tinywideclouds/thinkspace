import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

@Component({
  selector: 'ui-node-inspector-shell',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block w-full h-full' },
  template: `
    <aside
      class="w-full h-full bg-white border-r border-gray-200 flex flex-col font-sans overflow-hidden"
    >
      <div
        class="px-4 py-3 border-b border-gray-200 bg-gray-50 flex justify-between items-start gap-2 shrink-0"
      >
        <div class="min-w-0">
          <div class="flex items-center gap-2 mb-1 flex-wrap">
            @if (typeLabel()) {
              <span
                [class]="
                  badgeVariant() === 'indigo'
                    ? 'text-[10px] font-bold uppercase tracking-wider px-2 py-0.5 rounded bg-indigo-100 text-indigo-800 border border-indigo-200'
                    : 'text-[10px] font-bold uppercase tracking-wider px-2 py-0.5 rounded bg-blue-100 text-blue-800'
                "
              >
                {{ typeLabel() }}
              </span>
            }
            @if (nodeId()) {
              <span
                class="text-[11px] font-mono text-gray-400 truncate"
                [title]="nodeId()!"
              >
                {{ shortNodeId() || nodeId()!.slice(0, 8) }}
              </span>
            }
          </div>
          <h2
            class="text-sm font-bold text-gray-900 m-0 truncate"
            [title]="title()"
          >
            {{ title() }}
          </h2>
        </div>

        <div class="flex items-center gap-1.5 shrink-0">
          <ng-content select="[inspectorHeaderActions]"></ng-content>

          @if (closable()) {
            <button
              type="button"
              (click)="closed.emit()"
              aria-label="Close inspector"
              class="text-gray-400 hover:text-gray-700 text-xl leading-none bg-transparent border-0 cursor-pointer px-1"
            >
              ×
            </button>
          }
        </div>
      </div>

      <div
        class="flex-1 overflow-y-auto p-4 flex flex-col gap-4 bg-gray-50/50"
      >
        <ng-content></ng-content>
      </div>
    </aside>
  `,
})
export class NodeInspectorShellComponent {
  public title = input.required<string>();
  public typeLabel = input<string>('');
  public nodeId = input<string | null>(null);
  public shortNodeId = input<string | null>(null);
  public badgeVariant = input<'blue' | 'indigo'>('blue');
  public closable = input<boolean>(true);

  public closed = output<void>();
}