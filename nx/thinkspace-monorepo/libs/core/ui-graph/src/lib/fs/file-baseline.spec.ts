import { describe, it, expect } from 'vitest';
import { resolveParentBaselineRef } from './file-baseline';

describe('resolveParentBaselineRef', () => {
  it('appends ~1 for candidate/ and proposal- refs', () => {
    expect(resolveParentBaselineRef({ ref: 'candidate/cand-1' })).toBe('candidate/cand-1~1');
    expect(resolveParentBaselineRef({ ref: 'proposal-cand-9' })).toBe('proposal-cand-9~1');
  });

  it('normalizes bare candidateId when ref is empty and falls back to baseRef/fallbackBranch otherwise', () => {
    expect(resolveParentBaselineRef({ ref: '', candidateId: 'cand-42' })).toBe(
      'candidate/cand-42~1',
    );
    expect(resolveParentBaselineRef({ ref: 'main', baseRef: 'develop' })).toBe('develop');
    expect(resolveParentBaselineRef({ ref: 'main' }, 'trunk')).toBe('trunk');
  });
});