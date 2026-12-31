import {
  create,
  DescMessage,
  fromJson,
  JsonValue,
  MessageShape,
  toJson,
} from '@bufbuild/protobuf';
import {
  AppConfigSchema,
  ApplyStrategyRequestSchema,
  ApplyStrategyResponseSchema,
  AvailableSpaces,
  AvailableSpacesSchema,
  BundleSettingsSchema,
  ChallengeRetention as ProtoChallengeRetention,
  ChallengeTrigger as ProtoChallengeTrigger,
  ChatMeta as ProtoChatMeta,
  ChatMetaListSchema,
  ChatMetaSchema,
  ComposerCommand as ProtoComposerCommand,
  ComposerCommandKind as ProtoComposerCommandKind,
  ContainerProfileState as ProtoContainerProfileState,
  ContainerReadinessResponseSchema,
  ContainerRuntimeProfile as ProtoContainerRuntimeProfile,
  ContextStrategy as ProtoContextStrategy,
  CreateChatRequestSchema,
  CreateSpaceRequestSchema,
  GraphStrategyConfig as ProtoGraphStrategyConfig,
  ImagePolicy as ProtoImagePolicy,
  LlmFallbackPolicy as ProtoLlmFallbackPolicy,
  LLMFallbackSettingsSchema,
  LocalVerifyLevel as ProtoLocalVerifyLevel,
  LocalVerifyProfile as ProtoLocalVerifyProfile,
  RequirementCheck as ProtoRequirementCheck,
  ReviewPolicySettingsSchema,
  RuntimeKind as ProtoRuntimeKind,
  SaveThinkStateConfigRequestSchema,
  SpaceInfoSchema,
  SpaceModelsCatalogSchema,
  SpaceSettingsSchema,
  SpaceShortcutsCatalogSchema,
  SpaceStrategiesCatalogSchema,
  StrategyScope as ProtoStrategyScope,
  TagCadence as ProtoTagCadence,
  ThinkStateScaffoldSpec as ProtoThinkStateScaffoldSpec,
  ThinkStateScaffoldSpecSchema,
} from '@org/llm-core-protos';
import {
  AppConfig,
  ApplyStrategyInput,
  ApplyStrategyResult,
  AvailableModel,
  ChallengeRetention,
  ChallengeTrigger,
  ChatMeta,
  ComposerCommand,
  ComposerCommandKind,
  ComposerModePreset,
  ContainerProfileState,
  ContainerReadinessStatus,
  ContainerRuntimeProfile,
  ContextStrategy,
  CreateChatInput,
  CreateSpaceInput,
  GraphStrategyConfig,
  ImagePolicy,
  LLMFallbackConfig,
  LLMFallbackPolicy,
  LocalVerifyLevel,
  LocalVerifyProfile,
  RequirementCheck,
  SaveThinkStateConfigRequest,
  ScaffoldRuntimeKind,
  SpaceInfo,
  SpaceModelsCatalog,
  SpaceSettings,
  SpaceShortcutsCatalog,
  SpaceStrategiesCatalog,
  StrategyPreset,
  StrategyScope,
  TagCadence,
  ThinkStateScaffoldSpec,
  ThinkStateShortcut,
} from '@org/llm-domain-thinkspace';

const PROTO_PARSE_OPTS = { ignoreUnknownFields: true } as const;

function decodeProto<Desc extends DescMessage>(
  schema: Desc,
  raw: unknown
): MessageShape<Desc> {
  const jsonVal: JsonValue =
    typeof raw === 'string'
      ? (JSON.parse(raw) as JsonValue)
      : ((raw ?? {}) as JsonValue);
  return fromJson(schema, jsonVal, PROTO_PARSE_OPTS);
}

function mapProtoChatMeta(proto: ProtoChatMeta): ChatMeta {
  return {
    id: proto.id || '',
    name: proto.name || proto.id || '',
    createdAt: proto.createdAt || '',
    ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
    ...(proto.activeThinkState ? { activeThinkState: proto.activeThinkState } : {}),
    ...(proto.activeBranch ? { activeBranch: proto.activeBranch } : {}),
  };
}

