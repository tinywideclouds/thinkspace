export type WorkbenchSidebarTab = 'files' | 'history' | 'open' | 'organize';

export type WorkbenchBatchStatus = 'accepted' | 'rejected' | 'in_flight' | 'archived';

/**
 * Optional human-readable metadata enriched from external orchestration logs
 * (keyed by normalized candidateId OR flowId) without coupling Workbench to Chat graphs.
 */
export interface WorkbenchProposalMetadata {
  title?: string;
  explanation?: string;
  flowId?: string;
}

export interface WorkbenchHistoryAlternative {
  candidateId: string;
  ref: string;
  label: string;
  explanation: string;
  commitSha?: string;
}

export interface WorkbenchHistoryEntry {
  candidateId: string;
  ref: string;
  status: WorkbenchBatchStatus;
  title: string;
  explanation: string;
  timestampLabel: string;
  commitSha?: string;
  flowId?: string;
  alternatives: WorkbenchHistoryAlternative[];
}

export interface WorkbenchOpenEntry {
  candidateId: string;
  ref: string;
  title: string;
  explanation: string;
  timestampLabel: string;
  flowId?: string;
  hasActiveReviewGate: boolean;
}

export interface WorkbenchBatchFileSelection {
  path: string;
  ref: string;
}

export interface WorkbenchOpenResolveEvent {
  entry: WorkbenchOpenEntry;
  accepted: boolean;
}