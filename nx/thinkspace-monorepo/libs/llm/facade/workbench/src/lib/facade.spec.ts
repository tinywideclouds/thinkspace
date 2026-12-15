import { describe, it, expect } from 'vitest';
import { WorkbenchRestFacade } from './facade';

describe('WorkbenchRestFacade', () => {
  it('parses WorkbenchStatus (including ProposalStatus enum), WorkbenchTree (protojson int64 strings), FilePreview, and CandidateDiffResponse', () => {
    const status = WorkbenchRestFacade.parseWorkbenchStatus({
      baseBranch: 'main',
      currentRef: 'candidate/cand-1',
      isPreview: true,
      previewCandidateId: 'cand-1',
      branches: ['main'],
      activeCandidates: ['cand-1'],
      proposals: [
        {
          candidateId: 'cand-0',
          status: 'PROPOSAL_STATUS_ACCEPTED',
          commitSha: 'abc123',
          message: 'Merged',
        },
      ],
    });
    expect(status.isPreview).toBe(true);
    expect(status.proposals?.[0].status).toBe('accepted');

    const entries = WorkbenchRestFacade.parseWorkbenchTree({
      ref: 'main',
      entries: [
        { path: 'sumerian/part-1.md', name: 'part-1.md', isDir: false, sizeBytes: '4096' },
      ],
    });
    expect(entries).toEqual([
      {
        path: 'sumerian/part-1.md',
        name: 'part-1.md',
        isDir: false,
        sizeBytes: 4096,
        ref: 'main',
      },
    ]);

    const preview = WorkbenchRestFacade.parseFilePreview({
      path: 'sumerian/part-1.md',
      ref: 'main',
      content: '# Shuruppak',
      sizeBytes: '11',
      language: 'markdown',
    });
    expect(preview.sizeBytes).toBe(11);

    const diff = WorkbenchRestFacade.parseCandidateDiff({
      candidateId: 'cand-1',
      baseBranch: 'main',
      diff: '+line',
      files: [
        {
          path: 'sumerian/part-1.md',
          oldPath: 'draft.md',
          status: 'FILE_CHANGE_STATUS_RENAMED',
          additions: 5,
        },
      ],
    });
    expect(diff.files[0].oldPath).toBe('draft.md');
    expect(diff.files[0].status).toBe('renamed');
  });
});