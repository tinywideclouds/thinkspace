import { describe, it, expect } from 'vitest';
import { OverlayFileWorkspace } from '@org/llm-plugin-core-workbench';
import { generateTypeScriptMapbook } from './mapbook';

function snap(path: string, text: string) {
  return { path, content: new Uint8Array(Buffer.from(text, 'utf8')) };
}

describe('mapbook', () => {
  it('generates Nx-aware Structural and Conceptual layers with interface members, internal import DAG edges, and tiered compact/none modes', async () => {
    const ws = new OverlayFileWorkspace(null, [
      snap('nx.json', '{"analytics":false}'),
      snap(
        'tsconfig.base.json',
        JSON.stringify({
          compilerOptions: {
            paths: {
              '@org/auth': ['./libs/auth/src/index.ts'],
              '@org/crypto/*': ['./libs/crypto/src/*'],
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
          "import { createHmac } from 'node:crypto';",
          "import { hashKey } from '@org/crypto/hash';",
          "import { ClaimsValidator } from './validator';",
          'const secretSalt = "DO_NOT_LEAK";',
          'export interface TokenClaims { sub: string; exp?: number }',
          'export function verifyToken(raw: string): TokenClaims { void createHmac; void hashKey; void ClaimsValidator; return { sub: raw + secretSalt }; }',
        ].join('\n'),
      ),
      snap(
        'libs/auth/src/lib/token.spec.ts',
        'import { describe, it } from "vitest"; describe("token", () => { it("works", () => {}); });',
      ),
    ]);

    // 1. Full tier includes interface members + internal @org/* and ./ imports while excluding node:crypto and private symbols
    const fullLayers = await generateTypeScriptMapbook(ws, { tier: 'full' });

    expect(fullLayers['Structural']).toContain(
      'libs/auth/src/lib/token.ts [exports: `interface TokenClaims { sub: string; exp?: number }`, `export function verifyToken(raw: string): TokenClaims` | imports: ./validator, @org/crypto/hash]',
    );
    expect(fullLayers['Structural']).toContain('  - libs/auth/src/lib/token.spec.ts\n');
    expect(fullLayers['Structural']).not.toContain('node:crypto');
    expect(fullLayers['Structural']).not.toContain('secretSalt');
    expect(fullLayers['Structural']).not.toContain('DO_NOT_LEAK');

    expect(fullLayers['Conceptual']).toContain('Nx TypeScript monorepo workbench');
    expect(fullLayers['Conceptual']).toContain(
      '- auth [library] -> libs/auth (tags: scope:auth, type:domain)',
    );
    expect(fullLayers['Conceptual']).toContain('- @org/auth -> ./libs/auth/src/index.ts');

    // 2. Compact tier keeps directory tree + Nx projects + path aliases while omitting per-file AST signatures
    const compactLayers = await generateTypeScriptMapbook(ws, { tier: 'compact' });
    expect(compactLayers['Structural']).toContain('  - libs/auth/src/lib/token.ts\n');
    expect(compactLayers['Structural']).not.toContain('verifyToken');
    expect(compactLayers['Structural']).not.toContain('TokenClaims');
    expect(compactLayers['Conceptual']).toContain(
      '- auth [library] -> libs/auth (tags: scope:auth, type:domain)',
    );
    expect(compactLayers['Conceptual']).toContain('- @org/auth -> ./libs/auth/src/index.ts');

    // 3. None tier returns empty record immediately
    const noneLayers = await generateTypeScriptMapbook(ws, { tier: 'none' });
    expect(noneLayers).toEqual({});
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