import { describe, it, expect } from 'vitest';
import { projectTypeScriptCandidate } from './projection';

describe('projection', () => {
  it('projects sorted materialized TypeScript and non-TypeScript files with AST symbol headers', () => {
    const out = projectTypeScriptCandidate({
      files: {
        'src/store.ts':
          'export interface Item { id: string; }\nexport class Store { get(id: string): Item | null { return null; } }\n',
        'docs/notes.md': '# Store Notes\n',
      },
      rawPayload: '',
      diff: '',
    });

    const docIdx = out.indexOf('#### File `docs/notes.md`');
    const tsIdx = out.indexOf('#### File `src/store.ts`');
    expect(docIdx).toBeGreaterThanOrEqual(0);
    expect(tsIdx).toBeGreaterThan(docIdx);
    expect(out).toContain(
      'Declared symbols: `interface Item { id: string }`, `class Store { get(id: string): Item | null }`',
    );
  });

  it('projects healed JSON rawPayload thoughts and stripped declaration signatures when files are absent', () => {
    const rawPayload =
      '```json\n' +
      JSON.stringify({
        thought: 'Use pure function for calculation.',
        patches: [
          {
            file: 'src/calc.ts',
            action: 'full_replace',
            code: 'export function add(a: number, b: number): number {\n  return a + b;\n}\n',
          },
        ],
      }) +
      '\n```';

    const out = projectTypeScriptCandidate({ files: {}, rawPayload, diff: '' });
    expect(out).toContain('Design Rationale: Use pure function for calculation.');
    expect(out).toContain('### src/calc.ts (full_replace)');
    expect(out).toContain('export function add(a: number, b: number): number');
    expect(out).not.toContain('return a + b');
  });

  it('falls back to fenced unified diff or empty string', () => {
    expect(
      projectTypeScriptCandidate({
        files: {},
        rawPayload: '',
        diff: 'diff --git a/src/a.ts b/src/a.ts\n+export const a = 1;',
      }),
    ).toBe('```diff\ndiff --git a/src/a.ts b/src/a.ts\n+export const a = 1;\n```');

    expect(projectTypeScriptCandidate({ files: {}, rawPayload: '', diff: '' })).toBe('');
  });
});