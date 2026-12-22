import { execFile } from 'node:child_process';
import * as fs from 'node:fs/promises';
import * as path from 'node:path';
import {
  CommandExecutionResult,
  FileMutationRecord,
  PluginFileWorkspace,
  WorkbenchFileSnapshot,
  WorkbenchTreeEntry,
} from './types';
import {
  isIgnoredWorkbenchPath,
  sanitizeRelativePath,
  validateIdentifierSegment,
} from './path-guards';

async function createDirectoryLink(targetDir: string, linkPath: string): Promise<void> {
  try {
    await fs.symlink(targetDir, linkPath, 'dir');
  } catch (err) {
    const code = (err as NodeJS.ErrnoException)?.code;
    if (code === 'EPERM' && process.platform === 'win32') {
      // Unprivileged Windows accounts allow directory junctions without Developer Mode
      await fs.symlink(targetDir, linkPath, 'junction');
      return;
    }
    throw err;
  }
}

export class DiskFileWorkspace implements PluginFileWorkspace {
  constructor(public readonly rootDir: string) {}

  private resolveSafe(relPath: string): string {
    const clean = sanitizeRelativePath(relPath);
    const resolved = path.resolve(this.rootDir, clean);
    const rootResolved = path.resolve(this.rootDir);
    if (resolved !== rootResolved && !resolved.startsWith(rootResolved + path.sep)) {
      throw new Error(`Path "${relPath}" escapes workbench root`);
    }
    return resolved;
  }

  async readFile(relPath: string): Promise<Uint8Array> {
    const full = this.resolveSafe(relPath);
    const buf = await fs.readFile(full);
    return new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength);
  }

  async readTextFile(relPath: string): Promise<string> {
    const bytes = await this.readFile(relPath);
    return Buffer.from(bytes).toString('utf8');
  }

  async writeFile(relPath: string, content: Uint8Array | string): Promise<void> {
    const full = this.resolveSafe(relPath);
    await fs.mkdir(path.dirname(full), { recursive: true });
    await fs.writeFile(full, content);
  }

  async removeFile(relPath: string): Promise<void> {
    const full = this.resolveSafe(relPath);
    await fs.rm(full, { force: true });
  }

  async mkdirAll(relDir: string): Promise<void> {
    const trimmed = (relDir || '').trim();
    if (!trimmed || trimmed === '.') {
      await fs.mkdir(this.rootDir, { recursive: true });
      return;
    }
    const full = this.resolveSafe(trimmed);
    await fs.mkdir(full, { recursive: true });
  }

  async exists(relPath: string): Promise<boolean> {
    try {
      const full = this.resolveSafe(relPath);
      await fs.access(full);
      return true;
    } catch {
      return false;
    }
  }

  async listTree(): Promise<WorkbenchTreeEntry[]> {
    const entries: WorkbenchTreeEntry[] = [];
    const walk = async (currentAbs: string, relPrefix: string): Promise<void> => {
      let dirEntries;
      try {
        dirEntries = await fs.readdir(currentAbs, { withFileTypes: true });
      } catch {
        return;
      }

      for (const d of dirEntries) {
        const relSlash = relPrefix ? `${relPrefix}/${d.name}` : d.name;
        if (isIgnoredWorkbenchPath(relSlash)) {
          continue;
        }
        if (d.isSymbolicLink()) {
          continue;
        }
        const childAbs = path.join(currentAbs, d.name);
        if (d.isDirectory()) {
          entries.push({ path: relSlash, name: d.name, isDir: true, sizeBytes: 0 });
          await walk(childAbs, relSlash);
        } else if (d.isFile()) {
          const st = await fs.stat(childAbs);
          entries.push({ path: relSlash, name: d.name, isDir: false, sizeBytes: st.size });
        }
      }
    };

    await walk(this.rootDir, '');
    entries.sort((a, b) => a.path.localeCompare(b.path));
    return entries;
  }
}

export class OverlayFileWorkspace implements PluginFileWorkspace {
  private readonly seeds = new Map<string, Uint8Array>();
  private readonly staged = new Map<string, Uint8Array>();
  private readonly deleted = new Set<string>();
  private readonly mutations = new Map<string, FileMutationRecord>();
  private readonly createdDirs: string[] = [];

  constructor(
    private readonly backing: PluginFileWorkspace | null,
    seedFiles: readonly WorkbenchFileSnapshot[] = [],
    private readonly presetTree: readonly WorkbenchTreeEntry[] = [],
  ) {
    for (const snap of seedFiles) {
      if (!snap.path) continue;
      try {
        const clean = sanitizeRelativePath(snap.path);
        this.seeds.set(clean, new Uint8Array(snap.content));
      } catch {
        // Ignore malformed snapshot paths
      }
    }
  }

