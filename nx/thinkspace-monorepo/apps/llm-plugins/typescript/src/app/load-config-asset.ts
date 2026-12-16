import * as fs from 'node:fs/promises';
import * as path from 'node:path';
import { fileURLToPath } from 'node:url';

export async function loadTypeScriptConfigAsset(explicitPath?: string): Promise<string> {
  if (explicitPath?.trim()) {
    return fs.readFile(path.resolve(explicitPath.trim()), 'utf8');
  }

  const moduleDir = path.dirname(fileURLToPath(import.meta.url));
  const candidates = [
    path.resolve(moduleDir, 'assets', 'typescript.yaml'),
    path.resolve(moduleDir, '..', 'assets', 'typescript.yaml'),
  ];

  for (const candidate of candidates) {
    try {
      const content = await fs.readFile(candidate, 'utf8');
      if (content.trim().length > 0) {
        return content;
      }
    } catch {
      // Try next candidate path (dist bundle vs Vitest source layout)
    }
  }

  throw new Error(
    `Unable to locate typescript.yaml asset (searched: ${candidates.join(', ')})`,
  );
}