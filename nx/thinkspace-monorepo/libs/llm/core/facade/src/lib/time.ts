/**
 * Parses an ISO-8601 timestamp string into a `Temporal.Instant`, falling back to
 * `Temporal.Now.instant()` if the wire value is empty or malformed so stream
 * processing never crashes on a bad timestamp.
 */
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

/**
 * Parses an optional ISO-8601 deadline string into a `Temporal.Instant`, returning
 * `null` when unset or malformed.
 */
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