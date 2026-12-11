import { ChangeBlock, ChangeKind, FileChangeRecord } from './change-block.model';

const REPO_HEADER_PREFIX = '=== Repository: ';
const REPO_HEADER_SUFFIX = ' ===';

function unquoteGitPath(raw: string): string {
  const trimmed = raw.trim();
  const tabIdx = trimmed.indexOf('\t');
  const withoutTimestamp = tabIdx !== -1 ? trimmed.slice(0, tabIdx).trim() : trimmed;
  if (
    withoutTimestamp.length >= 2 &&
    withoutTimestamp.startsWith('"') &&
    withoutTimestamp.endsWith('"')
  ) {
    return withoutTimestamp.slice(1, -1).replace(/\\"/g, '"').replace(/\\\\/g, '\\');
  }
  return withoutTimestamp;
}

function normalizeDiffPath(raw: string, repoPrefix = ''): string {
  let trimmed = unquoteGitPath(raw);
  if (!trimmed || trimmed === '/dev/null') {
    return '';
  }
  if (trimmed.startsWith('a/') || trimmed.startsWith('b/')) {
    trimmed = trimmed.slice(2);
  }
  const slash = trimmed.replace(/\\/g, '/').replace(/^\.\//, '').replace(/\/+/g, '/');
  if (!slash || slash === '.' || slash === '..' || slash.startsWith('../') || slash.startsWith('/')) {
    return '';
  }
  if (repoPrefix && slash !== repoPrefix && !slash.startsWith(`${repoPrefix}/`)) {
    return `${repoPrefix}/${slash}`;
  }
  return slash;
}

function parseRepoSectionHeader(line: string): {
  repoName: string;
  isHeader: boolean;
  hasDiff: boolean;
} {
  if (!line.startsWith(REPO_HEADER_PREFIX) || !line.endsWith(REPO_HEADER_SUFFIX)) {
    return { repoName: '', isHeader: false, hasDiff: false };
  }
  const inner = line
    .slice(REPO_HEADER_PREFIX.length, line.length - REPO_HEADER_SUFFIX.length)
    .trim();
  if (inner.endsWith('(no file diff)')) {
    const repoName = inner.slice(0, inner.length - '(no file diff)'.length).trim();
    return { repoName, isHeader: true, hasDiff: false };
  }
  return { repoName: inner, isHeader: true, hasDiff: true };
}

function parseDiffGitHeader(line: string): { oldRaw: string; newRaw: string } | null {
  if (!line.startsWith('diff --git ')) {
    return null;
  }
  const rest = line.slice('diff --git '.length).trim();

  // Quoted paths (when filenames contain spaces or non-ASCII escapes): diff --git "a/foo bar" "b/foo bar"
  const quotedMatch = /^"a\/((?:[^"\\]|\\.)+)"\s+"b\/((?:[^"\\]|\\.)+)"$/.exec(rest);
  if (quotedMatch) {
    return {
      oldRaw: quotedMatch[1].replace(/\\"/g, '"').replace(/\\\\/g, '\\'),
      newRaw: quotedMatch[2].replace(/\\"/g, '"').replace(/\\\\/g, '\\'),
    };
  }

  const splitIdx = rest.indexOf(' b/');
  if (splitIdx <= 0 || !rest.startsWith('a/')) {
    return null;
  }
  return {
    oldRaw: rest.slice(2, splitIdx),
    newRaw: rest.slice(splitIdx + 3),
  };
}

export function diffTextToChangeBlocks(diffText: string): ChangeBlock[] {
  if (!diffText.trim()) {
    return [];
  }

  const lines = diffText.replace(/\r\n/g, '\n').split('\n');
  const blocks: ChangeBlock[] = [];

  let oldLine = 0;
  let newLine = 0;
  let inHunk = false;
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

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const hunkMatch = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
    if (hunkMatch) {
      flushPending();
      oldLine = Number(hunkMatch[1]);
      newLine = Number(hunkMatch[2]);
      inHunk = true;
      continue;
    }

    if (
      line.startsWith('diff --git ') ||
      line.startsWith('index ') ||
      line.startsWith('new file mode ') ||
      line.startsWith('deleted file mode ') ||
      line.startsWith('similarity index ') ||
      line.startsWith('rename from ') ||
      line.startsWith('rename to ') ||
      line.startsWith(REPO_HEADER_PREFIX)
    ) {
      flushPending();
      inHunk = false;
      continue;
    }

    if (!inHunk && (line.startsWith('--- ') || line.startsWith('+++ '))) {
      continue;
    }

    if (inHunk && line.startsWith('--- ') && lines[i + 1]?.startsWith('+++ ')) {
      flushPending();
      inHunk = false;
      i++;
      continue;
    }

    if (!inHunk || line.startsWith('\\')) {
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
  status?: ChangeKind;
  blocks: ChangeBlock[];
  additions?: number;
  deletions?: number;
}): FileChangeRecord {
  const stats = countBlockStats(params.blocks);
  let status: ChangeKind = params.status ?? 'modified';
  if (!params.status) {
    if (params.oldPath && params.oldPath !== params.path) {
      status = 'renamed';
    } else if (params.blocks.length > 0 && params.blocks.every((b) => b.kind === 'added')) {
      status = 'added';
    } else if (params.blocks.length > 0 && params.blocks.every((b) => b.kind === 'removed')) {
      status = 'deleted';
    }
  }

  return {
    path: params.path,
    oldPath: status === 'renamed' ? params.oldPath : undefined,
    status,
    blocks: params.blocks,
    additions: params.additions ?? stats.additions,
    deletions: params.deletions ?? stats.deletions,
  };
}

/**
 * Splits a single-repo or multi-repo unified diff into per-file FileChangeRecords
 * with parsed ChangeBlocks, file statuses, and +/- line counts.
 */
export function parseUnifiedDiffFiles(diffText: string): FileChangeRecord[] {
  if (!diffText || !diffText.trim()) {
    return [];
  }

  const lines = diffText.replace(/\r\n/g, '\n').split('\n');
  const records: FileChangeRecord[] = [];
  let repoPrefix = '';

  interface DraftFileDiff {
    path: string;
    oldPath?: string;
    status?: ChangeKind;
    hunkLines: string[];
    inHunk: boolean;
  }

  let current: DraftFileDiff | null = null;

  const flush = () => {
    if (!current) {
      return;
    }
    const resolvedPath = current.path || current.oldPath || '';
    if (resolvedPath) {
      const blocks = diffTextToChangeBlocks(current.hunkLines.join('\n'));
      const status: ChangeKind =
        current.status ??
        (current.oldPath && current.oldPath !== resolvedPath ? 'renamed' : 'modified');
      records.push(
        createFileChangeRecord({
          path: resolvedPath,
          oldPath: current.oldPath,
          status,
          blocks,
        })
      );
    }
    current = null;
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    const repoHeader = parseRepoSectionHeader(line);
    if (repoHeader.isHeader) {
      flush();
      repoPrefix = repoHeader.hasDiff ? repoHeader.repoName : '';
      continue;
    }

    const gitHeader = parseDiffGitHeader(line);
    if (gitHeader) {
      flush();
      const oldPath = normalizeDiffPath(gitHeader.oldRaw, repoPrefix);
      const newPath = normalizeDiffPath(gitHeader.newRaw, repoPrefix);
      current = {
        path: newPath,
        oldPath: oldPath || undefined,
        status: oldPath && newPath && oldPath !== newPath ? 'renamed' : undefined,
        hunkLines: [],
        inHunk: false,
      };
      continue;
    }

    if (line.startsWith('new file mode ')) {
      if (current) {
        current.status = 'added';
      }
      continue;
    }

    if (line.startsWith('deleted file mode ')) {
      if (current) {
        current.status = 'deleted';
        if (!current.path && current.oldPath) {
          current.path = current.oldPath;
        }
      }
      continue;
    }

    if (line.startsWith('rename from ')) {
      if (!current) {
        current = { path: '', hunkLines: [], inHunk: false };
      }
      current.oldPath = normalizeDiffPath(line.slice('rename from '.length), repoPrefix) || undefined;
      current.status = 'renamed';
      continue;
    }

    if (line.startsWith('rename to ')) {
      if (!current) {
        current = { path: '', hunkLines: [], inHunk: false };
      }
      current.path = normalizeDiffPath(line.slice('rename to '.length), repoPrefix);
      current.status = 'renamed';
      continue;
    }

    const isFileHeaderPair = line.startsWith('--- ') && lines[i + 1]?.startsWith('+++ ');
    if (isFileHeaderPair && (!current || !current.inHunk || current.hunkLines.length > 0)) {
      if (current && current.hunkLines.length > 0) {
        flush();
      }
      const rawOld = unquoteGitPath(line.slice(4));
      const rawNew = unquoteGitPath(lines[i + 1].slice(4));
      const oldClean = normalizeDiffPath(rawOld, repoPrefix);
      const newClean = normalizeDiffPath(rawNew, repoPrefix);

      if (!current) {
        current = {
          path: newClean || oldClean,
          oldPath: oldClean || undefined,
          hunkLines: [],
          inHunk: false,
        };
      } else {
        if (newClean) {
          current.path = newClean;
        } else if (!current.path && oldClean) {
          current.path = oldClean;
        }
        if (oldClean && !current.oldPath) {
          current.oldPath = oldClean;
        }
      }

      if (rawOld === '/dev/null') {
        current.status = 'added';
      } else if (rawNew === '/dev/null') {
        current.status = 'deleted';
      } else if (current.oldPath && current.path && current.oldPath !== current.path) {
        current.status = 'renamed';
      } else if (!current.status) {
        current.status = 'modified';
      }

      i++;
      continue;
    }

    if (line.startsWith('@@ ')) {
      if (current) {
        current.inHunk = true;
        current.hunkLines.push(line);
      }
      continue;
    }

    if (current?.inHunk) {
      current.hunkLines.push(line);
    }
  }

  flush();
  return records;
}