export function mapStrategyScopeFromProto(
  scope: ProtoStrategyScope | undefined
): StrategyScope {
  return scope === ProtoStrategyScope.SPACE ? 'space' : 'chat';
}

export function mapStrategyScopeToProto(
  scope: StrategyScope | undefined
): ProtoStrategyScope {
  switch (scope) {
    case 'space':
      return ProtoStrategyScope.SPACE;
    case 'chat':
      return ProtoStrategyScope.CHAT;
    default:
      return ProtoStrategyScope.UNSPECIFIED;
  }
}

export function mapTagCadenceFromProto(
  cadence: ProtoTagCadence | undefined
): TagCadence {
  switch (cadence) {
    case ProtoTagCadence.ON_TURN:
      return 'on_turn';
    case ProtoTagCadence.MANUAL:
      return 'manual';
    case ProtoTagCadence.ON_ACTION:
    case ProtoTagCadence.UNSPECIFIED:
    case undefined:
    default:
      return 'on_action';
  }
}

function mapGraphStrategyConfigFromProto(
  proto: ProtoGraphStrategyConfig | undefined
): GraphStrategyConfig {
  return {
    taggingProfile: proto?.taggingProfile || 'cohesive',
    digestProfile: proto?.digestProfile || 'continuous',
    cadence: mapTagCadenceFromProto(proto?.cadence),
    autoStampEpoch: Boolean(proto?.autoStampEpoch ?? true),
    fastDepth: proto?.fastDepth && proto.fastDepth > 0 ? proto.fastDepth : 2,
  };
}

export function mapScaffoldRuntimeFromProto(
  runtime: ProtoRuntimeKind
): ScaffoldRuntimeKind | undefined {
  switch (runtime) {
    case ProtoRuntimeKind.LOCAL:
      return 'local';
    case ProtoRuntimeKind.CONTAINER:
      return 'container';
    case ProtoRuntimeKind.UNSPECIFIED:
    default:
      return undefined;
  }
}

export function mapScaffoldRuntimeToProto(
  runtime: ScaffoldRuntimeKind | undefined
): ProtoRuntimeKind {
  switch (runtime) {
    case 'local':
      return ProtoRuntimeKind.LOCAL;
    case 'container':
      return ProtoRuntimeKind.CONTAINER;
    default:
      return ProtoRuntimeKind.UNSPECIFIED;
  }
}

export function mapLocalVerifyLevelFromProto(
  level: ProtoLocalVerifyLevel | undefined
): LocalVerifyLevel | undefined {
  switch (level) {
    case ProtoLocalVerifyLevel.NONE:
      return 'none';
    case ProtoLocalVerifyLevel.SAFE:
      return 'safe';
    case ProtoLocalVerifyLevel.FULL:
      return 'full';
    case ProtoLocalVerifyLevel.UNSPECIFIED:
    case undefined:
    default:
      return undefined;
  }
}

export function mapLocalVerifyLevelToProto(
  level: LocalVerifyLevel | undefined
): ProtoLocalVerifyLevel {
  switch (level) {
    case 'none':
      return ProtoLocalVerifyLevel.NONE;
    case 'safe':
      return ProtoLocalVerifyLevel.SAFE;
    case 'full':
      return ProtoLocalVerifyLevel.FULL;
    default:
      return ProtoLocalVerifyLevel.UNSPECIFIED;
  }
}

export function mapContextStrategyFromProto(
  strategy: ProtoContextStrategy | undefined
): ContextStrategy | undefined {
  switch (strategy) {
    case ProtoContextStrategy.AUTO:
      return 'auto';
    case ProtoContextStrategy.SHORT:
      return 'short';
    case ProtoContextStrategy.MEDIUM:
      return 'medium';
    case ProtoContextStrategy.LONG:
      return 'long';
    case ProtoContextStrategy.UNSPECIFIED:
    case undefined:
    default:
      return undefined;
  }
}

