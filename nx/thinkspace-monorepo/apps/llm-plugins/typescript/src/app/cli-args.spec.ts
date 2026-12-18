import { describe, it, expect } from 'vitest';
import { parsePluginCliArgs } from './cli-args';

describe('cli-args', () => {
  it('uses container defaults (-port 50052 -workspace /workspace) when no flags are provided', () => {
    expect(parsePluginCliArgs([], {})).toEqual({
      port: 50052,
      host: '0.0.0.0',
      workspaceRoot: '/workspace',
      serverUrl: '',
      serverToken: '',
      leaseFile: '',
      autoRegister: false,
    });
  });

  it('parses Go-style (-port, -workspace), GNU-style, and --host-plugin self-registration flags', () => {
    expect(
      parsePluginCliArgs(['-port', '50099', '-workspace', '/tmp/wb', '--host', '127.0.0.1'], {}),
    ).toEqual({
      port: 50099,
      host: '127.0.0.1',
      workspaceRoot: '/tmp/wb',
      serverUrl: '',
      serverToken: '',
      leaseFile: '',
      autoRegister: false,
    });

    expect(parsePluginCliArgs(['--host-plugin'], {})).toEqual({
      port: 0,
      host: '127.0.0.1',
      workspaceRoot: '',
      serverUrl: '',
      serverToken: '',
      leaseFile: '',
      autoRegister: true,
    });
  });
});