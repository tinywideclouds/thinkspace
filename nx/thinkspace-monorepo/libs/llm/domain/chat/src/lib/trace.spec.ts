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

    const ciVerifierFmt =
      'verification failed:\n[VERIFY] (src) go build ./...: FAILED\nsrc/main.go:4: syntax error';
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

  it('skips diff/hunk headers, falls back to instruction, and truncates at 160 chars', () => {
    const trace = [
      'diff --git a/src/a.go b/src/a.go',
      '@@ -28,3 +28,5 @@',
      'Wired refactoredFiles signal to subgraph items',
    ].join('\n');

    expect(summarizeTraceOrInstruction(trace, 'Fallback')).toBe(
      'Wired refactoredFiles signal to subgraph items'
    );
    expect(summarizeTraceOrInstruction('   ', '  Add ref state  ')).toBe('Add ref state');
    expect(summarizeTraceOrInstruction('x'.repeat(220))).toHaveLength(160);
    expect(summarizeTraceOrInstruction(null, undefined)).toBeUndefined();
  });
});