export function mapContextStrategyToProto(
  strategy: ContextStrategy | '' | undefined
): ProtoContextStrategy {
  switch (strategy) {
    case 'auto':
      return ProtoContextStrategy.AUTO;
    case 'short':
      return ProtoContextStrategy.SHORT;
    case 'medium':
      return ProtoContextStrategy.MEDIUM;
    case 'long':
      return ProtoContextStrategy.LONG;
    default:
      return ProtoContextStrategy.UNSPECIFIED;
  }
}

export function mapContainerProfileStateFromProto(
  state: ProtoContainerProfileState | undefined
): ContainerProfileState {
  switch (state) {
    case ProtoContainerProfileState.UNAVAILABLE:
      return 'unavailable';
    case ProtoContainerProfileState.NEEDS_PROVISION:
      return 'needs_provision';
    case ProtoContainerProfileState.READY:
      return 'ready';
    case ProtoContainerProfileState.MISALIGNED:
      return 'misaligned';
    case ProtoContainerProfileState.UNSUPPORTED:
    case ProtoContainerProfileState.UNSPECIFIED:
    case undefined:
    default:
      return 'unsupported';
  }
}

export function mapRequirementCheckFromProto(
  proto: ProtoRequirementCheck
): RequirementCheck {
  return {
    id: proto.id || '',
    name: proto.name || proto.id || '',
    satisfied: Boolean(proto.satisfied),
    detail: proto.detail || '',
    ...(proto.installHint ? { installHint: proto.installHint } : {}),
  };
}

function mapLocalVerifyProfileFromProto(
  proto: ProtoLocalVerifyProfile
): LocalVerifyProfile {
  return {
    level: mapLocalVerifyLevelFromProto(proto.level) ?? 'safe',
    ready: Boolean(proto.ready),
    supportsChallenge: Boolean(proto.supportsChallenge),
    requirements: (proto.requirements || []).map(mapRequirementCheckFromProto),
    activeCommands: proto.activeCommands ? [...proto.activeCommands] : [],
    skippedCommands: proto.skippedCommands ? [...proto.skippedCommands] : [],
  };
}

function mapContainerRuntimeProfileFromProto(
  proto: ProtoContainerRuntimeProfile | undefined
): ContainerRuntimeProfile {
  if (!proto) {
    return {
      supported: false,
      state: 'unsupported',
      ready: false,
      supportsChallenge: false,
      requirements: [],
      activeCommands: [],
    };
  }
  return {
    supported: Boolean(proto.supported),
    state: mapContainerProfileStateFromProto(proto.state),
    ready: Boolean(proto.ready),
    ...(proto.image ? { image: proto.image } : {}),
    supportsChallenge: Boolean(proto.supportsChallenge),
    requirements: (proto.requirements || []).map(mapRequirementCheckFromProto),
    activeCommands: proto.activeCommands ? [...proto.activeCommands] : [],
  };
}

