import { describe, it, expect } from 'vitest';
import { OverlayFileWorkspace } from '@org/llm-plugin-core-workbench';
import {
  PATCH_FORMAT_SEARCH_REPLACE,
  PATCH_FORMAT_TS_AST_JSON,
  applyTypeScriptPatch,
  deleteTypeScriptSymbolAst,
  replaceTypeScriptSymbolAst,
} from './ast-patcher';

describe('ast-patcher', () => {
  it('replaces and deletes top-level functions, interfaces, consts, and ClassName.methodName via TS AST spans', () => {
    const initial = [
      'export interface Config {',
      '  retries: number;',
      '}',
      '',
      '/** Old doc */',
      'export function compute(x: number): number {',
      '  return x;',
      '}',
      '',
      '/** Deprecated helper */',
      'export function legacyHelper(): void {}',
      '',
      'export class Calculator {',
      '  private factor = 2;',
      '',
      '  /** Multiplies value */',
      '  multiply(x: number): number {',
      '    return x * this.factor;',
      '  }',
      '',
      '  /** Obsolete method */',
      '  deprecatedOp(): void {}',
      '',
      '  reset(): void {}',
      '}',
      '',
    ].join('\n');

    const step1 = replaceTypeScriptSymbolAst(
      'src/calc.ts',
      initial,
      'compute',
      'export function compute(x: number): number {\n  return x + 1;\n}',
    );
    expect(step1).toContain('return x + 1;');
    expect(step1).not.toContain('Old doc');

    const step2 = replaceTypeScriptSymbolAst(
      'src/calc.ts',
      step1,
      'Calculator.multiply',
      'multiply(x: number): number {\n    return x * this.factor * 10;\n  }',
    );
    expect(step2).toContain('return x * this.factor * 10;');

    const step3 = deleteTypeScriptSymbolAst('src/calc.ts', step2, 'legacyHelper');
    expect(step3).not.toContain('legacyHelper');
    expect(step3).not.toContain('Deprecated helper');

    const step4 = deleteTypeScriptSymbolAst('src/calc.ts', step3, 'Calculator.deprecatedOp');
    expect(step4).not.toContain('deprecatedOp');
    expect(step4).not.toContain('Obsolete method');
    expect(step4).toContain('reset(): void {}');
  });

  it('applies ts_ast_json patches (full_replace, replace_symbol, add_code, delete_symbol, delete_file) and formats with Prettier', async () => {
    const ws = new OverlayFileWorkspace(null, [
      {
        path: 'src/math.ts',
        content: new Uint8Array(
          Buffer.from(
            'export function sum(a: number, b: number): number { return 0; }\nexport function unusedOld(): void {}\n',
          ),
        ),
      },
      {
        path: 'src/obsolete.ts',
        content: new Uint8Array(Buffer.from('export const old = true;\n')),
      },
    ]);

    const payload = JSON.stringify({
      thought: 'Implement sum, delete unusedOld, add VERSION, create barrel, delete obsolete',
      patches: [
        {
          file: 'src/math.ts',
          action: 'replace_symbol',
          name: 'sum',
          code: 'export function sum(a: number, b: number): number { return a + b; }',
        },
        {
          file: 'src/math.ts',
          action: 'delete_symbol',
          name: 'unusedOld',
        },
        {
          file: 'src/math.ts',
          action: 'add_code',
          code: 'export const VERSION = "1.0.0";',
        },
        {
          file: 'src/index.ts',
          action: 'full_replace',
          code: 'export * from "./math"',
        },
        {
          file: 'src/obsolete.ts',
          action: 'delete_file',
        },
      ],
    });

    await applyTypeScriptPatch(ws, payload, { patchFormat: PATCH_FORMAT_TS_AST_JSON });

    const mathText = await ws.readTextFile('src/math.ts');
    expect(mathText).toContain('return a + b;');
    expect(mathText).not.toContain('unusedOld');
    expect(mathText).toContain("export const VERSION = '1.0.0';");
    expect(await ws.readTextFile('src/index.ts')).toBe("export * from './math';\n");
    expect(await ws.exists('src/obsolete.ts')).toBe(false);
  });

  it('falls back seamlessly to search_replace blocks and enforces frozen dependency + challenge guards', async () => {
    const ws = new OverlayFileWorkspace(null, [
      {
        path: 'src/token.ts',
        content: new Uint8Array(Buffer.from('export const ttl = 60;\n')),
      },
    ]);

    const srOutput = [
      '### src/token.ts',
      '<<<< SEARCH',
      'export const ttl = 60;',
      '====',
      'export const ttl = 3600;',
      '>>>> REPLACE',
    ].join('\n');

    await applyTypeScriptPatch(ws, srOutput, { patchFormat: PATCH_FORMAT_SEARCH_REPLACE });
    expect(await ws.readTextFile('src/token.ts')).toContain('3600');

    // Rejects package.json edit
    const depAttempt = JSON.stringify({
      patches: [{ file: 'package.json', action: 'full_replace', code: '{}' }],
    });
    await expect(applyTypeScriptPatch(ws, depAttempt)).rejects.toThrow(
      /locked against agent edits/,
    );

    // Enforces challengeMode executable test validation and file suffix
    const nonTestChallenge = JSON.stringify({
      patches: [
        {
          file: 'src/token.adversarial.spec.ts',
          action: 'full_replace',
          code: 'export const empty = 1;',
        },
      ],
    });
    await expect(
      applyTypeScriptPatch(ws, nonTestChallenge, { challengeMode: true }),
    ).rejects.toThrow(/must contain executable test blocks/);

    const validChallenge = JSON.stringify({
      patches: [
        {
          file: 'src/token.adversarial.spec.ts',
          action: 'full_replace',
          code: 'import { describe, it, expect } from "vitest";\ndescribe("token", () => { it("checks boundary", () => { expect(1).toBe(1); }); });',
        },
      ],
    });
    await applyTypeScriptPatch(ws, validChallenge, { challengeMode: true });
    expect(await ws.exists('src/token.adversarial.spec.ts')).toBe(true);
  });
});