  get rootDir(): string | null {
    return this.backing?.rootDir ?? null;
  }

  async readFile(relPath: string): Promise<Uint8Array> {
    const clean = sanitizeRelativePath(relPath);
    if (this.deleted.has(clean)) {
      const err = new Error(`ENOENT: ${clean}`) as NodeJS.ErrnoException;
      err.code = 'ENOENT';
      throw err;
    }
    const stagedVal = this.staged.get(clean);
    if (stagedVal !== undefined) {
      return new Uint8Array(stagedVal);
    }
    const seedVal = this.seeds.get(clean);
    if (seedVal !== undefined) {
      return new Uint8Array(seedVal);
    }
    if (this.backing) {
      return this.backing.readFile(clean);
    }
    const err = new Error(`ENOENT: ${clean}`) as NodeJS.ErrnoException;
    err.code = 'ENOENT';
    throw err;
  }

  async readTextFile(relPath: string): Promise<string> {
    const bytes = await this.readFile(relPath);
    return Buffer.from(bytes).toString('utf8');
  }

  async writeFile(relPath: string, content: Uint8Array | string): Promise<void> {
    const clean = sanitizeRelativePath(relPath);
    const bytes =
      typeof content === 'string'
        ? new Uint8Array(Buffer.from(content, 'utf8'))
        : new Uint8Array(content);
    this.deleted.delete(clean);
    this.staged.set(clean, bytes);
    this.mutations.set(clean, { path: clean, content: bytes, deleted: false });
  }

  async removeFile(relPath: string): Promise<void> {
    const clean = sanitizeRelativePath(relPath);
    this.staged.delete(clean);
    this.deleted.add(clean);
    this.mutations.set(clean, { path: clean, deleted: true });
  }

  async mkdirAll(relDir: string): Promise<void> {
    const trimmed = (relDir || '').trim();
    if (!trimmed || trimmed === '.') {
      return;
    }
    const clean = sanitizeRelativePath(trimmed);
    if (!this.createdDirs.includes(clean)) {
      this.createdDirs.push(clean);
    }
  }

  async exists(relPath: string): Promise<boolean> {
    try {
      await this.readFile(relPath);
      return true;
    } catch {
      return false;
    }
  }

  async listTree(): Promise<WorkbenchTreeEntry[]> {
    if (this.backing) {
      return this.backing.listTree();
    }
    if (this.presetTree.length > 0) {
      return [...this.presetTree].filter((e) => !isIgnoredWorkbenchPath(e.path));
    }
    const map = new Map<string, WorkbenchTreeEntry>();
    const addPath = (p: string, size: number) => {
      if (isIgnoredWorkbenchPath(p) || this.deleted.has(p)) return;
      const parts = p.split('/');
      for (let i = 1; i < parts.length; i++) {
        const dir = parts.slice(0, i).join('/');
        if (!map.has(dir)) {
          map.set(dir, { path: dir, name: parts[i - 1], isDir: true, sizeBytes: 0 });
        }
      }
      map.set(p, {
        path: p,
        name: parts[parts.length - 1],
        isDir: false,
        sizeBytes: size,
      });
    };

    for (const [p, b] of this.seeds) addPath(p, b.byteLength);
    for (const [p, b] of this.staged) addPath(p, b.byteLength);
    return [...map.values()].sort((a, b) => a.path.localeCompare(b.path));
  }

  getCreatedDirs(): string[] {
    return [...this.createdDirs];
  }

  getMutations(): FileMutationRecord[] {
    return [...this.mutations.values()].sort((a, b) => a.path.localeCompare(b.path));
  }

  async flushToBacking(): Promise<boolean> {
    if (!this.backing) {
      return false;
    }
    for (const dir of this.createdDirs) {
      await this.backing.mkdirAll(dir);
    }
    for (const mut of this.getMutations()) {
      if (mut.deleted) {
        await this.backing.removeFile(mut.path);
      } else {
        await this.backing.writeFile(mut.path, mut.content ?? new Uint8Array());
      }
    }
    return true;
  }
}

