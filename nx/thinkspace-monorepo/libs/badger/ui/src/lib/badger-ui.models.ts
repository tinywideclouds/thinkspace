import {
  DagEdge,
  EdgeOrientation,
  GraphNodeAccent,
  PositionedDagNode,
  RectBounds,
} from '@org/core-ui-graph';

export const BADGER_NODE_WIDTH = 276;
export const BADGER_NODE_HEIGHT = 118;

export interface BadgerUiStoreOption {
  name: string;
  delimiter: string;
}

export interface BadgerUiBreadcrumb {
  label: string;
  prefix: string;
}

export interface BadgerUiBucket {
  prefix: string;
  segment: string;
  label?: string;
  keyCount: number;
  hasChildren: boolean;
  namespace?: string;
  isIndex?: boolean;
}

export interface BadgerUiEdgeView {
  id: string;
  sourceKey: string;
  targetKey: string;
  label: string;
  dashed?: boolean;
}

export interface BadgerUiEntrySummary {
  key: string;
  namespace?: string;
  segments?: Record<string, string>;
  sizeBytes: number;
  version: number;
  expiresAt?: number;
  userMeta?: number;
  encoding: string;
  truncated?: boolean;
  valuePreview?: string;
  extractedEdges?: BadgerUiEdgeView[];
}

export interface BadgerUiGraphNode {
  id: string;
  key: string;
  namespace?: string;
  kind: string;
  title: string;
  subtitle?: string;
  accent?: string;
  isIndex?: boolean;
  sizeBytes: number;
  tags?: string[];
  metadata?: Record<string, string>;
}

export interface BadgerUiGraphSnapshot {
  store: string;
  prefix?: string;
  seedKey?: string;
  truncated?: boolean;
  nodes: BadgerUiGraphNode[];
  edges: BadgerUiEdgeView[];
}

export interface BadgerGraphLayoutResult {
  nodes: PositionedDagNode<BadgerUiGraphNode>[];
  edges: DagEdge[];
  bounds: RectBounds | null;
  orientation: EdgeOrientation;
}

const VALID_ACCENTS = new Set<GraphNodeAccent>([
  'slate',
  'indigo',
  'sky',
  'cyan',
  'amber',
  'emerald',
  'violet',
  'purple',
  'rose',
]);

export function resolveBadgerNodeAccent(
  rawAccent?: string,
  isIndex?: boolean,
): GraphNodeAccent {
  if (rawAccent && VALID_ACCENTS.has(rawAccent as GraphNodeAccent)) {
    return rawAccent as GraphNodeAccent;
  }
  return isIndex ? 'cyan' : 'slate';
}

export function formatBytesCompact(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) {
    return '0 B';
  }
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  if (bytes < 1024 * 1024) {
    return `${(bytes / 1024).toFixed(1)} KB`;
  }
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}