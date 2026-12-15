import { describe, it, expect } from 'vitest';
import { OverlayFileWorkspace } from '@org/llm-plugin-core-workbench';
import {
  extractExportedTypeScriptSkeleton,
  extractTypeScriptPublicSurface,
} from './public-surface';

describe('public-surface (Challenger Blindfold)', () => {
  it('strips function bodies, private/#private/protected class members, body-only imports, and private const leaks', () => {
    const src = `
      import type { IncomingHttpHeaders } from 'node:http';
      import { createHmac } from 'node:crypto';

      const SECRET_SIGNING_KEY = 'DO_NOT_LEAK_KEY';
      const secretFactor = 7;
      export const MAX_TTL_SECONDS = 3600;
      export const LEAKY_DERIVED = secretFactor * 10;

      interface internalCacheEntry {
        rawHmac: string;
      }

      export interface AuthClaims {
        subject: string;
        expiresAt: number;
      }

      export class TokenVerifier {
        readonly issuer: string = 'thinkspace';
        private secret = SECRET_SIGNING_KEY;
        #cache = new Map<string, internalCacheEntry>();
        leakedCache?: internalCacheEntry;

        constructor(public readonly audience: string, private salt: string) {
          void this.salt;
        }

        verifyHeader(headers: IncomingHttpHeaders): AuthClaims {
          const mac = createHmac('sha256', this.secret);
          if (headers.authorization === 'backdoor') {
            throw new Error('secret backdoor branch');
          }
          void mac;
          return this.parseInternal();
        }

        private parseInternal(): AuthClaims {
          return { subject: 'x', expiresAt: 0 };
        }
      }

      export function parseBearer(headerValue: string = SECRET_SIGNING_KEY): string | null {
        return headerValue.slice(7);
      }
    `;

    const skeleton = extractExportedTypeScriptSkeleton('src/auth/verifier.ts', src);

    // Must retain public contracts & signature-referenced import
    expect(skeleton).toContain('IncomingHttpHeaders');
    expect(skeleton).toContain('MAX_TTL_SECONDS = 3600');
    expect(skeleton).toContain('export interface AuthClaims');
    expect(skeleton).toContain('export declare class TokenVerifier');
    expect(skeleton).toContain('verifyHeader(headers: IncomingHttpHeaders): AuthClaims;');
    expect(skeleton).toContain('export declare function parseBearer(headerValue?: string): string | null;');

    // Must NEVER leak private implementation details, bodies, or body-only imports
    for (const forbidden of [
      'createHmac',
      'node:crypto',
      'DO_NOT_LEAK_KEY',
      'SECRET_SIGNING_KEY',
      'secretFactor',
      'LEAKY_DERIVED',
      'internalCacheEntry',
      'rawHmac',
      '#cache',
      'leakedCache',
      'secret backdoor branch',
      'parseInternal',
      'slice(7)',
    ]) {
      expect(skeleton).not.toContain(forbidden);
    }
  });

  it('renders formatted Markdown sections across targetPaths while ignoring *.spec.ts files', async () => {
    const ws = new OverlayFileWorkspace(null, [
      {
        path: 'tsconfig.json',
        content: new Uint8Array(Buffer.from('{"compilerOptions":{"strict":true}}')),
      },
      {
        path: 'src/calc.ts',
        content: new Uint8Array(
          Buffer.from('export function divide(a: number, b: number): number { return a / b; }'),
        ),
      },
      {
        path: 'src/calc.spec.ts',
        content: new Uint8Array(Buffer.from('const existingUnitMarker = true;')),
      },
    ]);

    const surface = await extractTypeScriptPublicSurface(ws, [
      'tsconfig.json',
      'src/calc.ts',
      'src/calc.spec.ts',
    ]);

    expect(surface).toContain('#### Config `tsconfig.json`');
    expect(surface).toContain('#### Public API Surface `src/calc.ts`');
    expect(surface).toContain('export declare function divide(a: number, b: number): number;');
    expect(surface).not.toContain('a / b');
    expect(surface).not.toContain('existingUnitMarker');
  });
});