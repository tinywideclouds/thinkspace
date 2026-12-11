export interface BaselineRefInput {
  ref: string;
  baseRef?: string;
  candidateId?: string;
}

/**
 * Resolves the parent baseline ref (`<candidateRef>~1` for candidate/proposal branches,
 * or `baseRef` / `fallbackBranch` otherwise) used by FlowGraphManager, EpicGraphManager,
 * and WorkbenchViewer when rendering Old <-> New split diffs in FileViewerComponent.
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