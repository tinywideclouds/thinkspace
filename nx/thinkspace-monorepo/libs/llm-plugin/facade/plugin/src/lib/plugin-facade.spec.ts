import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';
import { create } from '@bufbuild/protobuf';
import { describe, it, expect, afterEach } from 'vitest';
import {
  FileSnapshotSchema,
  ToolchainRequirementSchema,
  TreeEntrySchema,
} from '@org/llm-plugin-core-protos';
import { SharedVolumeResolver } from '@org/llm-plugin-core-workbench';
import {
  PluginCapabilitiesModel,
  ThinkStatePluginDomain,
} from '@org/llm-plugin-domain-contracts';
import {
  ThinkStateRpcDispatcher,
  mapCapabilitiesToProto,
  parseOptionsStringMap,
} from './plugin-facade';

const tempDirs: string[] = [];

async function makeTempDir(): Promise<string> {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'ts-facade-'));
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

function createStubDomain(): ThinkStatePluginDomain {
  const caps: PluginCapabilitiesModel = {
    name: 'typescript',
    extensions: ['.ts', '.mts'],
    markerFiles: ['tsconfig.json'],
    defaultPatchFormat: 'ts_ast_json',
    defaultPatcherInstructions: 'Emit strict JSON patches.',
    challengeFileSuffix: '.adversarial.spec.ts',
    supportsInitialize: true,
    supportsMapbook: true,
    supportsEnrichBundle: true,
    supportsDocumentCodec: false,
    supportsApplyPatch: true,
    supportsProjectCandidate: true,
    supportsPublicSurface: true,
    supportsVerify: true,
    supportsChallenge: true,
    supportsCheckRequirements: true,
  };

  return {
    getCapabilities: (_ts, opts) => ({
      ...caps,
      defaultPatchFormat:
        typeof opts['patch_format'] === 'string' ? opts['patch_format'] : caps.defaultPatchFormat,
    }),
    initialize: async ({ workspace, scaffoldDirectories }) => {
      for (const dir of scaffoldDirectories) {
        await workspace.mkdirAll(dir);
      }
      await workspace.writeFile('src/index.ts', 'export {};\n');
    },
    generateMapbook: async ({ workspace }) => {
      const entries = await workspace.listTree();
      return {
        Structural: entries.map((e) => e.path).join('\n'),
      };
    },
    enrichBundle: async ({ primaryFocus }) => ({
      requestedPaths: primaryFocus.includes('dependencies') ? ['tsconfig.json'] : [],
      addedWorkbench: primaryFocus.includes('dependencies')
        ? [{ path: 'tsconfig.json', content: '{"compilerOptions":{}}', tokenCount: 6 }]
        : [],
    }),
    applyPatch: async ({ workspace }) => {
      await workspace.writeFile('src/patched.ts', 'export const patched = true;\n');
    },
    projectCandidate: async ({ files }) => Object.keys(files).sort().join(','),
    extractPublicSurface: async ({ workspace, targetPaths }) => {
      const parts: string[] = [];
      for (const p of targetPaths) {
        if (await workspace.exists(p)) {
          parts.push(`declare:${p}`);
        }
      }
      return parts.join('\n');
    },
    verify: async ({ sandboxDir }) => ({
      passed: true,
      trace: `verified:${path.basename(sandboxDir)}`,
    }),
    checkRequirements: async ({ workDir, requirements }) =>
      requirements.map((r) => ({
        id: r.id,
        name: r.name,
        satisfied: r.id !== 'missing',
        detail: `checked:${path.basename(workDir)}`,
        installHint: r.installHint,
      })),
  };
}