export function mapScaffoldSpecFromProto(
  proto: ProtoThinkStateScaffoldSpec | undefined
): ThinkStateScaffoldSpec {
  const recommendedRuntime = proto
    ? mapScaffoldRuntimeFromProto(proto.recommendedRuntime)
    : undefined;
  const currentRootRuntime = proto
    ? mapScaffoldRuntimeFromProto(proto.currentRootRuntime)
    : undefined;
  const recommendedLocalVerify = proto
    ? mapLocalVerifyLevelFromProto(proto.recommendedLocalVerify)
    : undefined;
  const currentLocalVerify = proto
    ? mapLocalVerifyLevelFromProto(proto.currentLocalVerify)
    : undefined;

  return {
    spaceId: proto?.spaceId || '',
    sourceRoot: proto?.sourceRoot || 'main',
    thinkState: proto?.thinkState || '',
    hasToolchain: Boolean(proto?.hasToolchain),
    ...(recommendedRuntime ? { recommendedRuntime } : {}),
    ...(currentRootRuntime ? { currentRootRuntime } : {}),
    ...(recommendedLocalVerify ? { recommendedLocalVerify } : {}),
    ...(currentLocalVerify ? { currentLocalVerify } : {}),
    scaffoldDirectories: proto?.scaffoldDirectories ? [...proto.scaffoldDirectories] : [],
    configTargetPath: proto?.configTargetPath || '',
    configExistsOnDisk: Boolean(proto?.configExistsOnDisk),
    configYaml: proto?.configYaml || '',
    defaultConfigYaml: proto?.defaultConfigYaml || '',
    container: mapContainerRuntimeProfileFromProto(proto?.container),
    localProfiles: (proto?.localProfiles || []).map(mapLocalVerifyProfileFromProto),
  };
}

export function mapChallengeTriggerFromProto(
  trigger: ProtoChallengeTrigger
): ChallengeTrigger | '' {
  switch (trigger) {
    case ProtoChallengeTrigger.OFF:
      return 'off';
    case ProtoChallengeTrigger.ON_DEMAND:
      return 'on_demand';
    case ProtoChallengeTrigger.AUTO_BEFORE_REVIEW:
      return 'auto_before_review';
    case ProtoChallengeTrigger.UNSPECIFIED:
    default:
      return '';
  }
}

export function mapChallengeTriggerToProto(
  trigger: ChallengeTrigger | '' | undefined
): ProtoChallengeTrigger {
  switch (trigger) {
    case 'off':
      return ProtoChallengeTrigger.OFF;
    case 'on_demand':
      return ProtoChallengeTrigger.ON_DEMAND;
    case 'auto_before_review':
      return ProtoChallengeTrigger.AUTO_BEFORE_REVIEW;
    default:
      return ProtoChallengeTrigger.UNSPECIFIED;
  }
}

export function mapChallengeRetentionFromProto(
  retention: ProtoChallengeRetention
): ChallengeRetention | '' {
  switch (retention) {
    case ProtoChallengeRetention.EPHEMERAL:
      return 'ephemeral';
    case ProtoChallengeRetention.KEEP_ON_FIX:
      return 'keep_on_fix';
    case ProtoChallengeRetention.KEEP_ALWAYS:
      return 'keep_always';
    case ProtoChallengeRetention.UNSPECIFIED:
    default:
      return '';
  }
}

export function mapChallengeRetentionToProto(
  retention: ChallengeRetention | '' | undefined
): ProtoChallengeRetention {
  switch (retention) {
    case 'ephemeral':
      return ProtoChallengeRetention.EPHEMERAL;
    case 'keep_on_fix':
      return ProtoChallengeRetention.KEEP_ON_FIX;
    case 'keep_always':
      return ProtoChallengeRetention.KEEP_ALWAYS;
    default:
      return ProtoChallengeRetention.UNSPECIFIED;
  }
}

function mapFallbackPolicyFromProto(
  policy: ProtoLlmFallbackPolicy
): LLMFallbackPolicy {
  switch (policy) {
    case ProtoLlmFallbackPolicy.ASK:
      return 'ask';
    case ProtoLlmFallbackPolicy.ALWAYS:
      return 'always';
    case ProtoLlmFallbackPolicy.LEASE:
      return 'lease';
    case ProtoLlmFallbackPolicy.DISABLED:
      return 'disabled';
    case ProtoLlmFallbackPolicy.UNSPECIFIED:
    default:
      return '';
  }
}

function mapFallbackPolicyToProto(
  policy: LLMFallbackPolicy | undefined
): ProtoLlmFallbackPolicy {
  switch (policy) {
    case 'ask':
      return ProtoLlmFallbackPolicy.ASK;
    case 'always':
      return ProtoLlmFallbackPolicy.ALWAYS;
    case 'lease':
      return ProtoLlmFallbackPolicy.LEASE;
    case 'disabled':
      return ProtoLlmFallbackPolicy.DISABLED;
    default:
      return ProtoLlmFallbackPolicy.UNSPECIFIED;
  }
}

