import { describe, it, expect } from 'vitest';
import { summarizeTraceOrInstruction } from './trace-summary';

describe('summarizeTraceOrInstruction', () => {
  it('skips diff and hunk headers and returns the first clean trace line', () => {
    const trace = [
      'diff --git a/libs/llm/state/chat/src/lib/flow.store.ts b/libs/llm/state/chat/src/lib/flow.store.ts',
      '@@ -28,3 +28,5 @@',
      'Wired refactoredFiles signal to subgraph items',
      'All unit tests green',
    ].join('\n');

    expect(summarizeTraceOrInstruction(trace, 'Fallback instruction')).toBe(
      'Wired refactoredFiles signal to subgraph items'
    );
  });

  it('falls back to trimmed instruction when trace is empty or only headers', () => {
    expect(summarizeTraceOrInstruction('   \n  ', '  Add WorkbenchService ref state  ')).toBe(
      'Add WorkbenchService ref state'
    );
    expect(summarizeTraceOrInstruction('diff --git a/x b/x\n@@ -1 +1 @@', '  Inspect file  ')).toBe(
      'Inspect file'
    );
  });

  it('truncates long summaries at 160 characters and returns undefined when empty', () => {
    const longMsg = 'x'.repeat(220);
    expect(summarizeTraceOrInstruction(longMsg)).toHaveLength(160);
    expect(summarizeTraceOrInstruction(null, undefined)).toBeUndefined();
    expect(summarizeTraceOrInstruction('', '   ')).toBeUndefined();
  });
});