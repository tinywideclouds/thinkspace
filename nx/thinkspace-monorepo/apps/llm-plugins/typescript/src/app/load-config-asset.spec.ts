import * as yaml from 'js-yaml';
import { describe, it, expect } from 'vitest';
import { loadTypeScriptConfigAsset } from './load-config-asset';

describe('loadTypeScriptConfigAsset', () => {
  it('loads src/assets/typescript.yaml from disk and validates ThinkState schema', async () => {
    const rawYaml = await loadTypeScriptConfigAsset();
    expect(rawYaml).toContain('Frozen Dependencies Policy');

    const parsed = yaml.load(rawYaml) as {
      typescript: {
        version: number;
        type: string;
        driver: string;
        runtime: string;
        shortcuts: Array<{ id: string }>;
        roles: Record<string, { intention: string }>;
      };
    };

    expect(parsed.typescript.version).toBeGreaterThanOrEqual(1);
    expect(parsed.typescript.type).toBe('thinkstate');
    expect(parsed.typescript.driver).toBe('plugin');
    expect(parsed.typescript.runtime).toBe('container');
    expect(parsed.typescript.shortcuts.length).toBeGreaterThanOrEqual(3);
    expect(parsed.typescript.roles['chat'].intention).toBe('simple_chat');
    expect(parsed.typescript.roles['manager'].intention).toBe('architect');
    expect(parsed.typescript.roles['worker'].intention).toBe('code_generation');
  });
});