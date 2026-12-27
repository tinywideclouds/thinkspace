import { estimateTextTokens } from '@org/llm-plugin-core-workbench';
import {
  ApplyPatchDomainInput,
  CheckRequirementsDomainInput,
  EnrichBundleDomainInput,
  EnrichBundleDomainResult,
  ExtractPublicSurfaceDomainInput,
  GenerateMapbookDomainInput,
  InitializeDomainInput,
  PluginCapabilitiesModel,
  PluginOptionsMap,
  ProjectCandidateDomainInput,
  RequirementCheckResultModel,
  ThinkStatePluginDomain,
  VerifyDomainInput,
  VerifyDomainResult,
  WorkbenchItemModel,
} from '@org/llm-plugin-domain-contracts';
import {
  DEFAULT_TS_AST_PATCHER_INSTRUCTIONS,
  PATCH_FORMAT_TS_AST_JSON,
  applyTypeScriptPatch,
} from './ast-patcher';
import {
  OPTION_KEY_MAPBOOK_TIER,
  generateTypeScriptMapbook,
} from './mapbook';
import { projectTypeScriptCandidate } from './projection';
import { extractTypeScriptPublicSurface } from './public-surface';
import { checkTypeScriptRequirements, verifyTypeScriptSandbox } from './verifier';

const DEPENDENCY_FOCUS_TAGS = new Set([
  'dependencies',
  'config',
  'tsconfig',
  'nx',
  'types',
  'build',
]);

const ENRICHABLE_CONFIG_FILENAMES = new Set([
  'nx.json',
  'tsconfig.base.json',
  'tsconfig.json',
  'package.json',
]);

const MAX_ENRICHED_CONFIG_FILES = 12;

