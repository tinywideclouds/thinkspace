import { create } from '@bufbuild/protobuf';
import { createClient } from '@connectrpc/connect';
import { createGrpcTransport } from '@connectrpc/connect-node';
import {
  ThinkStatePluginService,
  ToolchainRequirementSchema,
} from '@org/llm-plugin-core-protos';
import { describe, it, expect } from 'vitest';
import { startTypeScriptPluginDaemon } from './bootstrap';

describe('startTypeScriptPluginDaemon', () => {
  it('boots gRPC daemon on ephemeral port, advertises real typescript.yaml v3, and evaluates CheckRequirements', async () => {
    const daemon = await startTypeScriptPluginDaemon({
      port: 0,
      host: '127.0.0.1',
      workspaceRoot: '',
      serverUrl: '',
      serverToken: '',
      leaseFile: '',
      autoRegister: false,
    });

    try {
      const transport = createGrpcTransport({
        baseUrl: `http://127.0.0.1:${daemon.port}`,
      });
      const client = createClient(ThinkStatePluginService, transport);

      const capsResp = await client.getCapabilities({
        thinkState: 'typescript',
        options: {},
      });

      expect(capsResp.capabilities?.name).toBe('typescript');
      expect(capsResp.capabilities?.sharedVolumeMounted).toBe(false);
      expect(capsResp.capabilities?.supportsCheckRequirements).toBe(true);
      expect(capsResp.capabilities?.defaultConfigYaml).toContain('typescript:');
      expect(capsResp.capabilities?.defaultConfigYaml).toContain('local_verify: "safe"');
      expect(capsResp.capabilities?.defaultConfigYaml).toContain('Frozen Dependencies Policy');

      const reqResp = await client.checkRequirements({
        spaceId: '',
        thinkState: 'typescript',
        timeoutSeconds: 5,
        requirements: [
          create(ToolchainRequirementSchema, {
            id: 'node',
            name: 'Node.js',
            checkCmd: 'node --version',
            requiredFor: 'safe',
            installHint: 'Install Node.js',
          }),
          create(ToolchainRequirementSchema, {
            id: 'tsc',
            name: 'TypeScript Compiler',
            checkCmd: 'npx --no-install tsc --version',
            requiredFor: 'safe',
            installHint: 'npm install -D typescript',
          }),
        ],
      });

      expect(reqResp.results).toHaveLength(2);
      expect(reqResp.results[0].satisfied).toBe(true);
      expect(reqResp.results[1].satisfied).toBe(true);
    } finally {
      await daemon.close();
    }
  });
});