function mapImagePolicyFromProto(policy: ProtoImagePolicy): ImagePolicy {
  switch (policy) {
    case ProtoImagePolicy.ALWAYS:
      return 'always';
    case ProtoImagePolicy.ON_APPROVE:
      return 'on_approve';
    case ProtoImagePolicy.NEVER:
      return 'never';
    case ProtoImagePolicy.UNSPECIFIED:
    default:
      return '';
  }
}

function mapImagePolicyToProto(
  policy: ImagePolicy | undefined
): ProtoImagePolicy {
  switch (policy) {
    case 'always':
      return ProtoImagePolicy.ALWAYS;
    case 'on_approve':
      return ProtoImagePolicy.ON_APPROVE;
    case 'never':
      return ProtoImagePolicy.NEVER;
    default:
      return ProtoImagePolicy.UNSPECIFIED;
  }
}

function mapComposerCommandKindFromProto(
  kind: ProtoComposerCommandKind
): ComposerCommandKind {
  switch (kind) {
    case ProtoComposerCommandKind.TEMPLATE:
      return 'template';
    case ProtoComposerCommandKind.MODE:
    case ProtoComposerCommandKind.UNSPECIFIED:
    default:
      return 'mode';
  }
}

function mapComposerCommandFromProto(cmd: ProtoComposerCommand): ComposerCommand {
  const subcommands =
    cmd.subcommands && cmd.subcommands.length > 0
      ? cmd.subcommands.map(mapComposerCommandFromProto)
      : undefined;

  return {
    id: cmd.id,
    slash: cmd.slash,
    ...(cmd.aliases && cmd.aliases.length > 0 ? { aliases: [...cmd.aliases] } : {}),
    label: cmd.label,
    description: cmd.description,
    ...(cmd.placeholder ? { placeholder: cmd.placeholder } : {}),
    kind: mapComposerCommandKindFromProto(cmd.kind),
    ...(cmd.role ? { role: cmd.role } : {}),
    ...(cmd.flow ? { flow: cmd.flow } : {}),
    ...(cmd.prompt ? { prompt: cmd.prompt } : {}),
    ...(cmd.requireArg ? { requireArg: true } : {}),
    ...(subcommands ? { subcommands } : {}),
  };
}

export function mapAvailableSpaces(payload: AvailableSpaces): SpaceInfo[] {
  return payload.spaces.map((space) => ({
    id: space.id,
    name: space.name,
    isConfigured: space.isConfigured,
  }));
}

export class SpaceRestFacade {
  static parseAppConfig(raw: unknown): AppConfig {
    const proto = decodeProto(AppConfigSchema, raw);
    return {
      supportedThinkStates: proto.supportedThinkStates
        ? [...proto.supportedThinkStates]
        : [],
    };
  }

  static parseSpaces(raw: unknown): SpaceInfo[] {
    const proto = decodeProto(AvailableSpacesSchema, raw);
    return (proto.spaces || []).map((s) => ({
      id: s.id,
      name: s.name || s.id,
      isConfigured: Boolean(s.isConfigured),
    }));
  }

  static parseSpaceInfo(raw: unknown): SpaceInfo {
    const proto = decodeProto(SpaceInfoSchema, raw);
    return {
      id: proto.id || '',
      name: proto.name || proto.id || '',
      isConfigured: Boolean(proto.isConfigured),
    };
  }

  static buildCreateSpaceBody(input: CreateSpaceInput): JsonValue {
    const msg = create(CreateSpaceRequestSchema, {
      ...(input.id?.trim() ? { id: input.id.trim() } : {}),
      name: (input.name || '').trim(),
      ...(input.thinkState?.trim() ? { thinkState: input.thinkState.trim() } : {}),
    });
    return toJson(CreateSpaceRequestSchema, msg);
  }