async function ensureGitExcludeEntry(repoDir: string, pattern: string): Promise<void> {
  const gitDirStat = await fs.stat(path.join(repoDir, '.git')).catch(() => null);
  if (!gitDirStat || !gitDirStat.isDirectory()) {
    return;
  }
  const excludePath = path.join(repoDir, '.git', 'info', 'exclude');
  await fs.mkdir(path.dirname(excludePath), { recursive: true });
  const existing = await fs.readFile(excludePath, 'utf8').catch(() => '');
  const lines = existing.split(/\r?\n/).map((l) => l.trim());
  if (!lines.includes(pattern)) {
    const prefix = existing && !existing.endsWith('\n') ? '\n' : '';
    await fs.writeFile(excludePath, `${existing}${prefix}${pattern}\n`, 'utf8');
  }
}

export async function linkFrozenNodeModulesIntoSandbox(
  spaceRootDir: string,
  sandboxRootDir: string,
): Promise<string[]> {
  const linked: string[] = [];

  const linkAtRelativeRoot = async (relSubDir: string): Promise<void> => {
    const srcModules =
      relSubDir === '.'
        ? path.join(spaceRootDir, 'node_modules')
        : path.join(spaceRootDir, relSubDir, 'node_modules');
    const dstRepoDir =
      relSubDir === '.' ? sandboxRootDir : path.join(sandboxRootDir, relSubDir);
    const dstModules = path.join(dstRepoDir, 'node_modules');

    const srcStat = await fs.stat(srcModules).catch(() => null);
    if (!srcStat || !srcStat.isDirectory()) {
      return;
    }
    const dstRepoStat = await fs.stat(dstRepoDir).catch(() => null);
    if (!dstRepoStat || !dstRepoStat.isDirectory()) {
      return;
    }

    const dstExisting = await fs.lstat(dstModules).catch(() => null);
    if (dstExisting) {
      return;
    }

    await createDirectoryLink(srcModules, dstModules);
    await ensureGitExcludeEntry(dstRepoDir, '/node_modules');
    linked.push(relSubDir === '.' ? 'node_modules' : `${relSubDir}/node_modules`);
  };

  await linkAtRelativeRoot('.');

  const topEntries = await fs.readdir(spaceRootDir, { withFileTypes: true }).catch(() => []);
  for (const entry of topEntries) {
    if (!entry.isDirectory() || entry.name.startsWith('.') || entry.name === 'node_modules') {
      continue;
    }
    await linkAtRelativeRoot(entry.name);
  }

  return linked;
}

export class SharedVolumeResolver {
  constructor(public readonly volumeRoot: string) {}

  resolveSpaceDir(spaceId: string): string {
    const cleanSpace = validateIdentifierSegment(spaceId, 'space_id');
    return path.join(this.volumeRoot, cleanSpace);
  }

  async resolveSpaceWorkspace(spaceId: string): Promise<DiskFileWorkspace | null> {
    if (!spaceId?.trim()) {
      return null;
    }
    const dir = this.resolveSpaceDir(spaceId);
    await fs.mkdir(dir, { recursive: true });
    return new DiskFileWorkspace(dir);
  }

  async resolveSandboxDir(spaceId: string, sandboxId: string): Promise<string | null> {
    if (!spaceId?.trim() || !sandboxId?.trim()) {
      return null;
    }
    const cleanSpace = validateIdentifierSegment(spaceId, 'space_id');
    const cleanSandbox = validateIdentifierSegment(sandboxId, 'sandbox_id');

    const directCandidate = path.join(this.volumeRoot, '.sandboxes', cleanSpace, cleanSandbox);
    const directStat = await fs.stat(directCandidate).catch(() => null);
    if (directStat?.isDirectory()) {
      return directCandidate;
    }

    const spaceSandboxesDir = path.join(this.volumeRoot, '.sandboxes', cleanSpace);
    const repoEntries = await fs
      .readdir(spaceSandboxesDir, { withFileTypes: true })
      .catch(() => []);

    const matchedRepos: Array<{ name: string; sandboxPath: string }> = [];
    for (const entry of repoEntries) {
      if (!entry.isDirectory() || entry.name.startsWith('.')) continue;
      const subCand = path.join(spaceSandboxesDir, entry.name, cleanSandbox);
      const st = await fs.stat(subCand).catch(() => null);
      if (st?.isDirectory()) {
        matchedRepos.push({ name: entry.name, sandboxPath: subCand });
      }
    }

    const rootGitStat = await fs
      .stat(path.join(this.resolveSpaceDir(cleanSpace), '.git'))
      .catch(() => null);

    if (matchedRepos.length > 0 && (matchedRepos.length > 1 || !rootGitStat)) {
      const compositeViewDir = path.join(spaceSandboxesDir, `.composite-${cleanSandbox}`);
      await fs.mkdir(compositeViewDir, { recursive: true });
      for (const m of matchedRepos) {
        const linkPath = path.join(compositeViewDir, m.name);
        if (!(await fs.lstat(linkPath).catch(() => null))) {
          await createDirectoryLink(m.sandboxPath, linkPath);
        }
      }
      return compositeViewDir;
    }

    return null;
  }

