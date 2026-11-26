import { describe, it, expect } from 'vitest';
import { ChangeBlock } from './change-block.model';
import {
  blocksToNewLineRanges,
  blocksToOldLineRanges,
  reconstructOldLines,
} from './change-ranges';

describe('change-ranges workbench scenarios', () => {
  it('highlights changed sections in the new file view and forwards optional caller metadata', () => {
    const blocks: ChangeBlock[] = [
      {
        kind: 'replaced',
        oldStart: 12,
        oldCount: 2,
        newStart: 12,
        newCount: 3,
        oldLines: ['  resolveRef(): string {', "    return 'main';"],
        newLines: ['  resolveRef(): string {', '    return this.selectedRef() || this.branch();'],
      },
      {
        kind: 'added',
        oldStart: 16,
        oldCount: 0,
        newStart: 18,
        newCount: 4,
        oldLines: [],
        newLines: ['  reset(): void {', '    this.selectedRef.set(null);', '  }'],
      },
    ];

    const newViewRanges = blocksToNewLineRanges(blocks, {
      label: 'rev-19',
      sourceRef: 'feature/split-view',
    });

    expect(newViewRanges).toEqual([
      {
        startLine: 12,
        endLine: 14,
        kind: 'replaced',
        label: 'rev-19',
        sourceRef: 'feature/split-view',
      },
      {
        startLine: 18,
        endLine: 21,
        kind: 'added',
        label: 'rev-19',
        sourceRef: 'feature/split-view',
      },
    ]);
  });

  it('reconstructs the prior file and old-side ranges when switching to a split view', () => {
    const newFile = [
      'export class WorkbenchPanel {',
      '  readonly mode = "split";',
      '  readonly selectedPath = "src/app.ts";',
      '  readonly debugBanner = true;',
      '  close(): void {}',
      '}',
    ].join('\n');

    const blocks: ChangeBlock[] = [
      {
        kind: 'replaced',
        oldStart: 2,
        oldCount: 1,
        newStart: 2,
        newCount: 1,
        oldLines: ['  readonly mode = "view";'],
        newLines: ['  readonly mode = "split";'],
      },
      {
        kind: 'added',
        oldStart: 4,
        oldCount: 0,
        newStart: 4,
        newCount: 1,
        oldLines: [],
        newLines: ['  readonly debugBanner = true;'],
      },
    ];

    expect(reconstructOldLines(newFile, blocks)).toEqual([
      'export class WorkbenchPanel {',
      '  readonly mode = "view";',
      '  readonly selectedPath = "src/app.ts";',
      '  close(): void {}',
      '}',
    ]);

    expect(blocksToOldLineRanges(blocks)).toEqual([
      { startLine: 2, endLine: 2, kind: 'replaced' },
      { startLine: 4, endLine: 4, kind: 'added' },
    ]);
  });
});