  static parseChatList(raw: unknown): ChatMeta[] {
    const proto = decodeProto(ChatMetaListSchema, raw);
    return (proto.chats || []).map(mapProtoChatMeta);
  }

  static parseChatMeta(raw: unknown): ChatMeta {
    return mapProtoChatMeta(decodeProto(ChatMetaSchema, raw));
  }

  static buildCreateChatBody(input: string | CreateChatInput): JsonValue {
    if (typeof input === 'string') {
      const msg = create(CreateChatRequestSchema, { name: input.trim() });
      return toJson(CreateChatRequestSchema, msg);
    }
    const msg = create(CreateChatRequestSchema, {
      name: (input.name || '').trim(),
      ...(input.sourceRoot?.trim() ? { sourceRoot: input.sourceRoot.trim() } : {}),
      ...(input.activeThinkState?.trim()
        ? { activeThinkState: input.activeThinkState.trim() }
        : {}),
      ...(input.focusPrompt?.trim() ? { focusPrompt: input.focusPrompt.trim() } : {}),
    });
    return toJson(CreateChatRequestSchema, msg);
  }

  static parseSpaceSettings(raw: unknown): SpaceSettings {
    const proto = decodeProto(SpaceSettingsSchema, raw);
    let llmFallback: LLMFallbackConfig | undefined;
    if (proto.llmFallback) {
      const policy = mapFallbackPolicyFromProto(proto.llmFallback.policy);
      const until = (proto.llmFallback.until || '').trim();
      const disabled = Boolean(proto.llmFallback.disabled);
      if (disabled || policy || until) {
        llmFallback = {
          ...(disabled ? { disabled: true } : {}),
          ...(policy ? { policy } : {}),
          ...(until ? { until } : {}),
        };
      }
    }

    const imagePolicy = mapImagePolicyFromProto(proto.imagePolicy);

    return {
      reviewPolicy: {
        active: proto.reviewPolicy ? Boolean(proto.reviewPolicy.active) : true,
        minTokens: proto.reviewPolicy?.minTokens ?? 200,
        includePersona: Boolean(proto.reviewPolicy?.includePersona),
      },
      workerReviewPolicy: {
        active: proto.workerReviewPolicy ? Boolean(proto.workerReviewPolicy.active) : true,
        minTokens: proto.workerReviewPolicy?.minTokens ?? 200,
        includePersona: Boolean(proto.workerReviewPolicy?.includePersona),
      },
      ...(proto.bundle
        ? {
            bundle: {
              maxWorkingMemoryEvents: proto.bundle.maxWorkingMemoryEvents || undefined,
              includeMapbookOnBoot: Boolean(proto.bundle.includeMapbookOnBoot),
            },
          }
        : {}),
      ...(llmFallback ? { llmFallback } : {}),
      allowGuidedEpic: proto.allowGuidedEpic,
      allowAgenticEpic: Boolean(proto.allowAgenticEpic),
      guidedAutoContinueSeconds: Math.max(0, proto.guidedAutoContinueSeconds ?? 300),
      challengeTrigger: mapChallengeTriggerFromProto(proto.challengeTrigger),
      challengeRetention: mapChallengeRetentionFromProto(proto.challengeRetention),
      ...(imagePolicy ? { imagePolicy } : {}),
    };
  }