describe('plugin-facade', () => {
  it('decodes boolean, integer, JSON array/object, and string options accurately', () => {
    expect(
      parseOptionsStringMap({
        strict: 'true',
        disabled: 'false',
        max_files: '25',
        tags: '["nx","ts"]',
        nested: '{"profile":"angular"}',
        broken_json: '{unclosed',
        plain: 'esm',
      }),
    ).toEqual({
      strict: true,
      disabled: false,
      max_files: 25,
      tags: ['nx', 'ts'],
      nested: { profile: 'angular' },
      broken_json: '{unclosed',
      plain: 'esm',
    });
  });

  it('maps PluginCapabilitiesModel to protobuf schema including supportsCheckRequirements', () => {
    const domain = createStubDomain();
    const proto = mapCapabilitiesToProto(domain.getCapabilities('typescript', {}));
    expect(proto.name).toBe('typescript');
    expect(proto.extensions).toEqual(['.ts', '.mts']);
    expect(proto.challengeFileSuffix).toBe('.adversarial.spec.ts');
    expect(proto.supportsCheckRequirements).toBe(true);
  });

  it('dispatches stateless RPCs and checkRequirements when no shared volume is attached', async () => {
    const dispatcher = new ThinkStateRpcDispatcher(createStubDomain(), null);

    const caps = dispatcher.getCapabilities('typescript', {});
    expect(caps.supportsCheckRequirements).toBe(true);

    const reqCheck = await dispatcher.checkRequirements({
      spaceId: '',
      thinkState: 'typescript',
      timeoutSeconds: 3,
      requirements: [
        create(ToolchainRequirementSchema, {
          id: 'tsc',
          name: 'TypeScript',
          checkCmd: 'npx tsc --version',
          requiredFor: 'safe',
        }),
        create(ToolchainRequirementSchema, {
          id: 'missing',
          name: 'Vitest',
          checkCmd: 'npx vitest --version',
          requiredFor: 'full',
          installHint: 'npm i -D vitest',
        }),
      ],
    });
    expect(reqCheck.supported).toBe(true);
    expect(reqCheck.results).toHaveLength(2);
    expect(reqCheck.results[0].satisfied).toBe(true);
    expect(reqCheck.results[1].satisfied).toBe(false);
    expect(reqCheck.results[1].installHint).toBe('npm i -D vitest');

    const initRes = await dispatcher.initialize({
      spaceId: '',
      thinkState: 'typescript',
      scaffoldDirectories: ['src'],
      existingTree: [],
      options: {},
    });
    expect(initRes.directoriesToCreate).toEqual(['src']);
    expect(initRes.filesToWrite).toHaveLength(1);
    expect(initRes.filesToWrite[0].path).toBe('src/index.ts');

    const patchRes = await dispatcher.applyPatch({
      spaceId: '',
      sandboxId: '',
      thinkState: 'typescript',
      workerModel: 'gemini-4-helium',
      patchFormat: 'ts_ast_json',
      llmOutput: '{}',
      baseFiles: [],
      challengeMode: false,
      lockedChallengePaths: [],
      options: {},
    });
    expect(patchRes.mutations).toHaveLength(1);
    expect(patchRes.mutations[0].path).toBe('src/patched.ts');

    const mb = await dispatcher.generateMapbook({
      spaceId: '',
      thinkState: 'typescript',
      tree: [create(TreeEntrySchema, { path: 'src/app.ts', name: 'app.ts', isDir: false })],
      files: [],
      options: {},
    });
    expect(mb['Structural']).toBe('src/app.ts');

    const enrich = await dispatcher.enrichBundle({
      spaceId: '',
      thinkState: 'typescript',
      primaryFocus: ['dependencies'],
      relatedContext: [],
      dormantLenses: [],
      tree: [],
      existingWorkbench: [],
      options: {},
    });
    expect(enrich.requestedPaths).toEqual(['tsconfig.json']);
    expect(enrich.addedWorkbench).toHaveLength(1);

    const surface = await dispatcher.extractPublicSurface({
      thinkState: 'typescript',
      targetPaths: ['src/app.ts'],
      files: [
        create(FileSnapshotSchema, {
          path: 'src/app.ts',
          content: new Uint8Array(Buffer.from('export const x = 1;')),
        }),
      ],
      options: {},
    });
    expect(surface).toBe('declare:src/app.ts');

    const verifyStateless = await dispatcher.verify({
      spaceId: '',
      sandboxId: '',
      thinkState: 'typescript',
      markerFiles: ['tsconfig.json'],
      preVerify: [],
      verify: ['tsc --noEmit'],
      timeoutSeconds: 10,
      challengeMode: false,
      options: {},
    });
    expect(verifyStateless.hasSharedVolume).toBe(false);
  });

  it('writes directly to shared /workspace volume and scopes checkRequirements to spaceId', async () => {
    const volumeRoot = await makeTempDir();
    const sandboxDir = path.join(volumeRoot, '.sandboxes', 'ts-space', 'cand-42');
    await fs.mkdir(sandboxDir, { recursive: true });

    const dispatcher = new ThinkStateRpcDispatcher(
      createStubDomain(),
      new SharedVolumeResolver(volumeRoot),
    );

    const initRes = await dispatcher.initialize({
      spaceId: 'ts-space',
      thinkState: 'typescript',
      scaffoldDirectories: ['src'],
      existingTree: [],
      options: {},
    });
    expect(initRes.directoriesToCreate).toEqual([]);
    expect(initRes.filesToWrite).toEqual([]);
    expect(
      await fs.readFile(path.join(volumeRoot, 'ts-space', 'src', 'index.ts'), 'utf8'),
    ).toBe('export {};\n');

    const reqCheck = await dispatcher.checkRequirements({
      spaceId: 'ts-space',
      thinkState: 'typescript',
      timeoutSeconds: 3,
      requirements: [
        create(ToolchainRequirementSchema, {
          id: 'tsc',
          name: 'TypeScript',
          checkCmd: 'npx tsc --version',
          requiredFor: 'safe',
        }),
      ],
    });
    expect(reqCheck.results[0].detail).toBe('checked:ts-space');

    const patchRes = await dispatcher.applyPatch({
      spaceId: 'ts-space',
      sandboxId: 'cand-42',
      thinkState: 'typescript',
      workerModel: 'gemini-4-helium',
      patchFormat: 'ts_ast_json',
      llmOutput: '{}',
      baseFiles: [],
      challengeMode: false,
      lockedChallengePaths: [],
      options: {},
    });
    expect(patchRes.mutations).toEqual([]);
    expect(await fs.readFile(path.join(sandboxDir, 'src', 'patched.ts'), 'utf8')).toBe(
      'export const patched = true;\n',
    );

    const verifyShared = await dispatcher.verify({
      spaceId: 'ts-space',
      sandboxId: 'cand-42',
      thinkState: 'typescript',
      markerFiles: ['tsconfig.json'],
      preVerify: [],
      verify: ['tsc --noEmit'],
      timeoutSeconds: 10,
      challengeMode: false,
      options: {},
    });
    expect(verifyShared).toEqual({
      hasSharedVolume: true,
      passed: true,
      trace: 'verified:cand-42',
    });
  });
});