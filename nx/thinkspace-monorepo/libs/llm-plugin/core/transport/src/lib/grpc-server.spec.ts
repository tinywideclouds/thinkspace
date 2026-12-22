import { create } from '@bufbuild/protobuf';
import { createClient } from '@connectrpc/connect';
import { createGrpcTransport } from '@connectrpc/connect-node';
import { describe, it, expect } from 'vitest';
import {
  FileMutationSchema,
  PluginCapabilitiesSchema,
  RequirementCheckResultSchema,
  ThinkStatePluginService,
  ToolchainRequirementSchema,
} from '@org/llm-plugin-core-protos';
import { startPluginGrpcServer, ThinkStateServiceHandler } from './grpc-server';

describe('llm-plugin-core-transport HTTP/2 gRPC wire server', () => {
  it('serves ThinkStatePluginService (including CheckRequirements) over HTTP/2 gRPC and maps FailedPrecondition on stateless Verify', async () => {
    const stubHandler: ThinkStateServiceHandler = {
      getCapabilities: (thinkState) =>
        create(PluginCapabilitiesSchema, {
          name: thinkState || 'typescript',
          defaultPatchFormat: 'ts_ast_json',
          challengeFileSuffix: '.adversarial.spec.ts',
          supportsApplyPatch: true,
          supportsMapbook: true,
          supportsCheckRequirements: true,
        }),
      initialize: async () => ({ directoriesToCreate: ['src'], filesToWrite: [] }),
      generateMapbook: async () => ({ Structural: 'Directory Tree:\n- src/index.ts' }),
      enrichBundle: async () => ({ requestedPaths: [], addedWorkbench: [] }),
      decodeDocument: async () => ({ virtualText: '', transformed: false }),
      applyPatch: async () => ({
        mutations: [
          create(FileMutationSchema, {
            path: 'src/index.ts',
            content: new Uint8Array(Buffer.from('export const ready = true;\n')),
            deleted: false,
          }),
        ],
      }),
      projectCandidate: async () => 'export const ready: boolean;',
      extractPublicSurface: async () => 'export declare const ready: boolean;',
      verify: async () => ({ passed: false, trace: '', hasSharedVolume: false }),
      checkRequirements: async (req) => ({
        supported: true,
        results: req.requirements.map((r) =>
          create(RequirementCheckResultSchema, {
            id: r.id,
            name: r.name,
            satisfied: true,
            detail: 'v5.8.2',
            installHint: r.installHint,
          }),
        ),
      }),
    };

    const srv = await startPluginGrpcServer({
      port: 0,
      host: '127.0.0.1',
      handler: stubHandler,
    });

    try {
      const baseUrl = `http://${srv.host}:${srv.port}`;
      const transport = createGrpcTransport({ baseUrl });
      const client = createClient(ThinkStatePluginService, transport);

      const capsResp = await client.getCapabilities({ thinkState: 'typescript', options: {} });
      expect(capsResp.capabilities?.defaultPatchFormat).toBe('ts_ast_json');
      expect(capsResp.capabilities?.challengeFileSuffix).toBe('.adversarial.spec.ts');
      expect(capsResp.capabilities?.supportsCheckRequirements).toBe(true);

      const reqResp = await client.checkRequirements({
        spaceId: '',
        thinkState: 'typescript',
        timeoutSeconds: 4,
        requirements: [
          create(ToolchainRequirementSchema, {
            id: 'tsc',
            name: 'TypeScript',
            checkCmd: 'npx tsc --version',
            requiredFor: 'safe',
            installHint: 'npm i -D typescript',
          }),
        ],
      });
      expect(reqResp.results).toHaveLength(1);
      expect(reqResp.results[0].satisfied).toBe(true);
      expect(reqResp.results[0].detail).toBe('v5.8.2');

      const mbResp = await client.generateMapbook({
        spaceId: '',
        thinkState: 'typescript',
        tree: [],
        files: [],
        options: {},
      });
      expect(mbResp.layers['Structural']).toContain('src/index.ts');

      const patchResp = await client.applyPatch({
        spaceId: '',
        sandboxId: '',
        thinkState: 'typescript',
        workerModel: 'gemini-4-helium',
        patchFormat: 'ts_ast_json',
        llmOutput: '{"patches":[]}',
        baseFiles: [],
        challengeMode: false,
        lockedChallengePaths: [],
        options: {},
      });
      expect(patchResp.mutations).toHaveLength(1);
      expect(patchResp.mutations[0].path).toBe('src/index.ts');

      await expect(
        client.verify({
          spaceId: '',
          sandboxId: '',
          thinkState: 'typescript',
          markerFiles: ['tsconfig.json'],
          preVerify: [],
          verify: ['tsc --noEmit'],
          timeoutSeconds: 10,
          challengeMode: false,
          options: {},
        }),
      ).rejects.toThrow(/shared \/workspace volume/);
    } finally {
      await srv.close();
    }
  });
});