import { describe, it, expect } from 'vitest';
import { safeParseInstant, safeParseOptionalInstant } from './time';

describe('time utilities', () => {
  it('parses valid ISO instants and falls back safely on empty or invalid strings', () => {
    expect(safeParseInstant('2026-11-27T18:30:00Z').toString()).toBe('2026-11-27T18:30:00Z');
    expect(safeParseInstant('').toString()).toBe('2026-10-23T12:00:00Z');
    expect(safeParseInstant('not-a-timestamp').toString()).toBe('2026-10-23T12:00:00Z');
  });

  it('returns null for unset or malformed optional deadlines', () => {
    expect(safeParseOptionalInstant('2026-11-27T18:30:00Z')?.toString()).toBe(
      '2026-11-27T18:30:00Z'
    );
    expect(safeParseOptionalInstant('')).toBeNull();
    expect(safeParseOptionalInstant('corrupt-deadline')).toBeNull();
  });
});