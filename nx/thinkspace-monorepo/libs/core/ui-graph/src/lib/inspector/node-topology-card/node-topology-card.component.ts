import {
  ChangeDetectionStrategy,
  Component,
  computed,
  input,
  output,
} from '@angular/core';
import {
  GraphEdgeLink,
  GraphMetadataEntry,
} from '../graph-inspector.models';

@Component({
  selector: 'ui-node-topology-card',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { class: 'block' },
  template: `
    @if (hasAnyContent()) {
      <section
        class="bg-white border border-gray-200 rounded-lg p-3 shadow-sm flex flex-col gap-3 font-sans"
      >
        <h3 class="text-xs font-bold uppercase tracking-wider text-gray-600 m-0">
          {{ heading() }}
        </h3>

        @if (tags().length > 0) {
          <div>
            <div class="text-[11px] font-bold uppercase text-gray-500 mb-1">
              Tags
            </div>
            <div class="flex flex-wrap gap-1">
              @for (tag of tags(); track tag) {
                @if (interactiveTags()) {
                  <button
                    type="button"
                    (click)="tagClicked.emit(tag)"
                    class="px-2 py-0.5 rounded-full text-[10px] font-mono bg-blue-50 hover:bg-blue-100 text-blue-700 border border-blue-200 cursor-pointer transition-colors"
                  >
                    #{{ tag }}
                  </button>
                } @else {
                  <span
                    class="px-2 py-0.5 rounded-full text-[10px] font-mono bg-blue-50 text-blue-700 border border-blue-200"
                  >
                    #{{ tag }}
                  </span>
                }
              }
            </div>
          </div>
        }

        @if (metadata().length > 0) {
          <div>
            <div class="text-[11px] font-bold uppercase text-gray-500 mb-1">
              Metadata
            </div>
            <div class="flex flex-col gap-1 font-mono text-[11px] text-gray-700">
              @for (entry of metadata(); track entry.key) {
                <div
                  class="flex items-center justify-between gap-2 bg-gray-50 px-2 py-1 rounded border border-gray-100"
                >
                  <span class="text-gray-500">{{ entry.key }}</span>
                  <span
                    class="font-semibold text-gray-800 truncate"
                    [title]="entry.value"
                  >
                    {{ entry.value }}
                  </span>
                </div>
              }
            </div>
          </div>
        }

        @if (edges().length > 0) {
          <div>
            <div class="text-[11px] font-bold uppercase text-gray-500 mb-1">
              Edges
            </div>
            <div class="flex flex-col gap-1 font-mono text-[11px] text-gray-600">
              @for (edge of edges(); track edge.key + '::' + edge.target) {
                @let displayTarget = edge.shortTarget || edge.target.slice(0, 8);
                @let arrow = edge.direction === 'inbound' ? '←' : '→';
                @if (interactiveEdges()) {
                  <button
                    type="button"
                    (click)="edgeClicked.emit(edge)"
                    [title]="edge.target"
                    class="text-left px-2 py-1 rounded bg-gray-50 hover:bg-indigo-50 border border-gray-100 hover:border-indigo-200 text-gray-700 hover:text-indigo-800 cursor-pointer transition-colors flex items-center justify-between gap-2"
                  >
                    <span class="truncate">{{ edge.key }} {{ arrow }} {{ displayTarget }}</span>
                    <span class="text-[10px] text-indigo-600 shrink-0">↗</span>
                  </button>
                } @else {
                  <div [title]="edge.target">
                    {{ edge.key }} {{ arrow }} {{ displayTarget }}
                  </div>
                }
              }
            </div>
          </div>
        }
      </section>
    }
  `,
})
export class NodeTopologyCardComponent {
  public heading = input<string>('Topology & Metadata');
  public tags = input<ReadonlyArray<string>>([]);
  public metadata = input<ReadonlyArray<GraphMetadataEntry>>([]);
  public edges = input<ReadonlyArray<GraphEdgeLink>>([]);
  public interactiveEdges = input<boolean>(false);
  public interactiveTags = input<boolean>(false);

  public edgeClicked = output<GraphEdgeLink>();
  public tagClicked = output<string>();

  public hasAnyContent = computed<boolean>(
    () =>
      this.tags().length > 0 ||
      this.metadata().length > 0 ||
      this.edges().length > 0,
  );
}