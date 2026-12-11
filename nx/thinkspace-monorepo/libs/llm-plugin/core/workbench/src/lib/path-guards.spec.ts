import { describe, it, expect } from 'vitest';
import {
  assertAgentWritablePath,
  isFrozenDependencyFile,
  isIgnoredWorkbenchPath,
  sanitizeRelativePath,
  validateIdentifierSegment,
} from './path-guards';

describe('path-guards', () => {
  describe('sanitizeRelativePath', () => {
    it('normalizes backslashes, leading ./, trailing slashes, and backticks', () => {
      expect(sanitizeRelativePath('`./src\\app//user.service.ts/`')).toBe(
        'src/app/user.service.ts',
      );
    });

    it('rejects empty, root, absolute, and traversal paths', () => {
      expect(() => sanitizeRelativePath('')).toThrow(/Invalid empty/);
      expect(() => sanitizeRelativePath('.')).toThrow(/Invalid empty/);
      expect(() => sanitizeRelativePath('/etc/passwd')).toThrow(/Absolute file paths/);
      expect(() => sanitizeRelativePath('C:\\Windows\\win.ini')).toThrow(/Absolute file paths/);
      expect(() => sanitizeRelativePath('../outside.ts')).toThrow(/escaping workbench/);
      expect(() => sanitizeRelativePath('src/../../outside.ts')).toThrow(/escaping workbench/);
    });

    it('rejects writes inside .git and node_modules', () => {
      expect(() => sanitizeRelativePath('.git/hooks/pre-commit')).toThrow(/protected directory/);
      expect(() => sanitizeRelativePath('node_modules/pkg/index.js')).toThrow(
        /protected directory/,
      );
    });
  });

  describe('validateIdentifierSegment', () => {
    it('accepts clean single-segment identifiers and rejects hidden or path-separating values', () => {
      expect(validateIdentifierSegment(' ts-space-1 ', 'space_id')).toBe('ts-space-1');
      expect(() => validateIdentifierSegment('', 'space_id')).toThrow(/Invalid space_id/);
      expect(() => validateIdentifierSegment('.hidden', 'space_id')).toThrow(/Invalid space_id/);
      expect(() => validateIdentifierSegment('a/b', 'space_id')).toThrow(/Invalid space_id/);
      expect(() => validateIdentifierSegment('a\\b', 'sandbox_id')).toThrow(/Invalid sandbox_id/);
    });
  });

  describe('isIgnoredWorkbenchPath', () => {
    it('ignores build caches, git metadata, node_modules, and hidden ancestor folders', () => {
      expect(isIgnoredWorkbenchPath('')).toBe(true);
      expect(isIgnoredWorkbenchPath('.')).toBe(true);
      expect(isIgnoredWorkbenchPath('node_modules/rxjs/index.js')).toBe(true);
      expect(isIgnoredWorkbenchPath('.nx/cache/run.json')).toBe(true);
      expect(isIgnoredWorkbenchPath('.angular/cache/v22/data')).toBe(true);
      expect(isIgnoredWorkbenchPath('dist/apps/api/main.js')).toBe(true);
      expect(isIgnoredWorkbenchPath('.secret-dir/key.ts')).toBe(true);
    });

    it('allows normal source files and top-level config files', () => {
      expect(isIgnoredWorkbenchPath('src/index.ts')).toBe(false);
      expect(isIgnoredWorkbenchPath('libs/core/src/lib/util.ts')).toBe(false);
      expect(isIgnoredWorkbenchPath('tsconfig.base.json')).toBe(false);
    });
  });

  describe('isFrozenDependencyFile & assertAgentWritablePath', () => {
    it('identifies package manifests, lockfiles, nx.json, and eslint configs as frozen', () => {
      expect(isFrozenDependencyFile('package.json')).toBe(true);
      expect(isFrozenDependencyFile('libs/ui/package.json')).toBe(true);
      expect(isFrozenDependencyFile('package-lock.json')).toBe(true);
      expect(isFrozenDependencyFile('pnpm-lock.yaml')).toBe(true);
      expect(isFrozenDependencyFile('yarn.lock')).toBe(true);
      expect(isFrozenDependencyFile('nx.json')).toBe(true);
      expect(isFrozenDependencyFile('eslint.config.mjs')).toBe(true);
      expect(isFrozenDependencyFile('src/app.ts')).toBe(false);
    });

    it('blocks frozen dependency files unless allowDependencyWrites is explicitly true', () => {
      expect(() => assertAgentWritablePath('package.json')).toThrow(/locked against agent edits/);
      expect(
        assertAgentWritablePath('package.json', { allowDependencyWrites: true }),
      ).toBe('package.json');
    });

    it('enforces challengeMode file suffix and lockedChallengePaths during worker repair', () => {
      expect(() =>
        assertAgentWritablePath('src/math.ts', {
          challengeMode: true,
          challengeSuffix: '.adversarial.spec.ts',
        }),
      ).toThrow(/may ONLY write/);

      expect(
        assertAgentWritablePath('src/math.adversarial.spec.ts', {
          challengeMode: true,
          challengeSuffix: '.adversarial.spec.ts',
        }),
      ).toBe('src/math.adversarial.spec.ts');

      expect(() =>
        assertAgentWritablePath('src/math.adversarial.spec.ts', {
          challengeMode: false,
          challengeSuffix: '.adversarial.spec.ts',
          lockedChallengePaths: ['src/math.adversarial.spec.ts'],
        }),
      ).toThrow(/locked adversarial test/);

      expect(
        assertAgentWritablePath('src/math.spec.ts', {
          challengeMode: false,
          challengeSuffix: '.adversarial.spec.ts',
          lockedChallengePaths: ['src/math.adversarial.spec.ts'],
        }),
      ).toBe('src/math.spec.ts');
    });
  });
});