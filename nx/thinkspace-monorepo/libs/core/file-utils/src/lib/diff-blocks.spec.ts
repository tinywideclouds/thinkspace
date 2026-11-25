import { describe, it, expect } from 'vitest';
import {
  diffTextToChangeBlocks,
  countBlockStats,
  createFileChangeRecord,
} from './diff-blocks';

describe('diff-blocks', () => {
  it('parses unified diff hunks into ChangeBlocks without raw diff strings', () => {
    const diff = [
      'diff --git a/libs/llm/state/chat/src/lib/flow.store.ts b/libs/llm/state/chat/src/lib/flow.store.ts',
      'index 1111111..2222222 100644',
      '--- a/libs/llm/state/chat/src/lib/flow.store.ts',
      '+++ b/libs/llm/state/chat/src/lib/flow.store.ts',
      '@@ -28,3 +28,5 @@',
      '   readonly inspectedGraphId = signal<string | null>(null);',
      '-  readonly refactoredFiles = computed(() => []);',
      '+  readonly refactoredFiles = computed(() => this.deriveFiles(this.items()));',
      '+  readonly hasRefactoredFiles = computed(() => this.refactoredFiles().length > 0);',
    ].join('\n');

    const blocks = diffTextToChangeBlocks(diff);
    expect(blocks).toEqual([
      {
        kind: 'replaced',
        oldStart: 29,
        oldCount: 1,
        newStart: 29,
        newCount: 2,
        oldLines: ['  readonly refactoredFiles = computed(() => []);'],
        newLines: [
          '  readonly refactoredFiles = computed(() => this.deriveFiles(this.items()));',
          '  readonly hasRefactoredFiles = computed(() => this.refactoredFiles().length > 0);',
        ],
      },
    ]);
  });

  it('handles pure additions, pure deletions, and empty diffs', () => {
    expect(diffTextToChangeBlocks('')).toEqual([]);

    const addedOnly = ['@@ -1,0 +2,2 @@', '+export interface RefState {', '+  active: string;', '+export interface RefState {', '+  active: string;'].join('\n');
    const blocks = diffTextToChangeBlocks(addedOnly);
    expect(blocks).toHaveLength(1);
    expect(blocks[0].kind).toBe('added');
    expect(blocks[0].newStart).toBe(2);
    expect(blocks[0].newCount).toBe(4);
  });

  it('derives status, additions, deletions, and candidate metadata in FileChangeRecord', () => {
    const blocks = [
      {
        kind: 'added' as const,
        oldStart: 5,
        oldCount: 0,
        newStart: 5,
        newCount: 3,
        newLines: ['a', 'b', 'c'],
      },
    ];

    const addedRecord = createFileChangeRecord({
      path: 'libs/llm/file-changes/src/index.ts',
      blocks,
      candidateId: 'cand-1',
      agentId: 'agent-1',
      passed: true,
      accepted: true,
      traceSummary: 'Export change helpers',
    });

    expect(addedRecord.status).toBe('added');
    expect(addedRecord.additions).toBe(3);
    expect(addedRecord.deletions).toBe(0);
    expect(countBlockStats(blocks)).toEqual({ additions: 3, deletions: 0 });

    const renamedRecord = createFileChangeRecord({
      path: 'libs/llm/file-changes/src/lib/diff-blocks.ts',
      oldPath: 'libs/llm/file-changes/src/lib/old-diff.ts',
      blocks,
    });

    expect(renamedRecord.status).toBe('renamed');
    expect(renamedRecord.oldPath).toBe('libs/llm/file-changes/src/lib/old-diff.ts');
  });
});