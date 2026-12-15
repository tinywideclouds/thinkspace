import { describe, it, expect } from 'vitest';
import { formatTypeScriptSource } from './formatter';

describe('formatter', () => {
  it('formats valid TypeScript code with Prettier when enabled', async () => {
    const raw = 'export function greet(name:string):string{return "hi "+name}';
    const formatted = await formatTypeScriptSource('src/greet.ts', raw, true);
    expect(formatted).toContain("export function greet(name: string): string {");
    expect(formatted).toContain("return 'hi ' + name;");
  });

  it('leaves source untouched when formatting is disabled or extension is unsupported', async () => {
    const raw = 'export const x=1';
    expect(await formatTypeScriptSource('src/x.ts', raw, false)).toBe(raw);
    expect(await formatTypeScriptSource('src/data.bin', raw, true)).toBe(raw);
  });

  it('falls back gracefully to raw text when code contains syntax errors', async () => {
    const broken = 'export function broken( {';
    expect(await formatTypeScriptSource('src/broken.ts', broken, true)).toBe(broken);
  });
});