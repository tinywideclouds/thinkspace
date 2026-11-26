import { describe, it, expect } from 'vitest';
import {
  extractAttemptPrefix,
  hasStructuredTrace,
  parseVerificationTrace,
  summarizeTraceOrInstruction,
} from './trace';

describe('trace utilities', () => {
  it('detects structured verification steps across both bracket formats and extracts attempt prefixes', () => {
    const inlineColon = '[Attempt 2] [VERIFY: go test ./...] FAILED\n--- FAIL: TestAuth (0.01s)';
    expect(extractAttemptPrefix(inlineColon)).toBe('[Attempt 2] ');
    expect(hasStructuredTrace(inlineColon)).toBe(true);

    const ciVerifierFmt = 'verification failed:\n[VERIFY] (src) go build ./...: FAILED\nsrc/main.go:4: syntax error';
    expect(hasStructuredTrace(ciVerifierFmt)).toBe(true);

    expect(hasStructuredTrace('Plain single-line message')).toBe(false);
    expect(extractAttemptPrefix('No attempt prefix')).toBe('');
  });

  it('parses structured trace steps, multi-line command output, best-effort flags, and leading system errors', () => {
    const trace = [
      'Patch warning before verification',
      '[Attempt 2] [VERIFY: go build ./...] SUCCESS',
      'build ok',
      '[LINT BEST_EFFORT: golangci-lint run] FAILED',
      'unused var x',
      'line 14: deadcode',
      '[PRE-VERIFY] go vet ./...: FAILED',
      'vet warning',
    ].join('\n');

    expect(parseVerificationTrace(trace)).toEqual([
      {
        type: 'SYSTEM',
        command: 'trace',
        status: 'FAILED',
        output: 'Patch warning before verification',
        isBestEffort: false,
      },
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
        output: 'unused var x\nline 14: deadcode',
        isBestEffort: true,
      },
      {
        type: 'PRE-VERIFY',
        command: 'go vet ./...',
        status: 'FAILED',
        output: 'vet warning',
        isBestEffort: true,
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