import { describe, it, expect } from 'vitest';
import {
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

  it('extracts exported and internal symbols while omitting private class methods', () => {
    const code = `
      export interface User { id: string; }
      export type UserId = string;
      export const DEFAULT_TIMEOUT: number = 5000;
      function internalHelper(): void {}

      export class UserService {
        #secretKey = 'hidden';
        private checkSecret(): boolean { return true; }
        protected audit(): void {}
        async findById(id: UserId): Promise<User | null> {
          internalHelper();
          return null;
        }
      }
    `;

    const all = inspectTypeScriptSymbols('src/user.service.ts', code);
    const exported = all.filter((s) => s.exported);

    expect(exported.map((s) => s.signature)).toEqual([
      'interface User',
      'type UserId',
      'const DEFAULT_TIMEOUT: number',
      'class UserService { findById(id: UserId): Promise<User | null> }',
    ]);
    expect(all.some((s) => s.name === 'internalHelper' && !s.exported)).toBe(true);
  });
});