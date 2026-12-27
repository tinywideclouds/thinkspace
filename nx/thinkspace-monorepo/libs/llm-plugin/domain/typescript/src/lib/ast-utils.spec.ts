import { describe, it, expect } from 'vitest';
import {
  extractInternalModuleImports,
  inspectTypeScriptSymbols,
  isTestFilePath,
  isTypeScriptSourcePath,
} from './ast-utils';

describe('ast-utils', () => {
  it('classifies TypeScript source files vs .d.ts and test files accurately', () => {
    expect(isTypeScriptSourcePath('src/app/service.ts')).toBe(true);
    expect(isTypeScriptSourcePath('src/app/view.tsx')).toBe(true);
    expect(isTypeScriptSourcePath('src/types.d.ts')).toBe(false);

    expect(isTestFilePath('src/app/service.spec.ts')).toBe(true);
    expect(isTestFilePath('src/app/service.adversarial.spec.ts')).toBe(true);
    expect(isTestFilePath('src/app/service.test.mts')).toBe(true);
    expect(isTestFilePath('src/app/service.ts')).toBe(false);
  });

  it('extracts exported interface members and public class members while omitting private class methods', () => {
    const code = `
      import { readFile } from 'node:fs/promises';
      import { Subject } from 'rxjs';
      import { TokenClaims } from '@org/auth-domain';
      import { normalizeId } from './id-utils';

      export interface User {
        id: string;
        email?: string;
        verify(token: string): boolean;
      }
      export type UserId = string;
      export const DEFAULT_TIMEOUT: number = 5000;
      function internalHelper(): void {
        void readFile;
        void Subject;
      }

      export class UserService {
        readonly scope: string = 'users';
        #secretKey = 'hidden';
        private checkSecret(): boolean { return true; }
        protected audit(): void {}
        async findById(id: UserId): Promise<User | null> {
          internalHelper();
          void normalizeId(id);
          return null;
        }
      }

      export type { TokenClaims };
    `;

    const all = inspectTypeScriptSymbols('src/user.service.ts', code);
    const exported = all.filter((s) => s.exported);

    expect(exported.map((s) => s.signature)).toEqual([
      'interface User { id: string; email?: string; verify(token: string): boolean }',
      'type UserId',
      'const DEFAULT_TIMEOUT: number',
      'class UserService { scope: string; findById(id: UserId): Promise<User | null> }',
    ]);
    expect(all.some((s) => s.name === 'internalHelper' && !s.exported)).toBe(true);

    const internalImports = extractInternalModuleImports('src/user.service.ts', code, [
      '@org/*',
    ]);
    expect(internalImports).toEqual(['./id-utils', '@org/auth-domain']);
  });
});