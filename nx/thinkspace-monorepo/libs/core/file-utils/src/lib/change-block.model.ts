export type ChangeKind = 'added' | 'removed' | 'replaced' | 'modified' | 'deleted' | 'renamed';

export interface ChangeBlock {
  kind: 'added' | 'removed' | 'replaced';
  /** 1-based starting line in the old/baseline file */
  oldStart: number;
  /** Number of lines in the old/baseline file */
  oldCount: number;
  /** 1-based starting line in the new/target file */
  newStart: number;
  /** Number of lines in the new/target file */
  newCount: number;
  oldLines?: string[];
  newLines?: string[];
}

export interface LineHighlightRange {
  startLine: number; // 1-based
  endLine: number;   // inclusive 1-based
  kind: 'added' | 'removed' | 'replaced';
  candidateId?: string;
  agentId?: string;
  accepted?: boolean;
}

export interface FileChangeRecord {
  path: string;
  oldPath?: string;
  status: ChangeKind;
  blocks: ChangeBlock[];
  additions: number;
  deletions: number;
  candidateId?: string;
  agentId?: string;
  passed?: boolean;
  accepted?: boolean;
  traceSummary?: string;
}