  static buildSpaceSettingsBody(settings: SpaceSettings): JsonValue {
    const msg = create(SpaceSettingsSchema, {
      reviewPolicy: create(ReviewPolicySettingsSchema, {
        active: settings.reviewPolicy.active,
        minTokens: settings.reviewPolicy.minTokens,
        includePersona: settings.reviewPolicy.includePersona,
      }),
      workerReviewPolicy: create(ReviewPolicySettingsSchema, {
        active: settings.workerReviewPolicy.active,
        minTokens: settings.workerReviewPolicy.minTokens,
        includePersona: settings.workerReviewPolicy.includePersona,
      }),
      ...(settings.bundle
        ? {
            bundle: create(BundleSettingsSchema, {
              maxWorkingMemoryEvents: settings.bundle.maxWorkingMemoryEvents ?? 0,
              includeMapbookOnBoot: settings.bundle.includeMapbookOnBoot,
            }),
          }
        : {}),
      ...(settings.llmFallback
        ? {
            llmFallback: create(LLMFallbackSettingsSchema, {
              disabled: Boolean(settings.llmFallback.disabled),
              policy: mapFallbackPolicyToProto(settings.llmFallback.policy),
              until: (settings.llmFallback.until || '').trim(),
            }),
          }
        : {}),
      allowGuidedEpic: settings.allowGuidedEpic,
      allowAgenticEpic: settings.allowAgenticEpic,
      guidedAutoContinueSeconds: Math.max(0, Math.round(settings.guidedAutoContinueSeconds)),
      challengeTrigger: mapChallengeTriggerToProto(settings.challengeTrigger),
      challengeRetention: mapChallengeRetentionToProto(settings.challengeRetention),
      imagePolicy: mapImagePolicyToProto(settings.imagePolicy),
    });
    return toJson(SpaceSettingsSchema, msg);
  }

  static parseSpaceModels(raw: unknown): SpaceModelsCatalog {
    const proto = decodeProto(SpaceModelsCatalogSchema, raw);
    const availableModels: AvailableModel[] = (proto.availableModels || [])
      .filter((m) => Boolean(m && (m.id || m.name)))
      .map((m) => ({
        id: (m.id || m.name || '').trim(),
        family: (m.family || 'gemini').trim(),
        name: (m.name || m.id || '').trim(),
        ...(m.description?.trim() ? { description: m.description.trim() } : {}),
      }));

    return {
      availableModels,
      defaultRouter: (proto.defaultRouter || '').trim() || 'off',
    };
  }

  static parseSpaceShortcuts(raw: unknown): SpaceShortcutsCatalog {
    const proto = decodeProto(SpaceShortcutsCatalogSchema, raw);
    const shortcuts: ThinkStateShortcut[] = (proto.shortcuts || []).map((sc) => ({
      id: sc.id,
      ...(sc.slash ? { slash: sc.slash } : {}),
      label: sc.label,
      ...(sc.description ? { description: sc.description } : {}),
      ...(sc.role ? { role: sc.role } : {}),
      ...(sc.flow ? { flow: sc.flow } : {}),
      prompt: sc.prompt,
    }));

    const commands: ComposerCommand[] = (proto.commands || []).map(
      mapComposerCommandFromProto
    );

    const modePresets: ComposerModePreset[] = (proto.modePresets || []).map((p) => {
      const defaultStrategy = mapContextStrategyFromProto(p.defaultStrategy);
      return {
        id: p.id,
        label: p.label || p.id,
        ...(p.description ? { description: p.description } : {}),
        ...(p.role ? { role: p.role } : {}),
        ...(p.model ? { model: p.model } : {}),
        ...(p.thinking ? { thinking: p.thinking } : {}),
        ...(defaultStrategy ? { defaultStrategy } : {}),
      };
    });

    return {
      ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
      thinkState: proto.thinkState || 'intake',
      hasChatRole: Boolean(proto.hasChatRole),
      supportsChallenge: Boolean(proto.supportsChallenge),
      defaultChallengeTrigger: mapChallengeTriggerFromProto(proto.defaultChallengeTrigger),
      defaultChallengeRetention: mapChallengeRetentionFromProto(
        proto.defaultChallengeRetention
      ),
      shortcuts,
      commands,
      ...(modePresets.length > 0 ? { modePresets } : {}),
    };
  }

