import {
  ChangeKind,
  FileChangeRecord,
  createFileChangeRecord,
  parseUnifiedDiffFiles,
} from '@org/core-file-utils';

export const DEFAULT_SOURCE_ROOT_ID = 'main';

export function normalizeSourceRootId(raw?: string | null): string {
  const trimmed = (raw || '').trim();
  return trimmed || DEFAULT_SOURCE_ROOT_ID;
}

export type WorkbenchRuntimeKind = 'local' | 'container';

export interface SourceRoot {
  id: string;
  name: string;
  runtime?: WorkbenchRuntimeKind;
  repoUrl?: string;
  defaultBranch?: string;
  thinkStates: string[];
}

export interface CreateSourceRootInput {
  id: string;
  name?: string;
  runtime?: WorkbenchRuntimeKind;
  repoUrl?: string;
  defaultBranch?: string;
  thinkStates?: string[];
}

export interface UpdateSourceRootInput {
  name?: string;
  runtime?: WorkbenchRuntimeKind;
  defaultBranch?: string;
  thinkStates?: string[];
  replaceThinkStates?: boolean;
}

export type FileChangeStatus = 'added' | 'modified' | 'deleted' | 'renamed';

export type WorkbenchProposalStatus =
  | 'accepted'
  | 'rejected'
  | 'in_flight'
  | 'archived';

export interface FileChangeSummary {
  path: string;
  oldPath?: string;
  status: FileChangeStatus;
  additions: number;
  deletions: number;
}

export interface WorkbenchEntry {
  path: string;
  name: string;
  isDir: boolean;
  sizeBytes?: number;
  ref?: string;
  sourceRoot?: string;
}

export interface WorkbenchProposal {
  candidateId: string;
  status: WorkbenchProposalStatus;
  commitSha: string;
  message: string;
}

export interface WorkbenchStatus {
  sourceRoot?: string;
  baseBranch: string;
  currentRef: string;
  isPreview: boolean;
  previewCandidateId: string;
  branches: string[];
  activeCandidates: string[];
  proposals?: WorkbenchProposal[];
  heads?: Record<string, string>;
}

export interface WorkbenchFilePreview {
  sourceRoot?: string;
  path: string;
  ref: string;
  content: string;
  sizeBytes: number;
  truncated: boolean;
  isBinary: boolean;
  language: string;
}

export interface CandidateDiffResult {
  sourceRoot?: string;
  candidateId: string;
  baseBranch: string;
  diff: string;
  files: FileChangeSummary[];
}

export type CandidateDiffLookup = (
  candidateIdOrRef: string,
  baseBranch?: string
) => FileChangeRecord[] | null;

/**
 * Combines file change summary pointers with parsed unified diff ChangeBlocks.
 */
export function hydrateCandidateDiffRecords(resp: CandidateDiffResult): FileChangeRecord[] {
  const parsedFromDiff = parseUnifiedDiffFiles(resp.diff || '');
  const byPath = new Map<string, FileChangeRecord>(
    parsedFromDiff.map((record) => [record.path, record])
  );

  if (resp.files && resp.files.length > 0) {
    return resp.files.map((fileItem) => {
      const fallback = byPath.get(fileItem.path);
      return createFileChangeRecord({
        path: fileItem.path,
        oldPath: fileItem.oldPath || fallback?.oldPath,
        status: (fileItem.status as ChangeKind) || fallback?.status || 'modified',
        blocks: fallback?.blocks ?? [],
        additions: fileItem.additions ?? fallback?.additions,
        deletions: fileItem.deletions ?? fallback?.deletions,
      });
    });
  }

  return parsedFromDiff;
}