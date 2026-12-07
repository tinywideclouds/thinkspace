export interface BaselineRefInput {
  ref: string;
  baseRef?: string;
  candidateId?: string;
}

/**
 * Resolves the parent baseline ref (`<candidateRef>~1` for candidate/proposal branches,
 * or `baseRef` / `fallbackBranch` otherwise) used by both FlowGraphManager and EpicGraphManager
 * when rendering Old <-> New split diffs in FileViewerComponent.
 */
export function resolveParentBaselineRef(
  req: BaselineRefInput,
  fallbackBranch = 'main',
): string {
  const trimmedRef = req.ref.trim();
  if (
    req.candidateId ||
    trimmedRef.startsWith('candidate/') ||
    trimmedRef.startsWith('proposal-')
  ) {
    return `${trimmedRef}~1`;
  }
  return req.baseRef || fallbackBranch || 'main';
}