  static parseSpaceStrategies(raw: unknown): SpaceStrategiesCatalog {
    const proto = decodeProto(SpaceStrategiesCatalogSchema, raw);
    const presets: StrategyPreset[] = (proto.presets || []).map((p) => ({
      id: p.id || '',
      label: p.label || p.id || '',
      description: p.description || '',
      taggingProfile: p.taggingProfile || 'cohesive',
      digestProfile: p.digestProfile || 'continuous',
      cadence: mapTagCadenceFromProto(p.cadence),
      autoStampEpoch: Boolean(p.autoStampEpoch),
      fastDepth: p.fastDepth && p.fastDepth > 0 ? p.fastDepth : 2,
    }));

    return {
      spaceStrategy: mapGraphStrategyConfigFromProto(proto.spaceStrategy),
      effectiveStrategy: mapGraphStrategyConfigFromProto(proto.effectiveStrategy),
      presets,
    };
  }

  static buildApplyStrategyBody(input: ApplyStrategyInput): JsonValue {
    const msg = create(ApplyStrategyRequestSchema, {
      ...(input.chatId?.trim() ? { chatId: input.chatId.trim() } : {}),
      scope: mapStrategyScopeToProto(input.scope),
      ...(input.presetId?.trim() ? { presetId: input.presetId.trim() } : {}),
      ...(input.taggingProfile?.trim()
        ? { taggingProfile: input.taggingProfile.trim() }
        : {}),
      ...(input.digestProfile?.trim()
        ? { digestProfile: input.digestProfile.trim() }
        : {}),
      ...(input.pinnedTags && input.pinnedTags.length > 0
        ? { pinnedTags: input.pinnedTags.map((t) => t.trim()).filter(Boolean) }
        : {}),
      ...(input.userIntent?.trim() ? { userIntent: input.userIntent.trim() } : {}),
    });
    return toJson(ApplyStrategyRequestSchema, msg);
  }

  static parseApplyStrategyResponse(raw: unknown): ApplyStrategyResult {
    const proto = decodeProto(ApplyStrategyResponseSchema, raw);
    return {
      scope: mapStrategyScopeFromProto(proto.scope),
      presetId: proto.presetId || '',
      taggingProfile: proto.taggingProfile || '',
      digestProfile: proto.digestProfile || '',
      pinnedTags: proto.pinnedTags ? [...proto.pinnedTags] : [],
      writtenFiles: proto.writtenFiles ? [...proto.writtenFiles] : [],
      summary: proto.summary || '',
      tailored: Boolean(proto.tailored),
    };
  }

  static parseScaffoldSpec(raw: unknown): ThinkStateScaffoldSpec {
    return mapScaffoldSpecFromProto(decodeProto(ThinkStateScaffoldSpecSchema, raw));
  }

  static buildSaveThinkStateConfigBody(req: SaveThinkStateConfigRequest): JsonValue {
    const msg = create(SaveThinkStateConfigRequestSchema, {
      ...(req.sourceRoot?.trim() ? { sourceRoot: req.sourceRoot.trim() } : {}),
      selectedRuntime: mapScaffoldRuntimeToProto(req.selectedRuntime),
      localVerify: mapLocalVerifyLevelToProto(req.localVerify),
      configYaml: req.configYaml ?? '',
    });
    return toJson(SaveThinkStateConfigRequestSchema, msg);
  }

  static parseContainerReadiness(raw: unknown): ContainerReadinessStatus {
    const proto = decodeProto(ContainerReadinessResponseSchema, raw);
    const state =
      proto.state !== ProtoContainerProfileState.UNSPECIFIED
        ? mapContainerProfileStateFromProto(proto.state)
        : undefined;
    return {
      spaceId: proto.spaceId || '',
      ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
      thinkState: proto.thinkState || '',
      ready: Boolean(proto.ready),
      ...(state ? { state } : {}),
      ...(proto.endpoint ? { endpoint: proto.endpoint } : {}),
      ...(proto.image ? { image: proto.image } : {}),
      message: proto.message || '',
      requirements: (proto.requirements || []).map(mapRequirementCheckFromProto),
    };
  }
}