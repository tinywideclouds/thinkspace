import { ChangeBlock, FileChangeRecord } from './change-block.model';

export function diffTextToChangeBlocks(diffText: string): ChangeBlock[] {
  if (!diffText.trim()) {
    return [];
  }

  const lines = diffText.replace(/\r\n/g, '\n').split('\n');
  const blocks: ChangeBlock[] = [];

  let oldLine = 0;
  let newLine = 0;
  let pendingRemoved: string[] = [];
  let pendingAdded: string[] = [];
  let removeStart = 0;
  let addStart = 0;

  const flushPending = () => {
    if (pendingRemoved.length === 0 && pendingAdded.length === 0) {
      return;
    }

    const kind =
      pendingRemoved.length === 0
        ? 'added'
        : pendingAdded.length === 0
          ? 'removed'
          : 'replaced';

    blocks.push({
      kind,
      oldStart: pendingRemoved.length > 0 ? removeStart : Math.max(1, oldLine),
      oldCount: pendingRemoved.length,
      newStart: pendingAdded.length > 0 ? addStart : Math.max(1, newLine),
      newCount: pendingAdded.length,
      oldLines: pendingRemoved.length > 0 ? [...pendingRemoved] : undefined,
      newLines: pendingAdded.length > 0 ? [...pendingAdded] : undefined,
    });

    pendingRemoved = [];
    pendingAdded = [];
  };

  for (const line of lines) {
    const hunkMatch = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
    if (hunkMatch) {
      flushPending();
      oldLine = Number(hunkMatch[1]);
      newLine = Number(hunkMatch[2]);
      continue;
    }

    if (
      line.startsWith('diff --git ') ||
      line.startsWith('index ') ||
      line.startsWith('--- ') ||
      line.startsWith('+++ ') ||
      line.startsWith('\\')
    ) {
      continue;
    }

    if (line.startsWith('-')) {
      if (pendingRemoved.length === 0) {
        removeStart = oldLine;
      }
      pendingRemoved.push(line.slice(1));
      oldLine++;
    } else if (line.startsWith('+')) {
      if (pendingAdded.length === 0) {
        addStart = newLine;
      }
      pendingAdded.push(line.slice(1));
      newLine++;
    } else {
      flushPending();
      oldLine++;
      newLine++;
    }
  }

  flushPending();
  return blocks;
}

export function countBlockStats(blocks: ChangeBlock[]): { additions: number; deletions: number } {
  let additions = 0;
  let deletions = 0;
  for (const block of blocks) {
    if (block.kind === 'added') {
      additions += block.newCount;
    } else if (block.kind === 'removed') {
      deletions += block.oldCount;
    } else {
      additions += block.newCount;
      deletions += block.oldCount;
    }
  }
  return { additions, deletions };
}

export function createFileChangeRecord(params: {
  path: string;
  oldPath?: string;
  blocks: ChangeBlock[];
  candidateId?: string;
  agentId?: string;
  passed?: boolean;
  accepted?: boolean;
  traceSummary?: string;
}): FileChangeRecord {
  const { additions, deletions } = countBlockStats(params.blocks);
  let status: FileChangeRecord['status'] = 'modified';
  if (params.oldPath && params.oldPath !== params.path) {
    status = 'renamed';
  } else if (params.blocks.length > 0 && params.blocks.every((b) => b.kind === 'added')) {
    status = 'added';
  } else if (params.blocks.length > 0 && params.blocks.every((b) => b.kind === 'removed')) {
    status = 'deleted';
  }

  return {
    path: params.path,
    oldPath: params.oldPath,
    status,
    blocks: params.blocks,
    additions,
    deletions,
    candidateId: params.candidateId,
    agentId: params.agentId,
    passed: params.passed,
    accepted: params.accepted,
    traceSummary: params.traceSummary,
  };
}