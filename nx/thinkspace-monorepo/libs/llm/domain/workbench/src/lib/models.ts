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

export interface RelatedWorkbenchFile {
  path: string;
  uri: string;
  canonicalUri?: string;
  title: string;
  relation: RelatedWorkbenchRelation;
  tokens?: number;
  headings?: string[];
  sharedTopics?: string[];
  score: number;
}

export interface PipeWorkbenchRequest {
  uri: string;
  command?: string;
  sourceRoot?: string;
  path?: string;
  chatId?: string;
  recordTurn?: boolean;
}

export interface PipeWorkbenchResult {
  spaceId: string;
  sourceRoot: string;
  path: string;
  fsUri: string;
  sourceUri: string;
  sourceUrl: string;
  title: string;
  revisionId?: string;
  accessedAt: string;
  contentSha256: string;
  commitSha?: string;
  tokenCount: number;
  truncated?: boolean;
  outboundLinks: number;
  relatedLocal: RelatedWorkbenchFile[];
  turnEventId?: string;
}

export type RelatedWorkbenchRelation =
  | 'outbound_link'
  | 'backlink'
  | 'same_work'
  | 'shared_topic'
  | string;

export interface RelatedWorkbenchFile {
  path: string;
  uri: string;
  canonicalUri?: string;
  title: string;
  relation: RelatedWorkbenchRelation;
  tokens?: number;
  headings?: string[];
  sharedTopics?: string[];
  score: number;
}

export interface PipeWorkbenchRequest {
  uri: string;
  command?: string;
  sourceRoot?: string;
  path?: string;
  chatId?: string;
  recordTurn?: boolean;
}

export interface PipeWorkbenchResult {
  spaceId: string;
  sourceRoot: string;
  path: string;
  fsUri: string;
  sourceUri: string;
  sourceUrl: string;
  title: string;
  revisionId?: string;
  accessedAt: string;
  contentSha256: string;
  commitSha?: string;
  tokenCount: number;
  truncated?: boolean;
  outboundLinks: number;
  relatedLocal: RelatedWorkbenchFile[];
  turnEventId?: string;
}

export function parsePipeWorkbenchResult(raw: unknown): PipeWorkbenchResult {
  const obj = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const rawRelated = Array.isArray(obj['relatedLocal']) ? obj['relatedLocal'] : [];

  const relatedLocal: RelatedWorkbenchFile[] = rawRelated
    .filter((r): r is Record<string, unknown> => Boolean(r && typeof r === 'object'))
    .map((r) => ({
      path: typeof r['path'] === 'string' ? r['path'] : '',
      uri: typeof r['uri'] === 'string' ? r['uri'] : '',
      ...(typeof r['canonicalUri'] === 'string' && r['canonicalUri']
        ? { canonicalUri: r['canonicalUri'] }
        : {}),
      title: typeof r['title'] === 'string' ? r['title'] : '',
      relation: typeof r['relation'] === 'string' ? r['relation'] : 'outbound_link',
      ...(typeof r['tokens'] === 'number' ? { tokens: r['tokens'] } : {}),
      ...(Array.isArray(r['headings'])
        ? { headings: r['headings'].filter((h): h is string => typeof h === 'string') }
        : {}),
      ...(Array.isArray(r['sharedTopics'])
        ? {
            sharedTopics: r['sharedTopics'].filter(
              (t): t is string => typeof t === 'string'
            ),
          }
        : {}),
      score: typeof r['score'] === 'number' ? r['score'] : 0,
    }))
    .filter((r) => Boolean(r.path));

  return {
    spaceId: typeof obj['spaceId'] === 'string' ? obj['spaceId'] : '',
    sourceRoot: normalizeSourceRootId(
      typeof obj['sourceRoot'] === 'string' ? obj['sourceRoot'] : DEFAULT_SOURCE_ROOT_ID
    ),
    path: typeof obj['path'] === 'string' ? obj['path'] : '',
    fsUri: typeof obj['fsUri'] === 'string' ? obj['fsUri'] : '',
    sourceUri: typeof obj['sourceUri'] === 'string' ? obj['sourceUri'] : '',
    sourceUrl: typeof obj['sourceUrl'] === 'string' ? obj['sourceUrl'] : '',
    title: typeof obj['title'] === 'string' ? obj['title'] : '',
    ...(typeof obj['revisionId'] === 'string' && obj['revisionId']
      ? { revisionId: obj['revisionId'] }
      : {}),
    accessedAt: typeof obj['accessedAt'] === 'string' ? obj['accessedAt'] : '',
    contentSha256: typeof obj['contentSha256'] === 'string' ? obj['contentSha256'] : '',
    ...(typeof obj['commitSha'] === 'string' && obj['commitSha']
      ? { commitSha: obj['commitSha'] }
      : {}),
    tokenCount: typeof obj['tokenCount'] === 'number' ? obj['tokenCount'] : 0,
    ...(typeof obj['truncated'] === 'boolean' ? { truncated: obj['truncated'] } : {}),
    outboundLinks: typeof obj['outboundLinks'] === 'number' ? obj['outboundLinks'] : 0,
    relatedLocal,
    ...(typeof obj['turnEventId'] === 'string' && obj['turnEventId']
      ? { turnEventId: obj['turnEventId'] }
      : {}),
  };
}