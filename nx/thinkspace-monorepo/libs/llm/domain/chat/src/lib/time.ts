export function safeParseInstant(raw?: string | null): Temporal.Instant {
  const trimmed = raw?.trim();
  if (!trimmed) {
    return Temporal.Now.instant();
  }
  try {
    return Temporal.Instant.from(trimmed);
  } catch {
    return Temporal.Now.instant();
  }
}

export function safeParseOptionalInstant(raw?: string | null): Temporal.Instant | null {
  const trimmed = raw?.trim();
  if (!trimmed) {
    return null;
  }
  try {
    return Temporal.Instant.from(trimmed);
  } catch {
    return null;
  }
}