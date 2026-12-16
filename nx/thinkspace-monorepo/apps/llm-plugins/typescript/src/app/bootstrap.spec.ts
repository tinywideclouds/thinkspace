import { createClient } from '@connectrpc/connect';
import { createGrpcTransport } from '@connectrpc/connect-node';
import { ThinkStatePluginService } from '@org/llm-plugin-core-protos';
import { describe, it, expect } from 'vitest';
import { startTypeScriptPluginDaemon } from './bootstrap';

describe('startTypeScriptPluginDaemon', () => {
  it('boots gRPC daemon on ephemeral port and advertises real typescript.yaml asset over GetCapabilities', async () => {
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
      expect(capsResp.capabilities?.defaultConfigYaml).toContain('typescript:');
      expect(capsResp.capabilities?.defaultConfigYaml).toContain('Frozen Dependencies Policy');
    } finally {
      await daemon.close();
    }
  });
});