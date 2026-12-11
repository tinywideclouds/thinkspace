import * as path from 'node:path';

const IGNORED_WORKBENCH_DIRS = new Set([
  '.git',
  '.nx',
  '.angular',
  '.vite',
  'chats',
  'node_modules',
  'dist',
  'coverage',
  'tmp',
  'out-tsc',
]);

const FROZEN_DEPENDENCY_FILENAMES = new Set([
  'package.json',
  'package-lock.json',
  'pnpm-lock.yaml',
  'pnpm-workspace.yaml',
  'yarn.lock',
  'bun.lock',
  'bun.lockb',
  '.npmrc',
  '.yarnrc.yml',
  'nx.json',
]);

export function sanitizeRelativePath(rawPath: string): string {
  const normalized = (rawPath || '').trim().replace(/\\/g, '/').replace(/^`+|`+$/g, '');
  const stripped = normalized.replace(/^\.\/+/, '').replace(/\/+$/, '');

  if (!stripped || stripped === '.') {
    throw new Error(`Invalid empty target file path "${rawPath}"`);
  }
  if (stripped.startsWith('/') || /^[a-zA-Z]:/.test(stripped)) {
    throw new Error(`Absolute file paths are not permitted: "${rawPath}"`);
  }

  const clean = path.posix.normalize(stripped);
  if (clean === '.' || clean === '..' || clean.startsWith('../')) {
    throw new Error(`Path traversal escaping workbench is forbidden: "${rawPath}"`);
  }

  const segments = clean.split('/');
  for (const seg of segments) {
    if (seg === '.git' || seg === 'node_modules') {
      throw new Error(`Modifying protected directory "${seg}" is forbidden: "${clean}"`);
    }
  }
  return clean;
}

export function validateIdentifierSegment(raw: string, label: string): string {
  const clean = (raw || '').trim();
  if (
    !clean ||
    clean === '.' ||
    clean === '..' ||
    clean.startsWith('.') ||
    clean.includes('/') ||
    clean.includes('\\')
  ) {
    throw new Error(`Invalid ${label} identifier "${raw}"`);
  }
  return clean;
}

export function isIgnoredWorkbenchPath(relSlashPath: string): boolean {
  const clean = relSlashPath.replace(/\\/g, '/').replace(/^\.\/+/, '');
  if (!clean || clean === '.') {
    return true;
  }
  const parts = clean.split('/');
  for (let i = 0; i < parts.length; i++) {
    const seg = parts[i];
    if (!seg || IGNORED_WORKBENCH_DIRS.has(seg)) {
      return true;
    }
    if (i < parts.length - 1 && seg.startsWith('.')) {
      return true;
    }
  }
  return false;
}

export function isFrozenDependencyFile(relSlashPath: string): boolean {
  const clean = relSlashPath.replace(/\\/g, '/').replace(/^\.\/+/, '');
  const base = path.posix.basename(clean).toLowerCase();
  if (FROZEN_DEPENDENCY_FILENAMES.has(base)) {
    return true;
  }
  if (/^eslint\.config\.[cm]?[jt]s$/i.test(base) || base === '.eslintrc.json') {
    return true;
  }
  return false;
}

export function assertAgentWritablePath(
  relPath: string,
  opts: {
    challengeMode?: boolean;
    challengeSuffix?: string;
    lockedChallengePaths?: readonly string[];
    allowDependencyWrites?: boolean;
  } = {},
): string {
  const clean = sanitizeRelativePath(relPath);

  if (!opts.allowDependencyWrites && isFrozenDependencyFile(clean)) {
    throw new Error(
      `Dependency and workspace build configuration file "${clean}" is locked against agent edits. Implement using existing installed packages, or ask the user to update dependencies manually.`,
    );
  }

  const suffix = (opts.challengeSuffix || '.adversarial.spec.ts').trim();
  const isChallengeFile = suffix.length > 0 && clean.endsWith(suffix);

  if (opts.challengeMode && !isChallengeFile) {
    throw new Error(
      `Adversarial challenger may ONLY write "*${suffix}" files (rejected write to "${clean}").`,
    );
  }

  if (!opts.challengeMode && opts.lockedChallengePaths && opts.lockedChallengePaths.length > 0) {
    const lockedSet = new Set(
      opts.lockedChallengePaths.map((p) => p.trim().replace(/\\/g, '/').replace(/^\.\/+/, '')),
    );
    if (lockedSet.has(clean) || isChallengeFile) {
      throw new Error(
        `Repair worker is not permitted to modify locked adversarial test file "${clean}". Fix the implementation or standard unit tests instead.`,
      );
    }
  }

  return clean;
}