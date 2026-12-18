export type BadgerGraphOrientation = 'TB' | 'LR';

export type BadgerValueEncoding =
  | 'auto'
  | 'json'
  | 'key_only'
  | 'text'
  | 'binary';

export type BadgerEdgeSourceKind =
  | 'json_map'
  | 'json_string_slice'
  | 'json_field'
  | 'trailing_key_segment';

export interface BadgerEdgeRule {
  name: string;
  sourceKind: BadgerEdgeSourceKind;
  jsonField?: string;
  targetPrefixes?: string[];
  scopeSegments?: number;
  dashed?: boolean;
}

export interface BadgerSequenceEdgeRule {
  label?: string;
  groupSegments: number;
  targetSegment?: number;
  targetPrefixes: string[];
  scopeSegments?: number;
  onlyIfUnlinked?: boolean;
  dashed?: boolean;
}

export interface BadgerNamespaceSpec {
  prefix: string;
  label: string;
  description?: string;
  delimiter?: string;
  segments?: string[];
  valueEncoding?: BadgerValueEncoding;
  isIndex?: boolean;
  includeInGraph?: boolean;
  priority?: number;
  titleField?: string;
  subtitleField?: string;
  kindField?: string;
  tagsField?: string;
  accent?: string;
  edges?: BadgerEdgeRule[];
  sequenceEdge?: BadgerSequenceEdgeRule;
}

export interface BadgerStoreSummary {
  name: string;
  delimiter: string;
  namespaces: BadgerNamespaceSpec[];
}

export interface BadgerStoresResponse {
  stores: BadgerStoreSummary[];
}

export interface BadgerPrefixBucket {
  prefix: string;
  segment: string;
  label?: string;
  keyCount: number;
  hasChildren: boolean;
  namespace?: string;
  isIndex?: boolean;
}

export interface BadgerTreeResult {
  store: string;
  prefix: string;
  delimiter: string;
  totalKeys: number;
  truncated?: boolean;
  buckets: BadgerPrefixBucket[];
}

export interface BadgerEdgeRef {
  id: string;
  sourceKey: string;
  targetKey: string;
  label: string;
  dashed?: boolean;
}

export interface BadgerEntryRecord {
  key: string;
  namespace?: string;
  segments?: Record<string, string>;
  sizeBytes: number;
  version: number;
  expiresAt?: number;
  userMeta?: number;
  encoding: 'empty' | 'deferred' | 'json' | 'text' | 'hex' | string;
  truncated?: boolean;
  valuePreview?: string;
  jsonValue?: unknown;
  extractedEdges?: BadgerEdgeRef[];
}

export interface BadgerEntriesPage {
  store: string;
  prefix: string;
  entries: BadgerEntryRecord[];
  nextCursor?: string;
  hasMore: boolean;
}

export interface BadgerGraphNode {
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

export interface BadgerGraphSnapshot {
  store: string;
  prefix?: string;
  seedKey?: string;
  truncated?: boolean;
  nodes: BadgerGraphNode[];
  edges: BadgerEdgeRef[];
}

export interface BadgerGraphQuery {
  store: string;
  prefix?: string;
  filter?: string;
  seed?: string;
  hops?: number;
  limit?: number;
  includeIndexes?: boolean;
}

export interface BadgerBreadcrumbSegment {
  label: string;
  prefix: string;
}