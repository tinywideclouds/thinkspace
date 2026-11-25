import { describe, it, expect } from 'vitest';
import {
  extractAttemptPrefix,
  hasStructuredTrace,
  parseVerificationTrace,
  summarizeTraceOrInstruction,
} from './trace';

describe('trace utilities', () => {
  it('detects structured verification steps and extracts attempt prefixes', () => {
    const raw = '[Attempt 2] [VERIFY: go test ./...] FAILED\n--- FAIL: TestAuth (0.01s)';
    expect(extractAttemptPrefix(raw)).toBe('[Attempt 2] ');
    expect(hasStructuredTrace(raw)).toBe(true);
    expect(hasStructuredTrace('Plain single-line message')).toBe(false);
    expect(extractAttemptPrefix('No attempt prefix')).toBe('');
  });

  it('parses structured trace steps including best-effort flags and fallback system lines', () => {
    const trace = [
      '[VERIFY: go build ./...] SUCCESS',
      'build ok',
      '[LINT BEST_EFFORT: golangci-lint run] FAILED',
      'unused var x',
      'Trailing unprefixed error',
    ].join('\n');

    expect(parseVerificationTrace(trace)).toEqual([
      {
        type: 'VERIFY',
        command: 'go build ./...',
        status: 'SUCCESS',
        output: 'build ok',
        isBestEffort: false,
      },
      {
        type: 'LINT',
        command: 'golangci-lint run',
        status: 'FAILED',
        output: 'unused var x',
        isBestEffort: true,
      },
      {
        type: 'SYSTEM',
        command: 'trace',
        status: 'FAILED',
        output: 'Trailing unprefixed error',
        isBestEffort: false,
      },
    ]);
    expect(parseVerificationTrace('   ')).toEqual([]);
  });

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