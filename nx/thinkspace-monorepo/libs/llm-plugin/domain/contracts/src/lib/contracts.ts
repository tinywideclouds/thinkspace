import {
  FileMutationRecord,
  PluginFileWorkspace,
  WorkbenchFileSnapshot,
} from '@org/llm-plugin-core-workbench';

export type PluginOptionsMap = Record<string, unknown>;

export interface PluginCapabilitiesModel {
  name: string;
  extensions: string[];
  markerFiles: string[];
  defaultPatchFormat: string;
  defaultPatcherInstructions: string;
  challengeFileSuffix: string;
  supportsInitialize: boolean;
  supportsMapbook: boolean;
  supportsEnrichBundle: boolean;
  supportsDocumentCodec: boolean;
  supportsApplyPatch: boolean;
  supportsProjectCandidate: boolean;
  supportsPublicSurface: boolean;
  supportsVerify: boolean;
  supportsChallenge: boolean;
  defaultConfigYaml?: string;
  sharedVolumeMounted?: boolean;
  supportsCheckRequirements?: boolean;
}

export interface ToolchainRequirementModel {
  id: string;
  name: string;
  checkCmd: string;
  requiredFor: string;
  installHint: string;
}

export interface RequirementCheckResultModel {
  id: string;
  name: string;
  satisfied: boolean;
  detail: string;
  installHint: string;
}

export interface CheckRequirementsDomainInput {
  thinkState: string;
  workDir: string;
  requirements: ToolchainRequirementModel[];
  timeoutSeconds: number;
  signal?: AbortSignal;
}

export interface WorkbenchItemModel {
  path: string;
  content: string;
  tokenCount: number;
}

export interface InitializeDomainInput {
  thinkState: string;
  scaffoldDirectories: string[];
  workspace: PluginFileWorkspace;
  options: PluginOptionsMap;
}

export interface GenerateMapbookDomainInput {
  thinkState: string;
  workspace: PluginFileWorkspace;
  options: PluginOptionsMap;
}

export interface EnrichBundleDomainInput {
  thinkState: string;
  primaryFocus: string[];
  relatedContext: string[];
  dormantLenses: string[];
  existingWorkbench: WorkbenchItemModel[];
  workspace: PluginFileWorkspace;
  options: PluginOptionsMap;
}

export interface EnrichBundleDomainResult {
  requestedPaths: string[];
  addedWorkbench: WorkbenchItemModel[];
}

export interface DecodeDocumentDomainInput {
  thinkState: string;
  path: string;
  rawContent: Uint8Array;
  options: PluginOptionsMap;
}

export interface DecodeDocumentDomainResult {
  virtualText: string;
  transformed: boolean;
}

export interface ApplyPatchDomainInput {
  thinkState: string;
  workerModel: string;
  patchFormat: string;
  llmOutput: string;
  workspace: PluginFileWorkspace;
  challengeMode: boolean;
  lockedChallengePaths: string[];
  options: PluginOptionsMap;
}

export interface ProjectCandidateDomainInput {
  thinkState: string;
  files: Record<string, string>;
  rawPayload: string;
  diff: string;
  options: PluginOptionsMap;
}

export interface ExtractPublicSurfaceDomainInput {
  thinkState: string;
  targetPaths: string[];
  workspace: PluginFileWorkspace;
  options: PluginOptionsMap;
}

export interface VerifyDomainInput {
  thinkState: string;
  sandboxDir: string;
  spaceRootDir: string | null;
  markerFiles: string[];
  preVerify: string[];
  verify: string[];
  timeoutSeconds: number;
  challengeMode: boolean;
  options: PluginOptionsMap;
  signal?: AbortSignal;
}

export interface VerifyDomainResult {
  passed: boolean;
  trace: string;
}

export interface ThinkStatePluginDomain {
  getCapabilities(thinkState: string, options: PluginOptionsMap): PluginCapabilitiesModel;
  initialize(input: InitializeDomainInput): Promise<void>;
  generateMapbook(input: GenerateMapbookDomainInput): Promise<Record<string, string>>;
  enrichBundle(input: EnrichBundleDomainInput): Promise<EnrichBundleDomainResult>;
  decodeDocument?(input: DecodeDocumentDomainInput): Promise<DecodeDocumentDomainResult>;
  applyPatch(input: ApplyPatchDomainInput): Promise<void>;
  projectCandidate(input: ProjectCandidateDomainInput): Promise<string>;
  extractPublicSurface(input: ExtractPublicSurfaceDomainInput): Promise<string>;
  verify(input: VerifyDomainInput): Promise<VerifyDomainResult>;
  checkRequirements?(
    input: CheckRequirementsDomainInput,
  ): Promise<RequirementCheckResultModel[]>;
}

export interface StatelessPatchOutcome {
  appliedToSharedVolume: boolean;
  mutations: FileMutationRecord[];
  snapshots?: WorkbenchFileSnapshot[];
}