import { ChangeBlock, LineHighlightRange } from './change-block.model';

/**
 * Maps structured ChangeBlocks onto inclusive 1-based line ranges for the target (new) view.
 * Zero-line insertions/deletions anchor to at least a single line so UI gutters have a target.
 */
export function blocksToNewLineRanges<TMeta extends object = Record<string, never>>(
  blocks: ChangeBlock[],
  meta?: TMeta
): Array<LineHighlightRange & TMeta> {
  return blocks.map((block) => {
    const startLine = Math.max(1, block.newStart);
    const span = Math.max(1, block.newCount);
    return {
      ...(meta ?? ({} as TMeta)),
      startLine,
      endLine: startLine + span - 1,
      kind: block.kind,
    };
  });
}

/**
 * Maps structured ChangeBlocks onto inclusive 1-based line ranges for the baseline (old) view.
 */
export function blocksToOldLineRanges<TMeta extends object = Record<string, never>>(
  blocks: ChangeBlock[],
  meta?: TMeta
): Array<LineHighlightRange & TMeta> {
  return blocks.map((block) => {
    const startLine = Math.max(1, block.oldStart);
    const span = Math.max(1, block.oldCount);
    return {
      ...(meta ?? ({} as TMeta)),
      startLine,
      endLine: startLine + span - 1,
      kind: block.kind,
    };
  });
}

/**
 * Reconstructs baseline lines from target lines and ChangeBlocks when oldLines are provided
 * or computable in-place, walking from highest line index downward to avoid index shift.
 */
export function reconstructOldLines(newContent: string, blocks: ChangeBlock[]): string[] {
  const normalized = newContent.replace(/\r\n/g, '\n');
  const lines = normalized.length === 0 ? [] : normalized.split('\n');
  if (lines.length > 0 && lines[lines.length - 1] === '') {
    lines.pop();
  }

  const sorted = [...blocks].sort(
    (a, b) => b.newStart - a.newStart || b.oldStart - a.oldStart
  );

  for (const block of sorted) {
    const startIdx = Math.max(0, block.newStart - 1);
    const newSpan = Math.max(0, block.newCount);
    const replacement = block.oldLines ?? [];
    lines.splice(startIdx, newSpan, ...replacement);
  }

  return lines;
}