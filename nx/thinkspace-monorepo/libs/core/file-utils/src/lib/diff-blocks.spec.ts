import { describe, it, expect } from 'vitest';
import {
  diffTextToChangeBlocks,
  countBlockStats,
  createFileChangeRecord,
  parseUnifiedDiffFiles,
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

    const addedOnly = [
      '@@ -1,0 +2,4 @@',
      '+export interface RefState {',
      '+  active: string;',
      '+  base: string;',
      '+}',
    ].join('\n');
    const blocks = diffTextToChangeBlocks(addedOnly);
    expect(blocks).toHaveLength(1);
    expect(blocks[0].kind).toBe('added');
    expect(blocks[0].newStart).toBe(2);
    expect(blocks[0].newCount).toBe(4);
  });

  it('derives status, additions, deletions, and supports pointer-manifest overrides in createFileChangeRecord', () => {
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
      path: 'libs/core/file-utils/src/index.ts',
      blocks,
    });

    expect(addedRecord).toEqual({
      path: 'libs/core/file-utils/src/index.ts',
      oldPath: undefined,
      status: 'added',
      blocks,
      additions: 3,
      deletions: 0,
    });
    expect(countBlockStats(blocks)).toEqual({ additions: 3, deletions: 0 });

    const pointerOnlyRecord = createFileChangeRecord({
      path: 'src/server.go',
      status: 'modified',
      blocks: [],
      additions: 12,
      deletions: 4,
    });
    expect(pointerOnlyRecord.status).toBe('modified');
    expect(pointerOnlyRecord.additions).toBe(12);
    expect(pointerOnlyRecord.deletions).toBe(4);

    const renamedRecord = createFileChangeRecord({
      path: 'libs/core/file-utils/src/lib/diff-blocks.ts',
      oldPath: 'libs/core/file-utils/src/lib/old-diff.ts',
      blocks,
    });
    expect(renamedRecord.status).toBe('renamed');
    expect(renamedRecord.oldPath).toBe('libs/core/file-utils/src/lib/old-diff.ts');
  });

  it('splits multi-file and multi-repo unified diffs via parseUnifiedDiffFiles', () => {
    expect(parseUnifiedDiffFiles('   ')).toEqual([]);

    const multiRepoDiff = [
      '=== Repository: angular-view (no file diff) ===',
      '',
      '=== Repository: go-server ===',
      'diff --git a/src/new.go b/src/new.go',
      'new file mode 100644',
      '--- /dev/null',
      '+++ b/src/new.go',
      '@@ -0,0 +1,2 @@',
      '+package main',
      '+func New() {}',
      'diff --git a/src/main.go b/src/main.go',
      '--- a/src/main.go',
      '+++ b/src/main.go',
      '@@ -1,2 +1,3 @@',
      ' package main',
      '-func oldCall() {}',
      '+func newCall() {}',
      '+func extraCall() {}',
      'diff --git a/src/old_name.go b/src/new_name.go',
      'similarity index 100%',
      'rename from src/old_name.go',
      'rename to src/new_name.go',
    ].join('\n');

    const files = parseUnifiedDiffFiles(multiRepoDiff);
    expect(files).toHaveLength(3);

    expect(files[0].path).toBe('go-server/src/new.go');
    expect(files[0].status).toBe('added');
    expect(files[0].additions).toBe(2);
    expect(files[0].deletions).toBe(0);

    expect(files[1].path).toBe('go-server/src/main.go');
    expect(files[1].status).toBe('modified');
    expect(files[1].additions).toBe(2);
    expect(files[1].deletions).toBe(1);
    expect(files[1].blocks).toHaveLength(1);
    expect(files[1].blocks[0].kind).toBe('replaced');

    expect(files[2].path).toBe('go-server/src/new_name.go');
    expect(files[2].oldPath).toBe('go-server/src/old_name.go');
    expect(files[2].status).toBe('renamed');
    expect(files[2].blocks).toEqual([]);
  });
});