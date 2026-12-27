import * as ts from 'typescript';
import { PluginFileWorkspace } from '@org/llm-plugin-core-workbench';
import {
  extractInternalModuleImports,
  inspectTypeScriptSymbols,
  isTestFilePath,
  isTypeScriptSourcePath,
} from './ast-utils';

export type TypeScriptMapbookTier = 'none' | 'compact' | 'full';

export const OPTION_KEY_MAPBOOK_TIER = 'mapbook_tier';

const MAX_MAPBOOK_FILE_BYTES = 256 * 1024;

interface NxProjectDescriptor {
  name: string;
  root: string;
  projectType: string;
  tags: string[];
}

export function normalizeTypeScriptMapbookTier(raw: unknown): TypeScriptMapbookTier {
  if (typeof raw !== 'string') {
    return 'full';
  }
  switch (raw.trim().toLowerCase()) {
    case 'none':
    case 'off':
    case 'omit':
      return 'none';
    case 'compact':
    case 'tree':
    case 'summary':
      return 'compact';
    case 'full':
    case 'contracts':
    case 'detailed':
    default:
      return 'full';
  }
}

function parseJsonConfigSafe(raw: string): Record<string, unknown> | null {
  const parsed = ts.parseConfigFileTextToJson('tsconfig.json', raw);
  if (parsed.error || !parsed.config || typeof parsed.config !== 'object') {
    return null;
  }
  return parsed.config as Record<string, unknown>;
}

async function extractTsConfigPathAliases(
  ws: PluginFileWorkspace,
  configPaths: readonly string[],
): Promise<Array<{ alias: string; target: string }>> {
  const aliases: Array<{ alias: string; target: string }> = [];
  const seen = new Set<string>();

  for (const cfgPath of configPaths) {
    if (!(await ws.exists(cfgPath))) continue;
    const raw = await ws.readTextFile(cfgPath).catch(() => '');
    const json = parseJsonConfigSafe(raw);
    const compilerOptions = json?.['compilerOptions'] as Record<string, unknown> | undefined;
    const pathsMap = compilerOptions?.['paths'] as Record<string, unknown> | undefined;
    if (!pathsMap || typeof pathsMap !== 'object') continue;

    for (const [alias, targets] of Object.entries(pathsMap)) {
      if (seen.has(alias)) continue;
      const firstTarget = Array.isArray(targets) && typeof targets[0] === 'string' ? targets[0] : '';
      if (firstTarget) {
        seen.add(alias);
        aliases.push({ alias, target: firstTarget });
      }
    }
  }

  return aliases.sort((a, b) => a.alias.localeCompare(b.alias));
}

async function discoverNxProjects(
  ws: PluginFileWorkspace,
  projectJsonPaths: readonly string[],
): Promise<NxProjectDescriptor[]> {
  const projects: NxProjectDescriptor[] = [];

  for (const pjPath of projectJsonPaths) {
    const raw = await ws.readTextFile(pjPath).catch(() => '');
    const parsed = parseJsonConfigSafe(raw);
    if (!parsed) continue;
    const slashIdx = pjPath.lastIndexOf('/');
    const root = slashIdx === -1 ? '.' : pjPath.slice(0, slashIdx);
    const name = typeof parsed['name'] === 'string' ? parsed['name'] : root;
    const projectType =
      typeof parsed['projectType'] === 'string' ? parsed['projectType'] : 'library';
    const tags = Array.isArray(parsed['tags'])
      ? parsed['tags'].filter((t): t is string => typeof t === 'string')
      : [];
    projects.push({ name, root, projectType, tags });
  }

  return projects.sort((a, b) => a.root.localeCompare(b.root));
}

