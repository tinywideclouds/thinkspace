import { describe, it, expect } from 'vitest';
import {
  normalizeCandidateId,
  parseGateCandidateIds,
  resolveParentBaselineRef,
} from './candidates';

describe('candidates utilities', () => {
  it('normalizes candidate IDs across refs/heads, refs/tags, candidate/, and proposal- prefixes', () => {
    expect(normalizeCandidateId('candidate/cand-1')).toBe('cand-1');
    expect(normalizeCandidateId('proposal-cand-2')).toBe('cand-2');
    expect(normalizeCandidateId('refs/heads/candidate/cand-3')).toBe('cand-3');
    expect(normalizeCandidateId('refs/tags/proposal-cand-4')).toBe('cand-4');
  });

  it('parses deduplicated gate candidate_ids metadata', () => {
    expect(
      parseGateCandidateIds({
        candidate_ids: 'candidate/cand-1, proposal-cand-2, cand-1',
      })
    ).toEqual(['cand-1', 'cand-2']);
    expect(parseGateCandidateIds(undefined)).toEqual([]);
  });

  it('resolves parent baseline refs for candidate/proposal branches and falls back cleanly', () => {
    expect(resolveParentBaselineRef({ ref: 'candidate/cand-1' })).toBe('candidate/cand-1~1');
    expect(resolveParentBaselineRef({ ref: 'proposal-cand-9' })).toBe('proposal-cand-9~1');
    expect(resolveParentBaselineRef({ ref: '', candidateId: 'cand-42' })).toBe(
      'candidate/cand-42~1'
    );
    expect(resolveParentBaselineRef({ ref: 'main', baseRef: 'develop' })).toBe('develop');
    expect(resolveParentBaselineRef({ ref: 'main' }, 'trunk')).toBe('trunk');
  });
});