  async resolveSandboxWorkspace(
    spaceId: string,
    sandboxId: string,
  ): Promise<DiskFileWorkspace | null> {
    const dir = await this.resolveSandboxDir(spaceId, sandboxId);
    if (!dir) {
      return null;
    }
    return new DiskFileWorkspace(dir);
  }
}

const NPX_WRAPPER_FLAGS = new Set(['--no-install', '-y', '--yes', '-q', '--quiet']);

/**
 * Resolves common JS CLI tools (`tsc`, `vitest`, `nx`, `prettier`) directly to their cross-platform
 * Node JS entrypoints inside local `node_modules` when available, so execution invokes
 * `process.execPath` (`node`) directly without OS-specific `.cmd`/shell shims on Windows, macOS, or Linux.
 */
async function resolveCrossPlatformInvocation(
  cwd: string,
  command: string,
  args: readonly string[],
): Promise<{ bin: string; argv: string[] }> {
  const normalizedCmd = command.trim();

  if (normalizedCmd === 'npx' && args.length > 0) {
    let idx = 0;
    while (idx < args.length && NPX_WRAPPER_FLAGS.has(args[idx].trim())) {
      idx++;
    }
    if (idx < args.length) {
      const subCmd = args[idx].trim();
      const subArgs = args.slice(idx + 1);
      const unwrapped = await resolveCrossPlatformInvocation(cwd, subCmd, subArgs);
      if (unwrapped.bin === process.execPath) {
        return unwrapped;
      }
      if (idx === 0) {
        return unwrapped;
      }
    }
    return {
      bin: process.platform === 'win32' ? 'npx.cmd' : 'npx',
      argv: [...args],
    };
  }

  if (normalizedCmd === 'node') {
    return { bin: process.execPath, argv: [...args] };
  }

  const knownNodeEntrypoints: Record<string, string[]> = {
    tsc: ['typescript/bin/tsc'],
    vitest: ['vitest/vitest.mjs'],
    nx: ['nx/bin/nx.js'],
    prettier: ['prettier/bin/prettier.cjs', 'prettier/index.cjs'],
  };

  const candidates = knownNodeEntrypoints[normalizedCmd];
  if (candidates) {
    let dir = path.resolve(cwd);
    while (true) {
      for (const relEntry of candidates) {
        const scriptPath = path.join(dir, 'node_modules', ...relEntry.split('/'));
        const st = await fs.stat(scriptPath).catch(() => null);
        if (st?.isFile()) {
          return { bin: process.execPath, argv: [scriptPath, ...args] };
        }
      }
      const parent = path.dirname(dir);
      if (parent === dir) {
        break;
      }
      dir = parent;
    }
  }

  return { bin: normalizedCmd, argv: [...args] };
}

export async function executeScopedCommand(
  cwd: string,
  command: string,
  args: readonly string[],
  opts: {
    timeoutMs?: number;
    env?: Record<string, string | undefined>;
    signal?: AbortSignal;
  } = {},
): Promise<CommandExecutionResult> {
  const timeoutMs = opts.timeoutMs && opts.timeoutMs > 0 ? opts.timeoutMs : 20_000;
  const { bin, argv } = await resolveCrossPlatformInvocation(cwd, command, args);

  return new Promise<CommandExecutionResult>((resolve) => {
    execFile(
      bin,
      argv,
      {
        cwd,
        timeout: timeoutMs,
        maxBuffer: 16 * 1024 * 1024,
        signal: opts.signal,
        env: {
          ...process.env,
          CI: 'true',
          FORCE_COLOR: '0',
          NO_COLOR: '1',
          NX_DAEMON: 'false',
          ...opts.env,
        },
      },
      (error, stdout, stderr) => {
        const combined = [stdout, stderr].filter(Boolean).join('\n').trim();
        if (!error) {
          resolve({ output: combined, exitCode: 0, timedOut: false });
          return;
        }
        const anyErr = error as NodeJS.ErrnoException & {
          killed?: boolean;
          signal?: string;
          code?: number | string;
        };
        const timedOut =
          Boolean(anyErr.killed) ||
          anyErr.signal === 'SIGTERM' ||
          anyErr.code === 'ETIMEDOUT';
        const exitCode = typeof anyErr.code === 'number' ? anyErr.code : 1;
        resolve({
          output: combined || error.message,
          exitCode,
          timedOut,
        });
      },
    );
  });
}