export interface TraceStep {
  type: string;
  command: string;
  status: string;
  output: string;
  isBestEffort: boolean;
}

const ATTEMPT_PREFIX_REGEX = /^(\[Attempt\s+\d+\]\s*)/i;

// Matches `[VERIFY: go test ./...] FAILED` and `[LINT BEST_EFFORT: cmd] OK`
const COLON_INSIDE_HEADER_REGEX =
  /^\[(SYSTEM|PRE-VERIFY|VERIFY|LINT|TEST|BUILD|CMD|STEP)(?:\s+(BEST_EFFORT|OPTIONAL))?\s*:\s*([^\]]+)\]\s*(SUCCESS|FAILED|ERROR|OK|TIMEOUT)?\s*$/i;

// Matches Go CIVerifier output: `[VERIFY] go build ./...: FAILED` and `[PRE-VERIFY] (src) go vet: TIMEOUT`
const COLON_OUTSIDE_HEADER_REGEX =
  /^\[(SYSTEM|PRE-VERIFY|VERIFY|LINT|TEST|BUILD|CMD|STEP)(?:\s+(BEST_EFFORT|OPTIONAL))?\]\s+(.+?):\s*(SUCCESS|FAILED|ERROR|OK|TIMEOUT)\s*$/i;

interface ParsedStepHeader {
  rawType: string;
  modifier: string;
  command: string;
  rawStatus: string;
}

function stripAttemptPrefix(line: string): string {
  return line.replace(ATTEMPT_PREFIX_REGEX, '').trim();
}

function matchStepHeader(rawLine: string): ParsedStepHeader | null {
  const cleaned = stripAttemptPrefix(rawLine.trim());
  if (!cleaned) return null;

  const insideMatch = COLON_INSIDE_HEADER_REGEX.exec(cleaned);
  if (insideMatch) {
    return {
      rawType: insideMatch[1].toUpperCase(),
      modifier: (insideMatch[2] || '').toUpperCase(),
      command: insideMatch[3].trim(),
      rawStatus: (insideMatch[4] || '').toUpperCase(),
    };
  }

  const outsideMatch = COLON_OUTSIDE_HEADER_REGEX.exec(cleaned);
  if (outsideMatch) {
    return {
      rawType: outsideMatch[1].toUpperCase(),
      modifier: (outsideMatch[2] || '').toUpperCase(),
      command: outsideMatch[3].trim(),
      rawStatus: (outsideMatch[4] || '').toUpperCase(),
    };
  }

  return null;
}

export function hasStructuredTrace(message: string): boolean {
  if (!message) return false;
  return message.split(/\r?\n/).some((line) => matchStepHeader(line) !== null);
}

export function extractAttemptPrefix(message: string): string {
  if (!message) return '';
  const match = ATTEMPT_PREFIX_REGEX.exec(message.trim());
  return match ? match[1] : '';
}

export function parseVerificationTrace(trace: string): TraceStep[] {
  if (!trace || !trace.trim()) {
    return [];
  }

  const lines = trace.replace(/\r\n/g, '\n').split('\n');
  const steps: TraceStep[] = [];
  let current: TraceStep | null = null;

  for (const line of lines) {
    const trimmed = line.trim();
    if (/^verification failed:\s*$/i.test(stripAttemptPrefix(trimmed)) && current === null) {
      continue;
    }

    const header = matchStepHeader(trimmed);
    if (header) {
      if (current) {
        current.output = current.output.trimEnd();
        steps.push(current);
      }

      const status =
        header.rawStatus === 'OK' || header.rawStatus === 'SUCCESS'
          ? 'SUCCESS'
          : header.rawStatus === 'TIMEOUT'
            ? 'TIMEOUT'
            : header.rawStatus === 'FAILED' || header.rawStatus === 'ERROR'
              ? 'FAILED'
              : header.rawType === 'SYSTEM'
                ? 'FAILED'
                : 'SUCCESS';

      current = {
        type: header.rawType,
        command: header.command,
        status,
        output: '',
        isBestEffort:
          header.rawType === 'PRE-VERIFY' ||
          header.modifier === 'BEST_EFFORT' ||
          header.modifier === 'OPTIONAL',
      };
      continue;
    }

    if (current) {
      if (trimmed.length === 0 && !current.output) {
        continue;
      }
      current.output += (current.output ? '\n' : '') + line;
    } else if (trimmed.length > 0) {
      const cleaned = stripAttemptPrefix(line);
      if (cleaned.length > 0) {
        steps.push({
          type: 'SYSTEM',
          command: 'trace',
          status: 'FAILED',
          output: cleaned,
          isBestEffort: false,
        });
      }
    }
  }

  if (current) {
    current.output = current.output.trimEnd();
    steps.push(current);
  }

  return steps;
}

export function summarizeTraceOrInstruction(
  trace?: string | null,
  instruction?: string | null
): string | undefined {
  const cleanTrace = trace?.trim();
  if (cleanTrace) {
    const firstLine = cleanTrace
      .split(/\r?\n/)
      .map((l) => l.trim())
      .find(
        (l) =>
          l.length > 0 &&
          !l.startsWith('@@') &&
          !l.startsWith('diff --git') &&
          !/^verification failed:\s*$/i.test(l)
      );
    if (firstLine) {
      return firstLine.slice(0, 160);
    }
  }

  const cleanInstruction = instruction?.trim();
  return cleanInstruction ? cleanInstruction.slice(0, 160) : undefined;
}