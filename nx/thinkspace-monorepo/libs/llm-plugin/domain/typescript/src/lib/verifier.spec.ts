import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';
import { describe, it, expect, afterEach } from 'vitest';
import {
  checkTypeScriptRequirements,
  splitVerifyCommandTokens,
  verifyTypeScriptSandbox,
} from './verifier';

const tempDirs: string[] = [];

async function makeTempDir(): Promise<string> {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'ts-verifier-'));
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

describe('verifier', () => {
  it('splits quoted command tokens cleanly without shell expansion', () => {
    expect(
      splitVerifyCommandTokens('npx vitest run --testNamePattern "handles zero | negative"'),
    ).toEqual(['npx', 'vitest', 'run', '--testNamePattern', 'handles zero | negative']);
  });

  it('probes toolchain requirements across node, node_modules CLIs, and missing binaries', async () => {
    const dir = await makeTempDir();
    await fs.mkdir(path.join(dir, 'node_modules', 'typescript', 'bin'), { recursive: true });
    await fs.writeFile(
      path.join(dir, 'node_modules', 'typescript', 'bin', 'tsc'),
      'console.log("Version 5.8.2");',
    );

    const results = await checkTypeScriptRequirements({
      thinkState: 'typescript',
      workDir: dir,
      timeoutSeconds: 4,
      requirements: [
        {
          id: 'node',
          name: 'Node.js',
          checkCmd: `${process.execPath} --version`,
          requiredFor: 'safe',
          installHint: 'Install Node.js',
        },
        {
          id: 'tsc',
          name: 'TypeScript Compiler',
          checkCmd: 'npx tsc --version',
          requiredFor: 'safe',
          installHint: 'npm install -D typescript',
        },
        {
          id: 'missing',
          name: 'Missing Runner',
          checkCmd: 'nonexistent-ts-binary-xyz --version',
          requiredFor: 'full',
          installHint: 'npm install -D xyz',
        },
      ],
    });

    expect(results).toHaveLength(3);
    expect(results[0].satisfied).toBe(true);
    expect(results[0].detail).toMatch(/^v\d+\./);
    expect(results[1].satisfied).toBe(true);
    expect(results[1].detail).toBe('Version 5.8.2');
    expect(results[2].satisfied).toBe(false);
    expect(results[2].installHint).toBe('npm install -D xyz');
  });

  it('zero-copy links frozen node_modules from spaceRootDir into sandboxDir and runs cross-platform verification', async () => {
    const root = await makeTempDir();
    const spaceDir = path.join(root, 'ts-space');
    const sandboxDir = path.join(root, '.sandboxes', 'ts-space', 'cand-1');

    await fs.mkdir(path.join(spaceDir, 'node_modules', 'typescript', 'bin'), {
      recursive: true,
    });
    await fs.writeFile(
      path.join(spaceDir, 'node_modules', 'typescript', 'bin', 'tsc'),
      'const fs = require("node:fs"); const code = fs.readFileSync("src/app.ts", "utf8"); if (code.includes("BROKEN_TYPE")) { console.error("src/app.ts(1,1): error TS2322"); process.exit(2); } console.log("typecheck clean");',
    );

    await fs.mkdir(path.join(sandboxDir, 'src'), { recursive: true });
    await fs.writeFile(path.join(sandboxDir, 'tsconfig.json'), '{}');
    await fs.writeFile(path.join(sandboxDir, 'src', 'app.ts'), 'export const x: number = 42;');

    const okRes = await verifyTypeScriptSandbox({
      thinkState: 'typescript',
      sandboxDir,
      spaceRootDir: spaceDir,
      markerFiles: ['tsconfig.json'],
      preVerify: [],
      verify: ['npx tsc --noEmit'],
      timeoutSeconds: 10,
      challengeMode: false,
      options: {},
    });
    expect(okRes.passed).toBe(true);
    expect(okRes.trace).toContain('typecheck clean');

    // Now introduce a type error and assert strict failure trace
    await fs.writeFile(path.join(sandboxDir, 'src', 'app.ts'), 'export const x = BROKEN_TYPE;');
    const failRes = await verifyTypeScriptSandbox({
      thinkState: 'typescript',
      sandboxDir,
      spaceRootDir: spaceDir,
      markerFiles: ['tsconfig.json'],
      preVerify: [],
      verify: ['npx tsc --noEmit'],
      timeoutSeconds: 10,
      challengeMode: false,
      options: {},
    });
    expect(failRes.passed).toBe(false);
    expect(failRes.trace).toContain('error TS2322');
  });
});