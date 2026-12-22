import { create } from '@bufbuild/protobuf';
import {
  FileMutation,
  FileMutationSchema,
  FileSnapshot,
  FileSnapshotSchema,
  PluginCapabilities,
  PluginCapabilitiesSchema,
  RequirementCheckResult,
  RequirementCheckResultSchema,
  ToolchainRequirement,
  TreeEntry,
} from '@org/llm-plugin-core-protos';
import {
  FileMutationRecord,
  OverlayFileWorkspace,
  SharedVolumeResolver,
  WorkbenchFileSnapshot,
  WorkbenchTreeEntry,
  estimateTextTokens,
} from '@org/llm-plugin-core-workbench';
import {
  PluginCapabilitiesModel,
  PluginOptionsMap,
  RequirementCheckResultModel,
  ThinkStatePluginDomain,
  ToolchainRequirementModel,
  WorkbenchItemModel,
} from '@org/llm-plugin-domain-contracts';

export function parseOptionsStringMap(raw: Record<string, string> | undefined): PluginOptionsMap {
  if (!raw) {
    return {};
  }
  const out: PluginOptionsMap = {};
  for (const [key, val] of Object.entries(raw)) {
    if (val === 'true') {
      out[key] = true;
    } else if (val === 'false') {
      out[key] = false;
    } else if (/^-?\d+$/.test(val)) {
      out[key] = Number.parseInt(val, 10);
    } else if (val.startsWith('[') || val.startsWith('{')) {
      try {
        out[key] = JSON.parse(val);
      } catch {
        out[key] = val;
      }
    } else {
      out[key] = val;
    }
  }
  return out;
}

export function mapCapabilitiesToProto(model: PluginCapabilitiesModel): PluginCapabilities {
  return create(PluginCapabilitiesSchema, {
    name: model.name,
    extensions: [...model.extensions],
    markerFiles: [...model.markerFiles],
    defaultPatchFormat: model.defaultPatchFormat,
    defaultPatcherInstructions: model.defaultPatcherInstructions,
    challengeFileSuffix: model.challengeFileSuffix,
    supportsInitialize: model.supportsInitialize,
    supportsMapbook: model.supportsMapbook,
    supportsEnrichBundle: model.supportsEnrichBundle,
    supportsDocumentCodec: model.supportsDocumentCodec,
    supportsApplyPatch: model.supportsApplyPatch,
    supportsProjectCandidate: model.supportsProjectCandidate,
    supportsPublicSurface: model.supportsPublicSurface,
    supportsVerify: model.supportsVerify,
    supportsChallenge: model.supportsChallenge,
    defaultConfigYaml: model.defaultConfigYaml ?? '',
    sharedVolumeMounted: Boolean(model.sharedVolumeMounted),
    supportsCheckRequirements: Boolean(model.supportsCheckRequirements),
  });
}

export function mapProtoRequirements(
  reqs: readonly ToolchainRequirement[],
): ToolchainRequirementModel[] {
  return reqs.map((r) => ({
    id: r.id,
    name: r.name,
    checkCmd: r.checkCmd,
    requiredFor: r.requiredFor,
    installHint: r.installHint,
  }));
}

export function mapRequirementResultsToProto(
  results: readonly RequirementCheckResultModel[],
): RequirementCheckResult[] {
  return results.map((r) =>
    create(RequirementCheckResultSchema, {
      id: r.id,
      name: r.name,
      satisfied: r.satisfied,
      detail: r.detail,
      installHint: r.installHint,
    }),
  );
}

export function mapProtoTreeEntries(entries: readonly TreeEntry[]): WorkbenchTreeEntry[] {
  return entries.map((e) => ({
    path: e.path,
    name: e.name,
    isDir: Boolean(e.isDir),
    sizeBytes: Number(e.sizeBytes ?? 0),
  }));
}

export function mapProtoSnapshots(snaps: readonly FileSnapshot[]): WorkbenchFileSnapshot[] {
  return snaps
    .filter((s) => Boolean(s.path))
    .map((s) => ({
      path: s.path,
      content: s.content,
      tokenCount: s.tokenCount,
    }));
}

export function mapProtoSnapshotsToWorkbenchItems(
  snaps: readonly FileSnapshot[],
): WorkbenchItemModel[] {
  return snaps
    .filter((s) => Boolean(s.path))
    .map((s) => {
      const content = Buffer.from(s.content).toString('utf8');
      return {
        path: s.path,
        content,
        tokenCount: s.tokenCount > 0 ? s.tokenCount : estimateTextTokens(content),
      };
    });
}

export function mapWorkbenchItemsToProto(items: readonly WorkbenchItemModel[]): FileSnapshot[] {
  return items.map((item) =>
    create(FileSnapshotSchema, {
      path: item.path,
      content: new Uint8Array(Buffer.from(item.content, 'utf8')),
      tokenCount: item.tokenCount > 0 ? item.tokenCount : estimateTextTokens(item.content),
    }),
  );
}

