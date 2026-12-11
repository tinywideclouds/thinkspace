import { describe, it, expect } from 'vitest';
import { estimateTextTokens } from './types';

describe('types', () => {
  describe('estimateTextTokens', () => {
    it('returns 0 for empty input', () => {
      expect(estimateTextTokens('')).toBe(0);
    });

    it('estimates at least 1 token for short ASCII strings', () => {
      expect(estimateTextTokens('a')).toBe(1);
      expect(estimateTextTokens('abcd')).toBe(1);
      expect(estimateTextTokens('abcde')).toBe(2);
    });

    it('measures UTF-8 byte length rather than UTF-16 code units for multibyte text', () => {
      // '🚀' is 4 UTF-8 bytes -> ceil(4 / 4) = 1; '🚀🚀' is 8 UTF-8 bytes -> 2
      expect(estimateTextTokens('🚀')).toBe(1);
      expect(estimateTextTokens('🚀🚀')).toBe(2);
    });
  });
});