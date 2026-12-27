import * as yaml from 'js-yaml';
import { describe, it, expect } from 'vitest';
import { loadTypeScriptConfigAsset } from './load-config-asset';

describe('loadTypeScriptConfigAsset', () => {
  it('loads src/assets/typescript.yaml v4 from disk and validates ThinkState schema', async () => {
    const rawYaml = await loadTypeScriptConfigAsset();
    expect(rawYaml).toContain('Frozen Dependencies Policy');

    const parsed = yaml.load(rawYaml) as {
      typescript: {
        version: number;
        type: string;
        driver: string;
        runtime: string;
        local_verify: string;
        toolchain: {
          requirements: Array<{ id: string; check_cmd: string; required_for: string }>;
          verify: Array<{ cmd: string; safe_local?: boolean }>;
        };
        shortcuts: Array<{ id: string }>;
        roles: Record<string, { intention: string; patcher_instructions?: string }>;
      };
    };

    expect(parsed.typescript.version).toBeGreaterThanOrEqual(4);
    expect(parsed.typescript.type).toBe('thinkstate');
    expect(parsed.typescript.driver).toBe('plugin');
    expect(parsed.typescript.runtime).toBe('container');
    expect(parsed.typescript.local_verify).toBe('safe');
    expect(parsed.typescript.toolchain.requirements.map((r) => r.id)).toEqual([
      'node',
      'tsc',
      'vitest',
    ]);
    expect(parsed.typescript.toolchain.verify[0].safe_local).toBe(true);
    expect(parsed.typescript.toolchain.verify[1].safe_local).toBeUndefined();
    expect(parsed.typescript.shortcuts.length).toBeGreaterThanOrEqual(3);
    expect(parsed.typescript.roles['chat'].intention).toBe('simple_chat');
    expect(parsed.typescript.roles['manager'].intention).toBe('architect');
    expect(parsed.typescript.roles['worker'].intention).toBe('code_generation');
    expect(parsed.typescript.roles['worker'].patcher_instructions).toContain('delete_symbol');
  });
});