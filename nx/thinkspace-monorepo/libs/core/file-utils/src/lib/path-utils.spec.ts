import { describe, it, expect } from 'vitest';
import { normalizeRelativePath } from './path-utils';

describe('normalizeRelativePath', () => {
  it('normalizes slashes, strips leading ./, and collapses "." to empty string', () => {
    expect(normalizeRelativePath('  ./src\\internal//handler.go ')).toBe(
      'src/internal/handler.go'
    );
    expect(normalizeRelativePath('.')).toBe('');
    expect(normalizeRelativePath('   ')).toBe('');
  });
});