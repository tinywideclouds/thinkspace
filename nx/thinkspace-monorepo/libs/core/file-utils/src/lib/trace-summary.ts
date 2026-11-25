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