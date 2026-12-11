export interface BaselineRefInput {
  ref: string;
  baseRef?: string;
  candidateId?: string;
}

/**
 * Strips Git ref prefixes (`refs/heads/`, `refs/tags/`, `candidate/`, `proposal-`)
 * to recover the canonical candidate identifier.
 */
export function normalizeCandidateId(raw: string): string {
  let trimmed = (raw || '').trim();
  if (trimmed.startsWith('refs/heads/')) trimmed = trimmed.slice('refs/heads/'.length);
  if (trimmed.startsWith('refs/tags/')) trimmed = trimmed.slice('refs/tags/'.length);
  if (trimmed.startsWith('candidate/')) trimmed = trimmed.slice('candidate/'.length);
  if (trimmed.startsWith('proposal-')) trimmed = trimmed.slice('proposal-'.length);
  return trimmed.trim();
}

/**
 * Parses comma-separated `candidate_ids` metadata stamped on Strategy Gate and Review Gate nodes.
 */
export function parseGateCandidateIds(metadata?: Record<string, string> | null): string[] {
  const raw = metadata?.['candidate_ids']?.trim();
  if (!raw) {
    return [];
  }
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(',')) {
    const norm = normalizeCandidateId(part);
    if (norm && !seen.has(norm)) {
      seen.add(norm);
      out.push(norm);
    }
  }
  return out;
}

/**
 * Resolves the parent baseline Git ref (`<candidateRef>~1` for `candidate/*` and `proposal-*`
 * branches, or `baseRef` / `fallbackBranch` otherwise) when rendering Old <-> New split diffs.
 */
export function resolveParentBaselineRef(
  req: BaselineRefInput,
  fallbackBranch = 'main',
): string {
  const trimmedRef = (req.ref || '').trim();
  if (
    trimmedRef.startsWith('candidate/') ||
    trimmedRef.startsWith('proposal-') ||
    trimmedRef.startsWith('refs/')
  ) {
    return `${trimmedRef}~1`;
  }

  const trimmedCand = (req.candidateId || '').trim();
  if (trimmedCand) {
    if (trimmedRef) {
      return `${trimmedRef}~1`;
    }
    const normalizedRef =
      trimmedCand.startsWith('candidate/') || trimmedCand.startsWith('proposal-')
        ? trimmedCand
        : `candidate/${trimmedCand}`;
    return `${normalizedRef}~1`;
  }

  return (req.baseRef || '').trim() || fallbackBranch || 'main';
}