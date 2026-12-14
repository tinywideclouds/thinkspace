import { FileChangeRecord } from '@org/core-file-utils';
import { WorkbenchEntry } from '@org/llm-domain-workbench';

export interface WorkbenchTreeRow {
  path: string;
  name: string;
  isDir: boolean;
  depth: number;
  expanded: boolean;
  pinned?: boolean;
  sizeBytes?: number;
  changeStatus?: string;
  additions?: number;
  deletions?: number;
}

interface MutableTreeNode {
  path: string;
  name: string;
  isDir: boolean;
  sizeBytes?: number;
  children: Map<string, MutableTreeNode>;
}

const IGNORED_SEGMENTS = new Set([
  '.git',
  '.thinkspace',
  'chats',
  'node_modules',
  'vendor',
  '.DS_Store',
]);

export function isIgnoredWorkbenchPath(rawPath: string): boolean {
  const clean = rawPath.trim().replace(/^\/+|\/+$/g, '');
  if (!clean) return true;
  for (const seg of clean.split('/')) {
    if (!seg || seg === '.' || seg === '..' || IGNORED_SEGMENTS.has(seg)) {
      return true;
    }
  }
  return false;
}

export function buildWorkbenchTreeRows(params: {
  entries: ReadonlyArray<WorkbenchEntry>;
  collapsedDirs: ReadonlySet<string>;
  pinnedPaths?: ReadonlySet<string>;
  filterQuery?: string;
  changesByPath?: ReadonlyMap<string, FileChangeRecord>;
  changedOnly?: boolean;
}): WorkbenchTreeRow[] {
  const query = (params.filterQuery || '').trim().toLowerCase();
  const changesByPath = params.changesByPath;
  const pinnedPaths = params.pinnedPaths;
  const changedOnly = Boolean(params.changedOnly && changesByPath && changesByPath.size > 0);

  const root: MutableTreeNode = {
    path: '',
    name: '',
    isDir: true,
    children: new Map(),
  };

  const insertPath = (rawPath: string, isDir: boolean, sizeBytes?: number): void => {
    const clean = rawPath
      .trim()
      .replace(/\\/g, '/')
      .replace(/^\.\//, '')
      .replace(/^\/+|\/+$/g, '');
    if (!clean || isIgnoredWorkbenchPath(clean)) return;

    if (!isDir) {
      if (query && !clean.toLowerCase().includes(query)) {
        return;
      }
      if (changedOnly && !changesByPath?.has(clean)) {
        return;
      }
    } else if (query || changedOnly) {
      return;
    }

    const segments = clean.split('/').filter(Boolean);
    let current = root;
    let runningPath = '';

    for (let i = 0; i < segments.length; i++) {
      const seg = segments[i];
      runningPath = runningPath ? `${runningPath}/${seg}` : seg;
      const isLeaf = i === segments.length - 1;
      const segIsDir = isLeaf ? isDir : true;

      let child = current.children.get(seg);
      if (!child) {
        child = {
          path: runningPath,
          name: seg,
          isDir: segIsDir,
          ...(isLeaf && !segIsDir && sizeBytes !== undefined ? { sizeBytes } : {}),
          children: new Map(),
        };
        current.children.set(seg, child);
      } else if (segIsDir) {
        child.isDir = true;
      }
      current = child;
    }
  };

  for (const entry of params.entries) {
    insertPath(entry.path, entry.isDir, entry.sizeBytes);
  }

  if (changesByPath) {
    for (const [chgPath] of changesByPath.entries()) {
      insertPath(chgPath, false);
    }
  }

  const rows: WorkbenchTreeRow[] = [];
  const forceExpandAll = Boolean(query || changedOnly);

  const walk = (node: MutableTreeNode, depth: number): void => {
    const sorted = Array.from(node.children.values()).sort((a, b) => {
      if (a.isDir !== b.isDir) {
        return a.isDir ? -1 : 1;
      }
      return a.name.localeCompare(b.name);
    });

    for (const child of sorted) {
      const expanded = child.isDir
        ? forceExpandAll || !params.collapsedDirs.has(child.path)
        : false;
      const change = !child.isDir ? changesByPath?.get(child.path) : undefined;
      const isPinned = !child.isDir && Boolean(pinnedPaths?.has(child.path));

      rows.push({
        path: child.path,
        name: child.name,
        isDir: child.isDir,
        depth,
        expanded,
        pinned: isPinned,
        sizeBytes: child.sizeBytes,
        ...(change
          ? {
              changeStatus: change.status,
              additions: change.additions,
              deletions: change.deletions,
            }
          : {}),
      });

      if (child.isDir && expanded) {
        walk(child, depth + 1);
      }
    }
  };

  walk(root, 0);
  return rows;
}