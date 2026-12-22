import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';
import { describe, it, expect, afterEach } from 'vitest';
import {
  DiskFileWorkspace,
  OverlayFileWorkspace,
  SharedVolumeResolver,
  executeScopedCommand,
  linkFrozenNodeModulesIntoSandbox,
} from './disk-workbench';

const tempDirs: string[] = [];

async function makeTempDir(): Promise<string> {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'ts-disk-wb-'));
  tempDirs.push(dir);
  return dir;
}

afterEach(async () => {
  while (tempDirs.length > 0) {
    const dir = tempDirs.pop();
    if (dir) {
      await fs.rm(dir, { recursive: true, force: true });
    }
  }
});

describe('disk-workbench', () => {
  it('reads, writes, removes, and lists visible files in DiskFileWorkspace while skipping ignored dirs', async () => {
    const root = await makeTempDir();
    const ws = new DiskFileWorkspace(root);

    await ws.mkdirAll('src/lib');
    await ws.writeFile('src/lib/hello.ts', 'export const hello = "world";\n');
    await fs.mkdir(path.join(root, 'node_modules', 'pkg'), { recursive: true });
    await fs.writeFile(path.join(root, 'node_modules', 'pkg', 'index.js'), '');
    await fs.mkdir(path.join(root, 'dist'), { recursive: true });
    await fs.writeFile(path.join(root, 'dist', 'bundle.js'), '');

    expect(await ws.exists('src/lib/hello.ts')).toBe(true);
    expect(await ws.readTextFile('src/lib/hello.ts')).toContain('hello = "world"');

    const tree = await ws.listTree();
    expect(tree.map((e) => e.path)).toEqual(['src', 'src/lib', 'src/lib/hello.ts']);

    await ws.removeFile('src/lib/hello.ts');
    expect(await ws.exists('src/lib/hello.ts')).toBe(false);
  });

  it('tracks staged writes, deletions, and directory creations in OverlayFileWorkspace and flushes to backing', async () => {
    const root = await makeTempDir();
    const backing = new DiskFileWorkspace(root);
    await backing.writeFile('src/old.ts', 'export const oldVal = 1;\n');

    const overlay = new OverlayFileWorkspace(backing);
    await overlay.mkdirAll('src/new-dir');
    await overlay.writeFile('src/new-dir/mod.ts', 'export const mod = 2;\n');
    await overlay.removeFile('src/old.ts');

    expect(await overlay.exists('src/old.ts')).toBe(false);
    expect(overlay.getMutations().map((m) => ({ path: m.path, deleted: m.deleted }))).toEqual([
      { path: 'src/new-dir/mod.ts', deleted: false },
      { path: 'src/old.ts', deleted: true },
    ]);

    expect(await backing.exists('src/old.ts')).toBe(true);

    expect(await overlay.flushToBacking()).toBe(true);
    expect(await backing.exists('src/old.ts')).toBe(false);
    expect(await backing.readTextFile('src/new-dir/mod.ts')).toBe('export const mod = 2;\n');
  });

  it('zero-copy symlinks frozen node_modules for single-repo and mounted multi-repo sandboxes', async () => {
    const root = await makeTempDir();
    const spaceDir = path.join(root, 'polyglot-space');
    const sandboxDir = path.join(root, '.sandboxes', 'polyglot-space', 'cand-1');

    await fs.mkdir(path.join(spaceDir, 'ts-web', 'node_modules', 'vitest'), { recursive: true });
    await fs.writeFile(
      path.join(spaceDir, 'ts-web', 'node_modules', 'vitest', 'index.js'),
      'export {};',
    );
    await fs.mkdir(path.join(sandboxDir, 'ts-web', '.git', 'info'), { recursive: true });

    const linked = await linkFrozenNodeModulesIntoSandbox(spaceDir, sandboxDir);
    expect(linked).toEqual(['ts-web/node_modules']);

    const exclude = await fs.readFile(
      path.join(sandboxDir, 'ts-web', '.git', 'info', 'exclude'),
      'utf8',
    );
    expect(exclude).toContain('/node_modules');
  });

  it('resolves both direct single-repo sandboxes and CompositeVersioner multi-repo sandboxes via SharedVolumeResolver', async () => {
    const volumeRoot = await makeTempDir();
    const resolver = new SharedVolumeResolver(volumeRoot);

    const directDir = path.join(volumeRoot, '.sandboxes', 'single-space', 'cand-direct');
    await fs.mkdir(directDir, { recursive: true });
    expect(await resolver.resolveSandboxDir('single-space', 'cand-direct')).toBe(directDir);

    const subRepoSandbox = path.join(
      volumeRoot,
      '.sandboxes',
      'multi-space',
      'angular-view',
      'cand-multi',
    );
    await fs.mkdir(path.join(subRepoSandbox, 'src'), { recursive: true });
    await fs.writeFile(path.join(subRepoSandbox, 'src', 'main.ts'), 'export const app = 1;');

    const compositeWs = await resolver.resolveSandboxWorkspace('multi-space', 'cand-multi');
    expect(compositeWs).not.toBeNull();
    expect(await compositeWs!.readTextFile('angular-view/src/main.ts')).toBe(
      'export const app = 1;',
    );
  });

  it('executes scoped commands cross-platform without a shell, sets NX_DAEMON=false, and unwraps npx flags (e.g. --no-install)', async () => {
    const dir = await makeTempDir();
    const okRes = await executeScopedCommand(dir, process.execPath, [
      '-e',
      'process.stdout.write(process.env.NX_DAEMON || "")',
    ]);
    expect(okRes.exitCode).toBe(0);
    expect(okRes.timedOut).toBe(false);
    expect(okRes.output).toBe('false');

    // Verify cross-platform `npx tsc` AND `npx --no-install tsc` resolution via node_modules/typescript/bin/tsc
    await fs.mkdir(path.join(dir, 'node_modules', 'typescript', 'bin'), { recursive: true });
    await fs.writeFile(
      path.join(dir, 'node_modules', 'typescript', 'bin', 'tsc'),
      'process.stdout.write("tsc-ok:" + process.argv.slice(2).join(","));',
    );
    const tscRes = await executeScopedCommand(dir, 'npx', ['tsc', '--noEmit']);
    expect(tscRes.exitCode).toBe(0);
    expect(tscRes.output).toBe('tsc-ok:--noEmit');

    const noInstallRes = await executeScopedCommand(dir, 'npx', [
      '--no-install',
      'tsc',
      '--version',
    ]);
    expect(noInstallRes.exitCode).toBe(0);
    expect(noInstallRes.output).toBe('tsc-ok:--version');

    const failRes = await executeScopedCommand(dir, process.execPath, [
      '-e',
      'console.error("typecheck failed"); process.exit(2);',
    ]);
    expect(failRes.exitCode).toBe(2);
    expect(failRes.output).toContain('typecheck failed');
  });
});