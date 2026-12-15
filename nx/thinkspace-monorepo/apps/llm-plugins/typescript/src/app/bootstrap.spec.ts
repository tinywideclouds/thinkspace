import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';
import { createClient } from '@connectrpc/connect';
import { createGrpcTransport } from '@connectrpc/connect-node';
import { describe, it, expect, afterEach } from 'vitest';
import { ThinkStatePluginService } from '@org/llm-plugin-core-protos';
import { startTypeScriptPluginDaemon } from './bootstrap';

const tempDirs: string[] = [];

async function makeTempDir(): Promise<string> {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'ts-daemon-e2e-'));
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

describe('startTypeScriptPluginDaemon E2E over HTTP/2 gRPC', () => {
  it('executes Initialize -> ApplyPatch (AST) -> ExtractPublicSurface -> ChallengePatch -> Mapbook over shared volume', async () => {
    const volumeRoot = await makeTempDir();
    const spaceDir = path.join(volumeRoot, 'nx-ts-space');
    const sandboxDir = path.join(volumeRoot, '.sandboxes', 'nx-ts-space', 'cand-1');
    await fs.mkdir(spaceDir, { recursive: true });
    await fs.mkdir(sandboxDir, { recursive: true });

    const srv = await startTypeScriptPluginDaemon({
      port: 0,
      host: '127.0.0.1',
      workspaceRoot: volumeRoot,
    });

    try {
      const scheme = 'http';
      const baseUrl = `${scheme}://${srv.host}:${srv.port}`;
      const client = createClient(
        ThinkStatePluginService,
        createGrpcTransport({ baseUrl }),
      );

      // 1. Initialize scaffolds tsconfig.json directly on shared volume (0 echoed bytes)
      const initResp = await client.initialize({
        spaceId: 'nx-ts-space',
        thinkState: 'typescript',
        scaffoldDirectories: ['src'],
        existingTree: [],
        options: {},
      });
      expect(initResp.filesToWrite).toHaveLength(0);
      expect(
        await fs.readFile(path.join(spaceDir, 'tsconfig.json'), 'utf8'),
      ).toContain('"strict": true');

      // 2. ApplyPatch writes SafeDiv implementation to shared sandbox (0 echoed bytes)
      const workerPatch = JSON.stringify({
        thought: 'Implement SafeDiv',
        patches: [
          {
            file: 'src/math/div.ts',
            action: 'full_replace',
            code: 'const SECRET_MSG = "HIDDEN";\nexport function safeDiv(a: number, b: number): number {\n  if (b === 0) throw new Error(SECRET_MSG);\n  return a / b;\n}\n',
          },
        ],
      });
      const patchResp = await client.applyPatch({
        spaceId: 'nx-ts-space',
        sandboxId: 'cand-1',
        thinkState: 'typescript',
        workerModel: 'gemini-4-hydrogen',
        patchFormat: 'ts_ast_json',
        llmOutput: workerPatch,
        baseFiles: [],
        challengeMode: false,
        lockedChallengePaths: [],
        options: {},
      });
      expect(patchResp.mutations).toHaveLength(0);

      const diskCode = await fs.readFile(path.join(sandboxDir, 'src', 'math', 'div.ts'), 'utf8');
      expect(diskCode).toContain('export function safeDiv');

      // 3. ExtractPublicSurface strips SECRET_MSG and body
      const surfResp = await client.extractPublicSurface({
        thinkState: 'typescript',
        targetPaths: ['src/math/div.ts'],
        files: [
          {
            path: 'src/math/div.ts',
            content: new Uint8Array(Buffer.from(diskCode, 'utf8')),
            tokenCount: 0,
          },
        ],
        options: {},
      });
      expect(surfResp.publicSurface).toContain(
        'export declare function safeDiv(a: number, b: number): number;',
      );
      expect(surfResp.publicSurface).not.toContain('HIDDEN');
      expect(surfResp.publicSurface).not.toContain('a / b');

      // 4. Copy merged file to spaceDir and verify GenerateMapbook sees exported signature
      await fs.mkdir(path.join(spaceDir, 'src', 'math'), { recursive: true });
      await fs.writeFile(path.join(spaceDir, 'src', 'math', 'div.ts'), diskCode);

      const mbResp = await client.generateMapbook({
        spaceId: 'nx-ts-space',
        thinkState: 'typescript',
        tree: [],
        files: [],
        options: {},
      });
      expect(mbResp.layers['Structural']).toContain(
        'src/math/div.ts [exports: `export function safeDiv(a: number, b: number): number`]',
      );
    } finally {
      await srv.close();
    }
  });
});