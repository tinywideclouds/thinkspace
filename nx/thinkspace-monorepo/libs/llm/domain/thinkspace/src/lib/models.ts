export type ChallengeTrigger = 'off' | 'on_demand' | 'auto_before_review';
export type ChallengeRetention = 'ephemeral' | 'keep_on_fix' | 'keep_always';
export type ScaffoldRuntimeKind = 'local' | 'container';
export type LocalVerifyLevel = 'none' | 'safe' | 'full';
export type ContextStrategy = 'auto' | 'short' | 'medium' | 'long';

export function normalizeContextStrategy(
  raw?: string | null
): ContextStrategy | undefined {
  switch ((raw || '').trim().toLowerCase()) {
    case 'auto':
    case 'default':
      return 'auto';
    case 'short':
    case 'lean':
    case 'minimal':
      return 'short';
    case 'medium':
    case 'med':
    case 'balanced':
      return 'medium';
    case 'long':
    case 'deep':
    case 'full':
      return 'long';
    default:
      return undefined;
  }
}

export type ContainerProfileState =
  | 'unsupported'
  | 'unavailable'
  | 'needs_provision'
  | 'ready'
  | 'misaligned';

export interface AppConfig {
  supportedThinkStates: string[];
}

export interface AvailableModel {
  id: string;
  family: string;
  name: string;
  description?: string;
}

export interface SpaceModelsCatalog {
  availableModels: AvailableModel[];
  defaultRouter: string;
}

export interface SpaceInfo {
  id: string;
  name: string;
  isConfigured?: boolean;
}

export interface Space {
  id: string;
  name: string;
  isConfigured: boolean;
}

export interface CreateSpaceInput {
  id?: string;
  name: string;
  thinkState?: string;
}

export interface ChatMeta {
  id: string;
  name: string;
  createdAt: string;
  sourceRoot?: string;
  activeThinkState?: string;
  activeBranch?: string;
}

export interface CreateChatInput {
  name?: string;
  sourceRoot?: string;
  activeThinkState?: string;
  focusPrompt?: string;
}

export interface ThinkStateShortcut {
  id: string;
  slash?: string;
  label: string;
  description?: string;
  role?: string;
  flow?: string;
  prompt: string;
}

export type ComposerCommandKind = 'mode' | 'template';

export interface ComposerCommand {
  id: string;
  slash: string;
  aliases?: string[];
  label: string;
  description: string;
  placeholder?: string;
  kind: ComposerCommandKind;
  role?: string;
  flow?: string;
  prompt?: string;
  requireArg?: boolean;
  subcommands?: ComposerCommand[];
}

export interface ComposerModePreset {
  id: string;
  label: string;
  description?: string;
  role?: string;
  model?: string;
  thinking?: string;
  defaultStrategy?: ContextStrategy;
}

export function buildFallbackModePresets(hasChatRole: boolean): ComposerModePreset[] {
  const presets: ComposerModePreset[] = [
    {
      id: 'auto',
      label: 'Auto',
      description: hasChatRole
        ? 'Fast Chat advisor with automatic escalation to Lead Architect'
        : 'Route directly to Lead Architect',
      defaultStrategy: hasChatRole ? 'medium' : 'long',
    },
  ];
  if (hasChatRole) {
    presets.push({
      id: 'chat',
      label: 'Chat',
      description: 'Keep turn in fast conversational ideation mode',
      role: 'chat',
      defaultStrategy: 'medium',
    });
  }
  presets.push({
    id: 'architect',
    label: 'Architect',
    description: 'Deep architectural reasoning, planning, and workspace delegation',
    role: 'manager',
    defaultStrategy: 'long',
  });
  return presets;
}

export interface SpaceShortcutsCatalog {
  sourceRoot?: string;
  thinkState: string;
  hasChatRole: boolean;
  supportsChallenge?: boolean;
  defaultChallengeTrigger?: ChallengeTrigger | '';
  defaultChallengeRetention?: ChallengeRetention | '';
  shortcuts: ThinkStateShortcut[];
  commands?: ComposerCommand[];
  modePresets?: ComposerModePreset[];
}

export interface ReviewPolicyConfig {
  active: boolean;
  minTokens: number;
  includePersona: boolean;
}

export interface BundleConfig {
  maxWorkingMemoryEvents?: number;
  includeMapbookOnBoot: boolean;
}

