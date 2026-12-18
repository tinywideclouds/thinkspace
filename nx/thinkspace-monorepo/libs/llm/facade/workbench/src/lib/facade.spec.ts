import { describe, it, expect } from 'vitest';
import { WorkbenchRestFacade } from './facade';

describe('WorkbenchRestFacade', () => {
  it('parses SourceRootList, builds Create/Update SourceRoot bodies, and parses WorkbenchStatus, WorkbenchTree, FilePreview, and CandidateDiffResponse with sourceRoot', () => {
    const roots = WorkbenchRestFacade.parseSourceRootList({
      roots: [
        { id: 'main', name: 'Main', runtime: 'RUNTIME_KIND_LOCAL', thinkStates: ['golang'] },
        {
          id: 'ng-ui',
          name: 'Angular Frontend',
          runtime: 'RUNTIME_KIND_CONTAINER',
          repoUrl: 'https://github.com/org/ng-ui.git',
          defaultBranch: 'main',
          thinkStates: ['typescript'],
        },
      ],
    });
    expect(roots).toEqual([
      { id: 'main', name: 'Main', runtime: 'local', thinkStates: ['golang'] },
      {
        id: 'ng-ui',
        name: 'Angular Frontend',
        runtime: 'container',
        repoUrl: 'https://github.com/org/ng-ui.git',
        defaultBranch: 'main',
        thinkStates: ['typescript'],
      },
    ]);

    expect(
      WorkbenchRestFacade.buildCreateSourceRootBody({
        id: 'ng-ui',
        name: 'Angular Frontend',
        runtime: 'container',
        thinkStates: ['typescript'],
      })
    ).toMatchObject({
      id: 'ng-ui',
      name: 'Angular Frontend',
      runtime: 'RUNTIME_KIND_CONTAINER',
      thinkStates: ['typescript'],
    });

    expect(
      WorkbenchRestFacade.buildUpdateSourceRootBody({
        runtime: 'local',
        thinkStates: ['typescript', 'angular'],
        replaceThinkStates: true,
      })
    ).toMatchObject({
      runtime: 'RUNTIME_KIND_LOCAL',
      thinkStates: ['typescript', 'angular'],
      replaceThinkStates: true,
    });

    const status = WorkbenchRestFacade.parseWorkbenchStatus({
      sourceRoot: 'ng-ui',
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
    expect(status.sourceRoot).toBe('ng-ui');
    expect(status.isPreview).toBe(true);
    expect(status.proposals?.[0].status).toBe('accepted');

    const entries = WorkbenchRestFacade.parseWorkbenchTree({
      sourceRoot: 'ng-ui',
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
        sourceRoot: 'ng-ui',
      },
    ]);

    const preview = WorkbenchRestFacade.parseFilePreview({
      sourceRoot: 'ng-ui',
      path: 'sumerian/part-1.md',
      ref: 'main',
      content: '# Shuruppak',
      sizeBytes: '11',
      language: 'markdown',
    });
    expect(preview.sourceRoot).toBe('ng-ui');
    expect(preview.sizeBytes).toBe(11);

    const diff = WorkbenchRestFacade.parseCandidateDiff({
      sourceRoot: 'ng-ui',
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
    expect(diff.sourceRoot).toBe('ng-ui');
    expect(diff.files[0].oldPath).toBe('draft.md');
    expect(diff.files[0].status).toBe('renamed');
  });
});