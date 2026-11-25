export interface TraceStep {
  type: string;
  command: string;
  status: string;
  output: string;
  isBestEffort: boolean;
}

const ATTEMPT_PREFIX_REGEX = /^(\[Attempt\s+\d+\]\s*)/i;
const STEP_HEADER_REGEX = /^\[(SYSTEM|VERIFY|LINT|TEST|BUILD|CMD|STEP)(?:\s+(BEST_EFFORT|OPTIONAL))?\s*:\s*([^\]]+)\]\s*(SUCCESS|FAILED|ERROR|OK)?\s*$/i;

export function hasStructuredTrace(message: string): boolean {
  if (!message) return false;
  return message
    .split(/\r?\n/)
    .some((line) => STEP_HEADER_REGEX.test(line.trim()));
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
    const headerMatch = STEP_HEADER_REGEX.exec(trimmed);

    if (headerMatch) {
      if (current) {
        current.output = current.output.trimEnd();
        steps.push(current);
      }

      const rawType = headerMatch[1].toUpperCase();
      const modifier = (headerMatch[2] || '').toUpperCase();
      const command = headerMatch[3].trim();
      const rawStatus = (headerMatch[4] || '').toUpperCase();

      const status =
        rawStatus === 'OK' || rawStatus === 'SUCCESS'
          ? 'SUCCESS'
          : rawStatus === 'FAILED' || rawStatus === 'ERROR'
            ? 'FAILED'
            : rawType === 'SYSTEM'
              ? 'FAILED'
              : 'SUCCESS';

      current = {
        type: rawType,
        command,
        status,
        output: '',
        isBestEffort: modifier === 'BEST_EFFORT' || modifier === 'OPTIONAL',
      };
      continue;
    }

    if (current) {
      current.output += (current.output ? '\n' : '') + line;
    } else if (trimmed.length > 0) {
      steps.push({
        type: 'SYSTEM',
        command: 'trace',
        status: 'FAILED',
        output: line,
        isBestEffort: false,
      });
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
      .find((l) => l.length > 0 && !l.startsWith('@@') && !l.startsWith('diff --git'));
    if (firstLine) {
      return firstLine.slice(0, 160);
    }
  }

  const cleanInstruction = instruction?.trim();
  return cleanInstruction ? cleanInstruction.slice(0, 160) : undefined;
}