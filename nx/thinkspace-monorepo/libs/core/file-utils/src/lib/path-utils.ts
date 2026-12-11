/**
 * Normalizes a relative POSIX/Windows path by trimming whitespace, converting backslashes
 * to forward slashes, collapsing duplicate slashes, and stripping leading `./`.
 */
export function normalizeRelativePath(raw: string): string {
  const slash = (raw || '')
    .trim()
    .replace(/\\/g, '/')
    .replace(/^\.\//, '')
    .replace(/\/+/g, '/');
  return slash === '.' ? '' : slash;
}