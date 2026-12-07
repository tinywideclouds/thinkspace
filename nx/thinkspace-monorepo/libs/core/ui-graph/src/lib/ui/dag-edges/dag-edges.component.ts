import { Component, input } from '@angular/core';
import { CommonModule } from '@angular/common';
import { DagEdge } from '../../math/dag-layout';

@Component({
  selector: 'ui-dag-edges',
  standalone: true,
  imports: [CommonModule],
  host: {
    class:
      'absolute top-0 left-0 w-full h-full overflow-visible pointer-events-none z-0',
  },
  template: `
    <svg class="w-full h-full overflow-visible">
      @for (edge of edges(); track edge.id) {
        @let isDashed = edge.dashed ?? dashed();
        <path
          [attr.d]="edge.pathData"
          fill="none"
          [attr.stroke]="isDashed ? dashedEdgeStroke() : edgeStroke()"
          [attr.stroke-width]="edgeStrokeWidth()"
          [attr.stroke-dasharray]="isDashed ? '6 4' : null"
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
