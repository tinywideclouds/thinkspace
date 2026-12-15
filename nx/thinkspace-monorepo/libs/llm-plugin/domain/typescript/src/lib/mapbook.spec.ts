import { describe, it, expect } from 'vitest';
import { OverlayFileWorkspace } from '@org/llm-plugin-core-workbench';
import { generateTypeScriptMapbook } from './mapbook';

function snap(path: string, text: string) {
  return { path, content: new Uint8Array(Buffer.from(text, 'utf8')) };
}

describe('mapbook', () => {
  it('generates Nx-aware Structural and Conceptual layers with project tags, path aliases, and exported TS symbols', async () => {
    const ws = new OverlayFileWorkspace(null, [
      snap('nx.json', '{"analytics":false}'),
      snap(
        'tsconfig.base.json',
        JSON.stringify({
          compilerOptions: {
            paths: {
              '@org/auth': ['./libs/auth/src/index.ts'],
            },
          },
        }),
      ),
      snap(
        'libs/auth/project.json',
        JSON.stringify({
          name: 'auth',
          projectType: 'library',
          tags: ['scope:auth', 'type:domain'],
        }),
      ),
      snap(
        'libs/auth/src/lib/token.ts',
        [
          'const secretSalt = "DO_NOT_LEAK";',
          'export interface TokenClaims { sub: string; }',
          'export function verifyToken(raw: string): TokenClaims { return { sub: raw + secretSalt }; }',
        ].join('\n'),
      ),
      snap(
        'libs/auth/src/lib/token.spec.ts',
        'import { describe, it } from "vitest"; describe("token", () => { it("works", () => {}); });',
      ),
    ]);

    const layers = await generateTypeScriptMapbook(ws);

    expect(layers['Structural']).toContain(
      'libs/auth/src/lib/token.ts [exports: `interface TokenClaims`, `export function verifyToken(raw: string): TokenClaims`]',
    );
    expect(layers['Structural']).toContain('  - libs/auth/src/lib/token.spec.ts\n');
    expect(layers['Structural']).not.toContain('secretSalt');
    expect(layers['Structural']).not.toContain('DO_NOT_LEAK');

    expect(layers['Conceptual']).toContain('Nx TypeScript monorepo workbench');
    expect(layers['Conceptual']).toContain(
      '- auth [library] -> libs/auth (tags: scope:auth, type:domain)',
    );
    expect(layers['Conceptual']).toContain('- @org/auth -> ./libs/auth/src/index.ts');
  });

  it('handles standalone non-Nx TypeScript workbenches cleanly', async () => {
    const ws = new OverlayFileWorkspace(null, [
      snap('tsconfig.json', '{"compilerOptions":{"strict":true}}'),
      snap('src/index.ts', 'export const VERSION = "1.0.0";'),
    ]);

    const layers = await generateTypeScriptMapbook(ws);
    expect(layers['Conceptual']).toContain('tsconfig roots: [.]');
    expect(layers['Structural']).toContain('src/index.ts [exports: `const VERSION`]');
  });
});