export function mapProtoSnapshotsToStringMap(
  snaps: readonly FileSnapshot[],
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const s of snaps) {
    if (s.path) {
      out[s.path] = Buffer.from(s.content).toString('utf8');
    }
  }
  return out;
}

export function mapMutationsToProto(muts: readonly FileMutationRecord[]): FileMutation[] {
  return muts.map((m) =>
    create(FileMutationSchema, {
      path: m.path,
      content: m.content ? new Uint8Array(m.content) : new Uint8Array(),
      deleted: m.deleted,
    }),
  );
}

export class ThinkStateRpcDispatcher {
  constructor(
    private readonly domain: ThinkStatePluginDomain,
    private readonly volumeResolver: SharedVolumeResolver | null = null,
  ) {}

  getCapabilities(thinkState: string, rawOpts: Record<string, string>): PluginCapabilities {
    const model = this.domain.getCapabilities(thinkState, parseOptionsStringMap(rawOpts));
    return mapCapabilitiesToProto({
      ...model,
      sharedVolumeMounted: model.sharedVolumeMounted ?? Boolean(this.volumeResolver),
      supportsCheckRequirements:
        model.supportsCheckRequirements ?? Boolean(this.domain.checkRequirements),
    });
  }

  async initialize(req: {
    spaceId: string;
    thinkState: string;
    scaffoldDirectories: readonly string[];
    existingTree: readonly TreeEntry[];
    options: Record<string, string>;
  }): Promise<{ directoriesToCreate: string[]; filesToWrite: FileMutation[] }> {
    const sharedFs =
      req.spaceId && this.volumeResolver
        ? await this.volumeResolver.resolveSpaceWorkspace(req.spaceId)
        : null;

    const overlay = new OverlayFileWorkspace(
      sharedFs,
      [],
      mapProtoTreeEntries(req.existingTree),
    );
    await this.domain.initialize({
      thinkState: req.thinkState,
      scaffoldDirectories: [...req.scaffoldDirectories],
      workspace: overlay,
      options: parseOptionsStringMap(req.options),
    });

    if (sharedFs) {
      await overlay.flushToBacking();
      return { directoriesToCreate: [], filesToWrite: [] };
    }

    return {
      directoriesToCreate: overlay.getCreatedDirs(),
      filesToWrite: mapMutationsToProto(overlay.getMutations()),
    };
  }

  async generateMapbook(req: {
    spaceId: string;
    thinkState: string;
    tree: readonly TreeEntry[];
    files: readonly FileSnapshot[];
    options: Record<string, string>;
  }): Promise<Record<string, string>> {
    const sharedFs =
      req.spaceId && this.volumeResolver
        ? await this.volumeResolver.resolveSpaceWorkspace(req.spaceId)
        : null;

    const ws =
      sharedFs ??
      new OverlayFileWorkspace(
        null,
        mapProtoSnapshots(req.files),
        mapProtoTreeEntries(req.tree),
      );

    return this.domain.generateMapbook({
      thinkState: req.thinkState,
      workspace: ws,
      options: parseOptionsStringMap(req.options),
    });
  }

  async enrichBundle(req: {
    spaceId: string;
    thinkState: string;
    primaryFocus: readonly string[];
    relatedContext: readonly string[];
    dormantLenses: readonly string[];
    tree: readonly TreeEntry[];
    existingWorkbench: readonly FileSnapshot[];
    options: Record<string, string>;
  }): Promise<{ requestedPaths: string[]; addedWorkbench: FileSnapshot[] }> {
    const sharedFs =
      req.spaceId && this.volumeResolver
        ? await this.volumeResolver.resolveSpaceWorkspace(req.spaceId)
        : null;

    const ws =
      sharedFs ??
      new OverlayFileWorkspace(
        null,
        mapProtoSnapshots(req.existingWorkbench),
        mapProtoTreeEntries(req.tree),
      );

    const res = await this.domain.enrichBundle({
      thinkState: req.thinkState,
      primaryFocus: [...req.primaryFocus],
      relatedContext: [...req.relatedContext],
      dormantLenses: [...req.dormantLenses],
      existingWorkbench: mapProtoSnapshotsToWorkbenchItems(req.existingWorkbench),
      workspace: ws,
      options: parseOptionsStringMap(req.options),
    });

    return {
      requestedPaths: res.requestedPaths,
      addedWorkbench: mapWorkbenchItemsToProto(res.addedWorkbench),
    };
  }

  async decodeDocument(req: {
    thinkState: string;
    path: string;
    rawContent: Uint8Array;
    options: Record<string, string>;
  }): Promise<{ virtualText: string; transformed: boolean }> {
    if (!this.domain.decodeDocument) {
      return { virtualText: '', transformed: false };
    }
    return this.domain.decodeDocument({
      thinkState: req.thinkState,
      path: req.path,
      rawContent: req.rawContent,
      options: parseOptionsStringMap(req.options),
    });
  }

