import { ChangeBlock, LineHighlightRange } from './change-block.model';

export interface ChangeLineMeta {
  candidateId?: string;
  agentId?: string;
  accepted?: boolean;
}

/**
 * Maps structured ChangeBlocks onto inclusive 1-based line ranges for the target (new) view.
 * Zero-line insertions/deletions anchor to at least a single line so UI gutters have a target.
 */
export function blocksToNewLineRanges(
  blocks: ChangeBlock[],
  meta?: ChangeLineMeta
): LineHighlightRange[] {
  return blocks.map((block) => {
    const startLine = Math.max(1, block.newStart);
    const span = Math.max(1, block.newCount);
    return {
      startLine,
      endLine: startLine + span - 1,
      kind: block.kind,
      ...meta,
    };
  });
}

/**
 * Maps structured ChangeBlocks onto inclusive 1-based line ranges for the baseline (old) view.
 */
export function blocksToOldLineRanges(
  blocks: ChangeBlock[],
  meta?: ChangeLineMeta
): LineHighlightRange[] {
  return blocks.map((block) => {
    const startLine = Math.max(1, block.oldStart);
    const span = Math.max(1, block.oldCount);
    return {
      startLine,
      endLine: startLine + span - 1,
      kind: block.kind,
      ...meta,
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

  const sorted = [...blocks].sort((a, b) => b.newStart - a.newStart);

  for (const block of sorted) {
    const startIdx = Math.max(0, block.newStart - 1);
    const newSpan = Math.max(0, block.newCount);
    const replacement = block.oldLines ?? [];
    lines.splice(startIdx, newSpan, ...replacement);
  }

  return lines;
}