export type LLMFallbackPolicy = '' | 'ask' | 'always' | 'lease' | 'disabled';

export interface LLMFallbackConfig {
  disabled?: boolean;
  policy?: LLMFallbackPolicy;
  until?: string;
}

export type ImagePolicy = '' | 'always' | 'on_approve' | 'never';

export interface SpaceSettings {
  reviewPolicy: ReviewPolicyConfig;
  workerReviewPolicy: ReviewPolicyConfig;
  bundle?: BundleConfig;
  llmFallback?: LLMFallbackConfig;
  allowGuidedEpic: boolean;
  allowAgenticEpic: boolean;
  guidedAutoContinueSeconds: number;
  challengeTrigger?: ChallengeTrigger | '';
  challengeRetention?: ChallengeRetention | '';
  imagePolicy?: ImagePolicy;
}

export const DEFAULT_SPACE_SETTINGS: SpaceSettings = {
  reviewPolicy: { active: true, minTokens: 200, includePersona: false },
  workerReviewPolicy: { active: true, minTokens: 200, includePersona: false },
  bundle: { maxWorkingMemoryEvents: 50, includeMapbookOnBoot: true },
  allowGuidedEpic: true,
  allowAgenticEpic: false,
  guidedAutoContinueSeconds: 300,
  challengeTrigger: '',
  challengeRetention: '',
};

export interface RequirementCheck {
  id: string;
  name: string;
  satisfied: boolean;
  detail: string;
  installHint?: string;
}

export interface LocalVerifyProfile {
  level: LocalVerifyLevel;
  ready: boolean;
  supportsChallenge: boolean;
  requirements: RequirementCheck[];
  activeCommands: string[];
  skippedCommands: string[];
}

export interface ContainerRuntimeProfile {
  supported: boolean;
  state: ContainerProfileState;
  ready: boolean;
  image?: string;
  supportsChallenge: boolean;
  requirements: RequirementCheck[];
  activeCommands: string[];
}

export interface ThinkStateScaffoldSpec {
  spaceId: string;
  sourceRoot: string;
  thinkState: string;
  hasToolchain: boolean;
  recommendedRuntime?: ScaffoldRuntimeKind;
  currentRootRuntime?: ScaffoldRuntimeKind;
  recommendedLocalVerify?: LocalVerifyLevel;
  currentLocalVerify?: LocalVerifyLevel;
  scaffoldDirectories: string[];
  configTargetPath: string;
  configExistsOnDisk: boolean;
  configYaml: string;
  defaultConfigYaml: string;
  container: ContainerRuntimeProfile;
  localProfiles: LocalVerifyProfile[];
}

export interface SaveThinkStateConfigRequest {
  sourceRoot?: string;
  selectedRuntime?: ScaffoldRuntimeKind;
  localVerify?: LocalVerifyLevel;
  configYaml?: string;
}

export interface ContainerReadinessStatus {
  spaceId: string;
  sourceRoot?: string;
  thinkState: string;
  ready: boolean;
  state?: ContainerProfileState;
  endpoint?: string;
  image?: string;
  message: string;
  requirements: RequirementCheck[];
}

export type StrategyScope = 'space' | 'chat';
export type TagCadence = 'on_turn' | 'on_action' | 'manual';

export interface GraphStrategyConfig {
  taggingProfile: string;
  digestProfile: string;
  cadence: TagCadence;
  autoStampEpoch: boolean;
  fastDepth: number;
}

export interface StrategyPreset {
  id: string;
  label: string;
  description: string;
  taggingProfile: string;
  digestProfile: string;
  cadence: TagCadence;
  autoStampEpoch: boolean;
  fastDepth: number;
}

export interface SpaceStrategiesCatalog {
  spaceStrategy: GraphStrategyConfig;
  effectiveStrategy: GraphStrategyConfig;
  presets: StrategyPreset[];
}

export interface ApplyStrategyInput {
  chatId?: string;
  scope?: StrategyScope;
  presetId?: string;
  taggingProfile?: string;
  digestProfile?: string;
  pinnedTags?: string[];
  userIntent?: string;
}

export interface ApplyStrategyResult {
  scope: StrategyScope;
  presetId: string;
  taggingProfile: string;
  digestProfile: string;
  pinnedTags: string[];
  writtenFiles: string[];
  summary: string;
  tailored: boolean;
}