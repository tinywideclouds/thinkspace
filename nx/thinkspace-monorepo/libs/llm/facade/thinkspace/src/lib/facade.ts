import {
  create,
  DescMessage,
  fromJson,
  JsonValue,
  MessageShape,
  toJson,
} from '@bufbuild/protobuf';
import {
  AvailableSpaces,
  AvailableSpacesSchema,
  BundleSettingsSchema,
  ChatMeta as ProtoChatMeta,
  ChatMetaListSchema,
  ChatMetaSchema,
  CreateChatRequestSchema,
  LLMFallbackSettingsSchema,
  ReviewPolicySettingsSchema,
  SpaceSettingsSchema,
  SpaceShortcutsCatalogSchema,
} from '@org/llm-core-protos';
import {
  ChallengeRetention,
  ChallengeTrigger,
  ChatMeta,
  ComposerCommand,
  ComposerCommandKind,
  ImagePolicy,
  LLMFallbackConfig,
  LLMFallbackPolicy,
  SpaceInfo,
  SpaceSettings,
  SpaceShortcutsCatalog,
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
  };
}

function normalizeChallengeTrigger(raw?: string): ChallengeTrigger | '' {
  switch ((raw || '').trim().toLowerCase()) {
    case 'off':
      return 'off';
    case 'on_demand':
      return 'on_demand';
    case 'auto_before_review':
      return 'auto_before_review';
    default:
      return '';
  }
}

function normalizeChallengeRetention(raw?: string): ChallengeRetention | '' {
  switch ((raw || '').trim().toLowerCase()) {
    case 'ephemeral':
      return 'ephemeral';
    case 'keep_on_fix':
      return 'keep_on_fix';
    case 'keep_always':
      return 'keep_always';
    default:
      return '';
  }
}

function normalizeFallbackPolicy(raw?: string): LLMFallbackPolicy {
  switch ((raw || '').trim().toLowerCase()) {
    case 'ask':
      return 'ask';
    case 'always':
    case 'auto':
      return 'always';
    case 'lease':
      return 'lease';
    case 'disabled':
    case 'off':
    case 'never':
      return 'disabled';
    default:
      return '';
  }
}

function normalizeImagePolicy(raw?: string): ImagePolicy {
  switch ((raw || '').trim().toLowerCase()) {
    case 'always':
      return 'always';
    case 'on_approve':
      return 'on_approve';
    case 'never':
      return 'never';
    default:
      return '';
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
  static parseSpaces(raw: unknown): SpaceInfo[] {
    const proto = decodeProto(AvailableSpacesSchema, raw);
    return (proto.spaces || []).map((s) => ({
      id: s.id,
      name: s.name || s.id,
      isConfigured: Boolean(s.isConfigured),
    }));
  }

  static parseChatList(raw: unknown): ChatMeta[] {
    const proto = decodeProto(ChatMetaListSchema, raw);
    return (proto.chats || []).map(mapProtoChatMeta);
  }

  static parseChatMeta(raw: unknown): ChatMeta {
    return mapProtoChatMeta(decodeProto(ChatMetaSchema, raw));
  }

  static buildCreateChatBody(name: string): JsonValue {
    const msg = create(CreateChatRequestSchema, { name: name.trim() });
    return toJson(CreateChatRequestSchema, msg);
  }

  static parseSpaceSettings(raw: unknown): SpaceSettings {
    const proto = decodeProto(SpaceSettingsSchema, raw);
    let llmFallback: LLMFallbackConfig | undefined;
    if (proto.llmFallback) {
      const policy = normalizeFallbackPolicy(proto.llmFallback.policy);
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

    const imagePolicy = normalizeImagePolicy(proto.imagePolicy);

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
      challengeTrigger: normalizeChallengeTrigger(proto.challengeTrigger),
      challengeRetention: normalizeChallengeRetention(proto.challengeRetention),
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
              policy: normalizeFallbackPolicy(settings.llmFallback.policy),
              until: (settings.llmFallback.until || '').trim(),
            }),
          }
        : {}),
      allowGuidedEpic: settings.allowGuidedEpic,
      allowAgenticEpic: settings.allowAgenticEpic,
      guidedAutoContinueSeconds: Math.max(0, Math.round(settings.guidedAutoContinueSeconds)),
      challengeTrigger: settings.challengeTrigger || '',
      challengeRetention: settings.challengeRetention || '',
      imagePolicy: settings.imagePolicy || '',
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

    const commands: ComposerCommand[] = (proto.commands || []).map((cmd) => {
      const kind: ComposerCommandKind = cmd.kind === 'template' ? 'template' : 'mode';
      return {
        id: cmd.id,
        slash: cmd.slash,
        ...(cmd.aliases && cmd.aliases.length > 0 ? { aliases: [...cmd.aliases] } : {}),
        label: cmd.label,
        description: cmd.description,
        ...(cmd.placeholder ? { placeholder: cmd.placeholder } : {}),
        kind,
        ...(cmd.role ? { role: cmd.role } : {}),
        ...(cmd.flow ? { flow: cmd.flow } : {}),
        ...(cmd.prompt ? { prompt: cmd.prompt } : {}),
        ...(cmd.requireArg ? { requireArg: true } : {}),
      };
    });

    return {
      thinkState: proto.thinkState || 'intake',
      hasChatRole: Boolean(proto.hasChatRole),
      supportsChallenge: Boolean(proto.supportsChallenge),
      defaultChallengeTrigger: normalizeChallengeTrigger(proto.defaultChallengeTrigger),
      defaultChallengeRetention: normalizeChallengeRetention(proto.defaultChallengeRetention),
      shortcuts,
      commands,
    };
  }
}