import { ChangeDetectionStrategy, Component, input } from '@angular/core';
import { DagEdge } from '../../math/dag-layout';

@Component({
  selector: 'ui-dag-edges',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: {
    class:
      'absolute top-0 left-0 w-full h-full overflow-visible pointer-events-none z-0',
  },
  template: `
    <svg class="w-full h-full overflow-visible">
      @for (edge of edges(); track edge.id) {
        @let isDashed = edge.dashed ?? dashed();
        @let strokeColor = edge.stroke || (isDashed ? dashedEdgeStroke() : edgeStroke());
        @let strokeW = edge.strokeWidth ?? edgeStrokeWidth();
        <path
          [attr.d]="edge.pathData"
          fill="none"
          [attr.stroke]="strokeColor"
          [attr.stroke-width]="strokeW"
          [attr.stroke-dasharray]="isDashed ? '6 4' : null"
          class="transition-colors duration-300"
        />
      }
    </svg>
  `,
})
export class DagEdgesComponent {
  public edges = input.required<DagEdge[]>();
  public dashed = input<boolean>(false);
  public edgeStroke = input<string>('#cbd5e1');
  public dashedEdgeStroke = input<string>('#94a3b8');
  public edgeStrokeWidth = input<number>(2);
}