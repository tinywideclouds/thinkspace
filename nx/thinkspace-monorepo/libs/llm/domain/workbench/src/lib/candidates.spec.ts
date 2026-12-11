import { describe, it, expect } from 'vitest';
import {
  normalizeCandidateId,
  parseGateCandidateIds,
  resolveParentBaselineRef,
} from './candidates';
import { hydrateCandidateDiffRecords } from './models';

describe('llm-domain-workbench utilities', () => {
  it('normalizes candidate IDs, gate metadata, and baseline refs', () => {
    expect(normalizeCandidateId('candidate/cand-1')).toBe('cand-1');
    expect(normalizeCandidateId('proposal-cand-2')).toBe('cand-2');
    expect(parseGateCandidateIds({ candidate_ids: 'candidate/c1, c2, c1' })).toEqual(['c1', 'c2']);
    expect(resolveParentBaselineRef({ ref: 'candidate/cand-1' })).toBe('candidate/cand-1~1');
    expect(resolveParentBaselineRef({ ref: '', candidateId: 'cand-9' })).toBe('candidate/cand-9~1');
    expect(resolveParentBaselineRef({ ref: 'main', baseRef: 'develop' })).toBe('develop');
  });

  it('hydrates FileChangeRecords from CandidateDiffResult', () => {
    const records = hydrateCandidateDiffRecords({
      candidateId: 'cand-1',
      baseBranch: 'main',
      diff: [
        'diff --git a/src/a.go b/src/a.go',
        'new file mode 100644',
        '--- /dev/null',
        '+++ b/src/a.go',
        '@@ -0,0 +1,1 @@',
        '+package a',
      ].join('\n'),
      files: [{ path: 'src/a.go', status: 'added', additions: 1, deletions: 0 }],
    });
    expect(records).toHaveLength(1);
    expect(records[0].blocks[0].kind).toBe('added');
  });
});