  async applyPatch(req: {
    spaceId: string;
    sandboxId: string;
    thinkState: string;
    workerModel: string;
    patchFormat: string;
    llmOutput: string;
    baseFiles: readonly FileSnapshot[];
    challengeMode: boolean;
    lockedChallengePaths: readonly string[];
    options: Record<string, string>;
  }): Promise<{ mutations: FileMutation[] }> {
    const sharedSandbox =
      req.spaceId && req.sandboxId && this.volumeResolver
        ? await this.volumeResolver.resolveSandboxWorkspace(req.spaceId, req.sandboxId)
        : null;

    const overlay = new OverlayFileWorkspace(
      sharedSandbox,
      mapProtoSnapshots(req.baseFiles),
    );

    await this.domain.applyPatch({
      thinkState: req.thinkState,
      workerModel: req.workerModel,
      patchFormat: req.patchFormat,
      llmOutput: req.llmOutput,
      workspace: overlay,
      challengeMode: req.challengeMode,
      lockedChallengePaths: [...req.lockedChallengePaths],
      options: parseOptionsStringMap(req.options),
    });

    if (sharedSandbox) {
      await overlay.flushToBacking();
      return { mutations: [] };
    }

    return {
      mutations: mapMutationsToProto(overlay.getMutations()),
    };
  }

  async projectCandidate(req: {
    thinkState: string;
    files: readonly FileSnapshot[];
    rawPayload: string;
    diff: string;
    options: Record<string, string>;
  }): Promise<string> {
    return this.domain.projectCandidate({
      thinkState: req.thinkState,
      files: mapProtoSnapshotsToStringMap(req.files),
      rawPayload: req.rawPayload,
      diff: req.diff,
      options: parseOptionsStringMap(req.options),
    });
  }

  async extractPublicSurface(req: {
    thinkState: string;
    targetPaths: readonly string[];
    files: readonly FileSnapshot[];
    options: Record<string, string>;
  }): Promise<string> {
    const ws = new OverlayFileWorkspace(null, mapProtoSnapshots(req.files));
    return this.domain.extractPublicSurface({
      thinkState: req.thinkState,
      targetPaths: [...req.targetPaths],
      workspace: ws,
      options: parseOptionsStringMap(req.options),
    });
  }

  async verify(
    req: {
      spaceId: string;
      sandboxId: string;
      thinkState: string;
      markerFiles: readonly string[];
      preVerify: readonly string[];
      verify: readonly string[];
      timeoutSeconds: number;
      challengeMode: boolean;
      options: Record<string, string>;
    },
    signal?: AbortSignal,
  ): Promise<{ passed: boolean; trace: string; hasSharedVolume: boolean }> {
    if (!this.volumeResolver || !req.spaceId) {
      return { passed: false, trace: '', hasSharedVolume: false };
    }
    const spaceRootDir = this.volumeResolver.resolveSpaceDir(req.spaceId);
    const targetDir = req.sandboxId
      ? await this.volumeResolver.resolveSandboxDir(req.spaceId, req.sandboxId)
      : spaceRootDir;

    if (!targetDir) {
      throw new Error(`Sandbox "${req.sandboxId}" not found in space "${req.spaceId}"`);
    }

    const res = await this.domain.verify({
      thinkState: req.thinkState,
      sandboxDir: targetDir,
      spaceRootDir,
      markerFiles: [...req.markerFiles],
      preVerify: [...req.preVerify],
      verify: [...req.verify],
      timeoutSeconds: req.timeoutSeconds,
      challengeMode: req.challengeMode,
      options: parseOptionsStringMap(req.options),
      signal,
    });
    return { ...res, hasSharedVolume: true };
  }

  async checkRequirements(
    req: {
      spaceId: string;
      thinkState: string;
      requirements: readonly ToolchainRequirement[];
      timeoutSeconds: number;
    },
    signal?: AbortSignal,
  ): Promise<{ results: RequirementCheckResult[]; supported: boolean }> {
    if (!this.domain.checkRequirements) {
      return { results: [], supported: false };
    }
    if (req.requirements.length === 0) {
      return { results: [], supported: true };
    }

    let workDir = process.cwd();
    if (req.spaceId?.trim() && this.volumeResolver) {
      try {
        workDir = this.volumeResolver.resolveSpaceDir(req.spaceId);
      } catch {
        workDir = this.volumeResolver.volumeRoot;
      }
    } else if (this.volumeResolver) {
      workDir = this.volumeResolver.volumeRoot;
    }

    const domainResults = await this.domain.checkRequirements({
      thinkState: req.thinkState,
      workDir,
      requirements: mapProtoRequirements(req.requirements),
      timeoutSeconds: req.timeoutSeconds,
      signal,
    });

    return {
      results: mapRequirementResultsToProto(domainResults),
      supported: true,
    };
  }
}