function normalizeFocusTag(raw: string): string {
  return raw.trim().replace(/^#+/, '').toLowerCase();
}

function configPathPriority(relPath: string): number {
  const depth = relPath.split('/').length - 1;
  if (relPath === 'nx.json') return 0;
  if (relPath === 'tsconfig.base.json') return 1;
  if (relPath === 'tsconfig.json') return 2;
  if (relPath === 'package.json') return 3;
  return 10 + depth;
}

export interface TypeScriptPluginDomainOptions {
  defaultConfigYaml?: string;
}

export class TypeScriptPluginDomain implements ThinkStatePluginDomain {
  private readonly defaultConfigYaml: string;

  constructor(opts: TypeScriptPluginDomainOptions = {}) {
    this.defaultConfigYaml = opts.defaultConfigYaml ?? '';
  }

  getCapabilities(thinkState: string, options: PluginOptionsMap): PluginCapabilitiesModel {
    const challengeSuffix =
      typeof options['challenge_file_suffix'] === 'string' &&
      options['challenge_file_suffix'].trim()
        ? options['challenge_file_suffix'].trim()
        : '.adversarial.spec.ts';

    return {
      name: thinkState?.trim() || 'typescript',
      extensions: ['.ts', '.tsx', '.mts', '.cts', '.json'],
      markerFiles: ['nx.json', 'tsconfig.base.json', 'tsconfig.json', 'package.json'],
      defaultPatchFormat: PATCH_FORMAT_TS_AST_JSON,
      defaultPatcherInstructions: DEFAULT_TS_AST_PATCHER_INSTRUCTIONS,
      challengeFileSuffix: challengeSuffix,
      supportsInitialize: true,
      supportsMapbook: true,
      supportsEnrichBundle: true,
      supportsDocumentCodec: false,
      supportsApplyPatch: true,
      supportsProjectCandidate: true,
      supportsPublicSurface: true,
      supportsVerify: true,
      supportsChallenge: true,
      defaultConfigYaml: this.defaultConfigYaml,
      supportsCheckRequirements: true,
    };
  }

  async initialize(input: InitializeDomainInput): Promise<void> {
    const dirs =
      input.scaffoldDirectories.length > 0 ? input.scaffoldDirectories : ['src', 'docs'];
    for (const dir of dirs) {
      await input.workspace.mkdirAll(dir);
    }

    const entries = await input.workspace.listTree();
    const hasTsConfig = entries.some(
      (e) =>
        !e.isDir &&
        (e.name === 'tsconfig.json' ||
          e.name === 'tsconfig.base.json' ||
          e.name === 'nx.json'),
    );
    if (hasTsConfig) {
      return;
    }

    if (!(await input.workspace.exists('tsconfig.json'))) {
      await input.workspace.writeFile(
        'tsconfig.json',
        JSON.stringify(
          {
            compilerOptions: {
              target: 'ES2024',
              module: 'ESNext',
              moduleResolution: 'bundler',
              strict: true,
              noEmit: true,
              isolatedModules: true,
              skipLibCheck: true,
              forceConsistentCasingInFileNames: true,
            },
            include: ['src/**/*.ts'],
          },
          null,
          2,
        ) + '\n',
      );
    }

    if (!(await input.workspace.exists('src/index.ts'))) {
      await input.workspace.writeFile('src/index.ts', 'export {};\n');
    }
  }

  async generateMapbook(input: GenerateMapbookDomainInput): Promise<Record<string, string>> {
    const rawTier = input.options[OPTION_KEY_MAPBOOK_TIER];
    return generateTypeScriptMapbook(input.workspace, {
      tier: typeof rawTier === 'string' ? rawTier : undefined,
    });
  }

  async enrichBundle(input: EnrichBundleDomainInput): Promise<EnrichBundleDomainResult> {
    const allTags = [...input.primaryFocus, ...input.relatedContext].map(normalizeFocusTag);
    const wantsConfig = allTags.some((t) => DEPENDENCY_FOCUS_TAGS.has(t));
    if (!wantsConfig) {
      return { requestedPaths: [], addedWorkbench: [] };
    }

    const alreadyLoaded = new Set(input.existingWorkbench.map((i) => i.path));
    const treeEntries = await input.workspace.listTree();

    const candidateSet = new Set<string>();
    for (const entry of treeEntries) {
      if (entry.isDir) continue;
      const baseName = entry.name || entry.path.slice(entry.path.lastIndexOf('/') + 1);
      if (ENRICHABLE_CONFIG_FILENAMES.has(baseName)) {
        candidateSet.add(entry.path);
      }
    }

    // Fallback for overlay workspaces seeded with files but without an explicit preset tree
    if (candidateSet.size === 0) {
      for (const fallback of ['nx.json', 'tsconfig.base.json', 'tsconfig.json', 'package.json']) {
        if (await input.workspace.exists(fallback)) {
          candidateSet.add(fallback);
        }
      }
    }

    const orderedCandidates = [...candidateSet]
      .sort((a, b) => {
        const prioDiff = configPathPriority(a) - configPathPriority(b);
        return prioDiff !== 0 ? prioDiff : a.localeCompare(b);
      })
      .slice(0, MAX_ENRICHED_CONFIG_FILES);

    const addedWorkbench: WorkbenchItemModel[] = [];
    const requestedPaths: string[] = [];

    for (const rel of orderedCandidates) {
      if (alreadyLoaded.has(rel)) continue;
      if (await input.workspace.exists(rel)) {
        const content = await input.workspace.readTextFile(rel);
        addedWorkbench.push({
          path: rel,
          content,
          tokenCount: estimateTextTokens(content),
        });
      } else {
        // Tree-first stateless mode: file exists in TreeEntry list; ask Go host to load it on demand.
        requestedPaths.push(rel);
      }
      alreadyLoaded.add(rel);
    }

    return { requestedPaths, addedWorkbench };
  }

  async applyPatch(input: ApplyPatchDomainInput): Promise<void> {
    const formatOutput = input.options['format_code'] !== false;
    const challengeSuffix =
      typeof input.options['challenge_file_suffix'] === 'string' &&
      input.options['challenge_file_suffix'].trim()
        ? input.options['challenge_file_suffix'].trim()
        : '.adversarial.spec.ts';

    await applyTypeScriptPatch(input.workspace, input.llmOutput, {
      patchFormat: input.patchFormat,
      challengeMode: input.challengeMode,
      challengeSuffix,
      lockedChallengePaths: input.lockedChallengePaths,
      formatOutput,
    });
  }

  async projectCandidate(input: ProjectCandidateDomainInput): Promise<string> {
    return projectTypeScriptCandidate({
      files: input.files,
      rawPayload: input.rawPayload,
      diff: input.diff,
    });
  }

  async extractPublicSurface(input: ExtractPublicSurfaceDomainInput): Promise<string> {
    return extractTypeScriptPublicSurface(input.workspace, input.targetPaths);
  }

  async verify(input: VerifyDomainInput): Promise<VerifyDomainResult> {
    return verifyTypeScriptSandbox(input);
  }

  async checkRequirements(
    input: CheckRequirementsDomainInput,
  ): Promise<RequirementCheckResultModel[]> {
    return checkTypeScriptRequirements(input);
  }
}