async function annotateTsEntryFull(
  ws: PluginFileWorkspace,
  entryPath: string,
  sizeBytes: number,
  aliasPatterns: readonly string[],
): Promise<string> {
  if (!isTypeScriptSourcePath(entryPath) || isTestFilePath(entryPath)) {
    return '';
  }
  if (sizeBytes > MAX_MAPBOOK_FILE_BYTES) {
    return '';
  }
  const src = await ws.readTextFile(entryPath).catch(() => '');
  if (!src) {
    return '';
  }

  const exported = inspectTypeScriptSymbols(entryPath, src).filter((s) => s.exported);
  const internalImports = extractInternalModuleImports(entryPath, src, aliasPatterns);

  const parts: string[] = [];
  if (exported.length > 0) {
    const rendered = exported.map((s) => `\`${s.signature}\``).join(', ');
    parts.push(`exports: ${rendered}`);
  }
  if (internalImports.length > 0) {
    parts.push(`imports: ${internalImports.join(', ')}`);
  }

  return parts.length > 0 ? ` [${parts.join(' | ')}]` : '';
}

export async function generateTypeScriptMapbook(
  ws: PluginFileWorkspace,
  opts: { tier?: TypeScriptMapbookTier | string } = {},
): Promise<Record<string, string>> {
  const tier = normalizeTypeScriptMapbookTier(opts.tier);
  if (tier === 'none') {
    return {};
  }
  const isCompact = tier === 'compact';

  const entries = await ws.listTree();
  const filePaths = entries.filter((e) => !e.isDir).map((e) => e.path);

  const hasNxJson =
    filePaths.includes('nx.json') || (await ws.exists('nx.json'));
  const projectJsonPaths = filePaths.filter(
    (p) => p === 'project.json' || p.endsWith('/project.json'),
  );
  const tsConfigPaths = filePaths.filter(
    (p) =>
      p === 'tsconfig.base.json' ||
      p === 'tsconfig.json' ||
      p.endsWith('/tsconfig.base.json') ||
      p.endsWith('/tsconfig.json'),
  );

  const nxProjects = hasNxJson ? await discoverNxProjects(ws, projectJsonPaths) : [];
  const aliases = await extractTsConfigPathAliases(
    ws,
    tsConfigPaths.length > 0 ? tsConfigPaths : ['tsconfig.base.json', 'tsconfig.json'],
  );
  const aliasPatterns = aliases.map((a) => a.alias);

  const treeLines: string[] = ['Directory Tree:'];
  for (const entry of entries) {
    if (entry.isDir) {
      treeLines.push(`- ${entry.path}/`);
    } else if (isCompact) {
      treeLines.push(`  - ${entry.path}`);
    } else {
      const annotation = await annotateTsEntryFull(
        ws,
        entry.path,
        entry.sizeBytes,
        aliasPatterns,
      );
      treeLines.push(`  - ${entry.path}${annotation}`);
    }
  }

  const conceptualLines: string[] = [];
  if (hasNxJson) {
    conceptualLines.push(
      'Architecture Rules: Nx TypeScript monorepo workbench. Respect project boundaries and import across libraries strictly via their public barrel path aliases.',
    );
    if (nxProjects.length > 0) {
      conceptualLines.push('\nNx Projects:');
      for (const proj of nxProjects) {
        const tagSuffix = proj.tags.length > 0 ? ` (tags: ${proj.tags.join(', ')})` : '';
        conceptualLines.push(`- ${proj.name} [${proj.projectType}] -> ${proj.root}${tagSuffix}`);
      }
    }
  } else {
    const roots = tsConfigPaths
      .map((p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '.'))
      .filter((v, idx, arr) => arr.indexOf(v) === idx);
    if (roots.length > 0) {
      conceptualLines.push(
        `Architecture Rules: TypeScript workbench (tsconfig roots: [${roots.join(', ')}]). Dependencies in package.json are frozen.`,
      );
    } else {
      conceptualLines.push(
        'Architecture Rules: TypeScript workbench. Place source modules under src/ and unit tests in *.spec.ts files. Dependencies in package.json are frozen.',
      );
    }
  }

  if (aliases.length > 0) {
    conceptualLines.push('\nTypeScript Path Aliases:');
    for (const a of aliases) {
      conceptualLines.push(`- ${a.alias} -> ${a.target}`);
    }
  }

  return {
    Structural: treeLines.join('\n'),
    Conceptual: conceptualLines.join('\n'),
  };
}