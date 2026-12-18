import type { InputSignal, OutputEmitterRef } from '@angular/core';

/**
 * Base Signal contract implemented by any typed node-detail sub-panel inside a graph inspector.
 */
export interface InspectorNodePanel<TItem> {
  readonly item: InputSignal<TItem>;
}

/**
 * Contract for collapsible graph sidebar scope panels (Overview, Progress Monitor, Package, Prefix).
 */
export interface CollapsibleScopePanel {
  readonly collapsed: InputSignal<boolean>;
  readonly collapseToggled: OutputEmitterRef<void>;
}

export interface GraphMetadataEntry {
  key: string;
  value: string;
}

export interface GraphEdgeLink {
  key: string;
  target: string;
  shortTarget?: string;
  direction?: 'outbound' | 'inbound';
}