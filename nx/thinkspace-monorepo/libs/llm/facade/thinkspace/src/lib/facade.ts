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
  AvailableSpaces,
  AvailableSpacesSchema,
  BundleSettingsSchema,
  ChallengeRetention as ProtoChallengeRetention,
  ChallengeTrigger as ProtoChallengeTrigger,
  ChatMeta as ProtoChatMeta,
  ChatMetaListSchema,
  ChatMetaSchema,
  ComposerCommandKind as ProtoComposerCommandKind,
  ContainerReadinessResponseSchema,
  CreateChatRequestSchema,
  CreateSpaceRequestSchema,
  ImagePolicy as ProtoImagePolicy,
  LlmFallbackPolicy as ProtoLlmFallbackPolicy,
  LLMFallbackSettingsSchema,
  ReviewPolicySettingsSchema,
  RuntimeKind as ProtoRuntimeKind,
  SaveThinkStateConfigRequestSchema,
  SpaceInfoSchema,
  SpaceSettingsSchema,
  SpaceShortcutsCatalogSchema,
  ThinkStateScaffoldPreviewSchema,
} from '@org/llm-core-protos';
import {
  AppConfig,
  ChallengeRetention,
  ChallengeTrigger,
  ChatMeta,
  ComposerCommand,
  ComposerCommandKind,
  ContainerReadinessStatus,
  CreateChatInput,
  CreateSpaceInput,
  ImagePolicy,
  LLMFallbackConfig,
  LLMFallbackPolicy,
  SaveThinkStateConfigRequest,
  ScaffoldRuntimeKind,
  SpaceInfo,
  SpaceSettings,
  SpaceShortcutsCatalog,
  ThinkStateScaffoldPreview,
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

    const commands: ComposerCommand[] = (proto.commands || []).map((cmd) => ({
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
    }));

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
    };
  }

  static parseScaffoldPreview(raw: unknown): ThinkStateScaffoldPreview {
    const proto = decodeProto(ThinkStateScaffoldPreviewSchema, raw);
    const defaultRuntime = mapScaffoldRuntimeFromProto(proto.defaultRuntime);
    const spaceRuntime = mapScaffoldRuntimeFromProto(proto.spaceRuntime);
    return {
      spaceId: proto.spaceId || '',
      ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
      thinkState: proto.thinkState || '',
      ...(defaultRuntime ? { defaultRuntime } : {}),
      ...(spaceRuntime ? { spaceRuntime } : {}),
      localSafeMode: Boolean(proto.localSafeMode),
      ...(proto.image ? { image: proto.image } : {}),
      scaffoldDirectories: proto.scaffoldDirectories ? [...proto.scaffoldDirectories] : [],
      configTargetPath: proto.configTargetPath || '',
      configExistsOnDisk: Boolean(proto.configExistsOnDisk),
      configYaml: proto.configYaml || '',
      defaultConfigYaml: proto.defaultConfigYaml || '',
      verifyCommands: proto.verifyCommands ? [...proto.verifyCommands] : [],
      localSafeVerifyCommands: proto.localSafeVerifyCommands
        ? [...proto.localSafeVerifyCommands]
        : [],
      skippedInLocalSafeCommands: proto.skippedInLocalSafeCommands
        ? [...proto.skippedInLocalSafeCommands]
        : [],
      dockerAvailable: Boolean(proto.dockerAvailable),
    };
  }

  static buildSaveThinkStateConfigBody(req: SaveThinkStateConfigRequest): JsonValue {
    const msg = create(SaveThinkStateConfigRequestSchema, {
      ...(req.sourceRoot?.trim() ? { sourceRoot: req.sourceRoot.trim() } : {}),
      configYaml: req.configYaml ?? '',
      selectedRuntime: mapScaffoldRuntimeToProto(req.selectedRuntime),
      ...(req.localSafeMode !== undefined ? { localSafeMode: req.localSafeMode } : {}),
    });
    return toJson(SaveThinkStateConfigRequestSchema, msg);
  }

  static parseContainerReadiness(raw: unknown): ContainerReadinessStatus {
    const proto = decodeProto(ContainerReadinessResponseSchema, raw);
    return {
      spaceId: proto.spaceId || '',
      ...(proto.sourceRoot ? { sourceRoot: proto.sourceRoot } : {}),
      thinkState: proto.thinkState || '',
      ready: Boolean(proto.ready),
      ...(proto.endpoint ? { endpoint: proto.endpoint } : {}),
      ...(proto.image ? { image: proto.image } : {}),
      message: proto.message || '',
    };
  }
}