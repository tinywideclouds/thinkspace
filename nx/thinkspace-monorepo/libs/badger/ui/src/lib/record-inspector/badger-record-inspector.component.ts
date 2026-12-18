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
  NodeInspectorShellComponent,
  NodeTopologyCardComponent,
} from '@org/core-ui-graph';
import {
  BadgerUiEdgeView,
  BadgerUiEntrySummary,
  formatBytesCompact,
} from '../badger-ui.models';

@Component({
  selector: 'badger-record-inspector',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [NodeInspectorShellComponent, NodeTopologyCardComponent],
  host: { class: 'block w-full h-full' },
  templateUrl: './badger-record-inspector.component.html',
})
export class BadgerRecordInspectorComponent {
  public readonly entry = input<BadgerUiEntrySummary | null>(null);
  public readonly inboundEdges = input<ReadonlyArray<BadgerUiEdgeView>>([]);
  public readonly isLoading = input<boolean>(false);

  public readonly closed = output<void>();
  public readonly expandNeighborsRequested = output<string>();
  public readonly seedGraphRequested = output<string>();
  public readonly edgeTargetClicked = output<string>();

  public readonly title = computed<string>(() => {
    const rec = this.entry();
    if (!rec) {
      return 'Loading record...';
    }
    const parts = rec.key.split(':');
    return parts[parts.length - 1] || rec.key;
  });

  public readonly metadataRows = computed<GraphMetadataEntry[]>(() => {
    const rec = this.entry();
    if (!rec) {
      return [];
    }
    const rows: GraphMetadataEntry[] = [
      { key: 'encoding', value: rec.encoding },
      { key: 'size', value: formatBytesCompact(rec.sizeBytes) },
      { key: 'version', value: String(rec.version) },
    ];
    if (rec.expiresAt) {
      rows.push({ key: 'expiresAt', value: String(rec.expiresAt) });
    }
    for (const [k, v] of Object.entries(rec.segments ?? {})) {
      rows.push({ key: `seg.${k}`, value: v });
    }
    return rows;
  });

  public readonly combinedEdges = computed<GraphEdgeLink[]>(() => {
    const rec = this.entry();
    if (!rec) {
      return [];
    }
    const links: GraphEdgeLink[] = [];
    for (const out of rec.extractedEdges ?? []) {
      links.push({
        key: out.label,
        target: out.targetKey,
        shortTarget: this.shortKey(out.targetKey),
        direction: 'outbound',
      });
    }
    for (const inc of this.inboundEdges()) {
      links.push({
        key: inc.label,
        target: inc.sourceKey,
        shortTarget: this.shortKey(inc.sourceKey),
        direction: 'inbound',
      });
    }
    return links;
  });

  private shortKey(key: string): string {
    const parts = key.split(':');
    if (parts.length <= 2) {
      return key;
    }
    const tail = parts[parts.length - 1];
    return `${parts[0]}:${parts[1]}:…:${tail.slice(0, 8)}`;
  }

  public onEdgeClicked(edge: GraphEdgeLink): void {
    this.edgeTargetClicked.emit(edge.target);
  }
}