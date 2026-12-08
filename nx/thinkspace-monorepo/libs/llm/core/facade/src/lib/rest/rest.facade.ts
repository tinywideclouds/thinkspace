import {
  create,
  DescMessage,
  fromJson,
  JsonValue,
  MessageShape,
  toJson,
} from '@bufbuild/protobuf';
import {
  AvailableSpacesSchema,
  BundleSettingsSchema,
  CandidateDiffResponseSchema,
  ChatMeta as ProtoChatMeta,
  ChatMetaListSchema,
  ChatMetaSchema,
  CompiledBundle as ProtoCompiledBundle,
  ContextDelta as ProtoContextDelta,
  ContextRecipe as ProtoContextRecipe,
  ContextRecipeListSchema,
  CreateChatRequestSchema,
  DetachEventRequestSchema,
  DigestListSchema,
  DigestMeta as ProtoDigestMeta,
  DigestMetaSchema,
  FilePreviewSchema,
  GraphEventListSchema,
  LLMFallbackSettingsSchema,
  PatchDigestRequestSchema,
  PinEventRequestSchema,
  RecipeInspectionResponseSchema,
  ReviewPolicySettingsSchema,
  SpaceSettingsSchema,
  SpaceShortcutsCatalogSchema,
  WorkbenchStatusSchema,
  WorkbenchTreeSchema,
} from '@org/llm-core-protos';
import { ChatMeta } from '../chat.models';
import { ChallengeRetention, ChallengeTrigger } from '../gates/gates.models';
import { mapFileChangeSummaries, mapGraphEvent } from '../graph/graph.mapper';
import { DigestMeta, GraphEvent } from '../graph/graph.models';
import {
  ComposerCommand,
  ComposerCommandKind,
  ImagePolicy,
  LLMFallbackConfig,
  LLMFallbackPolicy,
  SpaceInfo,
  SpaceSettings,
  SpaceShortcutsCatalog,
  ThinkStateShortcut,
} from '../spaces/spaces.models';
import {
  CandidateDiffResult,
  CompiledThinkBundle,
  ContextRecipeComparison,
  ContextRecipeDelta,
  ContextRecipeMeta,
  WorkbenchEntry,
  WorkbenchFilePreview,
  WorkbenchStatus,
} from './rest.models';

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

function mapProtoDigestMeta(proto: ProtoDigestMeta): DigestMeta {
  return {
    id: proto.id || '',
    ...(proto.title ? { title: proto.title } : {}),
    summary: proto.summary || '',
    isSticky: Boolean(proto.isSticky),
    tags: proto.tags ? [...proto.tags] : [],
    summarizedEvents: proto.summarizedEvents ? [...proto.summarizedEvents] : [],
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

function mapProtoContextRecipe(proto: ProtoContextRecipe | undefined): ContextRecipeMeta {
  const summary = proto?.tokenSummary;
  return {
    id: proto?.id || '',
    targetNodeId: proto?.targetNodeId || '',
    ...(proto?.catalystNodeId ? { catalystNodeId: proto.catalystNodeId } : {}),
    subGraphName: proto?.subGraphName || '',
    role: proto?.role || '',
    model: proto?.model || '',
    thinkState: proto?.thinkState || '',
    ...(proto?.configScope ? { configScope: proto.configScope } : {}),
    ...(proto?.configBlobSha ? { configBlobSha: proto.configBlobSha } : {}),
    iteration: proto?.iteration ?? 0,
    createdAt: proto?.createdAt || '',
    workbenchHeads: proto?.workbenchHeads ? { ...proto.workbenchHeads } : {},
    primaryFocus: proto?.primaryFocus ? [...proto.primaryFocus] : [],
    relatedContext: proto?.relatedContext ? [...proto.relatedContext] : [],
    dormantLenses: proto?.dormantLenses ? [...proto.dormantLenses] : [],
    droppedNodeIds: proto?.droppedNodeIds ? [...proto.droppedNodeIds] : [],
    droppedFilePaths: proto?.droppedFilePaths ? [...proto.droppedFilePaths] : [],
    tokenSummary: {
      rulesTokens: summary?.rulesTokens ?? 0,
      mapbookTokens: summary?.mapbookTokens ?? 0,
      longTermTokens: summary?.longTermTokens ?? 0,
      workingMemTokens: summary?.workingMemTokens ?? 0,
      catalystTokens: summary?.catalystTokens ?? 0,
      workbenchTokens: summary?.workbenchTokens ?? 0,
      totalTokens: summary?.totalTokens ?? 0,
    },
  };
}

function mapProtoCompiledBundle(proto: ProtoCompiledBundle | undefined): CompiledThinkBundle {
  return {
    persona: proto?.persona || '',
    formattingConstraints: proto?.formattingConstraints || '',
    mapbookLayers: (proto?.mapbookLayers || []).map((l) => ({
      layer: l.layer,
      content: l.content,
    })),
    longTermMemory: proto?.longTermMemory ? [...proto.longTermMemory] : [],
    workingMemory: (proto?.workingMemory || []).map((ev) => ({
      ...(ev.id ? { id: ev.id } : {}),
      role: ev.role,
      content: ev.content,
    })),
    catalyst: {
      ...(proto?.catalyst?.id ? { id: proto.catalyst.id } : {}),
      role: proto?.catalyst?.role || 'user',
      content: proto?.catalyst?.content || '',
    },
    workbench: (proto?.workbench || []).map((item) => ({
      path: item.path,
      content: item.content,
      tokenCount: item.tokenCount ?? 0,
    })),
    activeTags: proto?.activeTags ? [...proto.activeTags] : [],
  };
}

function mapProtoContextDelta(proto: ProtoContextDelta): ContextRecipeDelta {
  return {
    identical: Boolean(proto.identical),
    configChanged: Boolean(proto.configChanged),
    ...(proto.oldConfigScope ? { oldConfigScope: proto.oldConfigScope } : {}),
    ...(proto.newConfigScope ? { newConfigScope: proto.newConfigScope } : {}),
    personaChanged: Boolean(proto.personaChanged),
    formattingChanged: Boolean(proto.formattingChanged),
    changedMapbookLayers: proto.changedMapbookLayers ? [...proto.changedMapbookLayers] : [],
    addedLongTermCount: proto.addedLongTermCount ?? 0,
    removedLongTermCount: proto.removedLongTermCount ?? 0,
    workingMemoryOldCount: proto.workingMemoryOldCount ?? 0,
    workingMemoryNewCount: proto.workingMemoryNewCount ?? 0,
    workingMemoryChanged: Boolean(proto.workingMemoryChanged),
    catalystChanged: Boolean(proto.catalystChanged),
    fileDeltas: (proto.fileDeltas || []).map((fd) => ({
      path: fd.path,
      status: fd.status,
      oldTokens: fd.oldTokens ?? 0,
      newTokens: fd.newTokens ?? 0,
    })),
    tokenDelta: proto.tokenDelta ?? 0,
  };
}

export class RestFacade {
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

  static parseGraphEvents(raw: unknown): GraphEvent[] {
    const proto = decodeProto(GraphEventListSchema, raw);
    return (proto.events || [])
      .map((ev) => mapGraphEvent(ev))
      .filter((ev): ev is GraphEvent => ev !== null);
  }

  static parseDigestList(raw: unknown): DigestMeta[] {
    const proto = decodeProto(DigestListSchema, raw);
    return (proto.digests || []).map(mapProtoDigestMeta);
  }

  static parseDigestMeta(raw: unknown): DigestMeta {
    return mapProtoDigestMeta(decodeProto(DigestMetaSchema, raw));
  }

  static buildPatchDigestBody(patch: { isSticky?: boolean; title?: string }): JsonValue {
    const msg = create(PatchDigestRequestSchema, {
      ...(patch.isSticky !== undefined ? { isSticky: patch.isSticky } : {}),
      ...(patch.title !== undefined ? { title: patch.title } : {}),
    });
    return toJson(PatchDigestRequestSchema, msg);
  }

  static buildPinEventBody(patch: { pinUi?: boolean; pinContext?: boolean }): JsonValue {
    const msg = create(PinEventRequestSchema, {
      ...(patch.pinUi !== undefined ? { pinUi: patch.pinUi } : {}),
      ...(patch.pinContext !== undefined ? { pinContext: patch.pinContext } : {}),
    });
    return toJson(PinEventRequestSchema, msg);
  }

  static buildDetachEventBody(reason: string): JsonValue {
    const msg = create(DetachEventRequestSchema, { reason });
    return toJson(DetachEventRequestSchema, msg);
  }

  static parseWorkbenchStatus(raw: unknown): WorkbenchStatus {
    const proto = decodeProto(WorkbenchStatusSchema, raw);
    return {
      baseBranch: proto.baseBranch || 'main',
      currentRef: proto.currentRef || proto.baseBranch || 'main',
      isPreview: Boolean(proto.isPreview),
      previewCandidateId: proto.previewCandidateId || '',
      branches: proto.branches ? [...proto.branches] : [],
      activeCandidates: proto.activeCandidates ? [...proto.activeCandidates] : [],
      proposals: (proto.proposals || []).map((p) => ({
        candidateId: p.candidateId,
        status: p.status,
        commitSha: p.commitSha,
        message: p.message,
      })),
      heads: proto.heads ? { ...proto.heads } : {},
    };
  }

  static parseWorkbenchTree(raw: unknown): WorkbenchEntry[] {
    const proto = decodeProto(WorkbenchTreeSchema, raw);
    const ref = proto.ref || undefined;
    return (proto.entries || []).map((e) => ({
      path: e.path,
      name: e.name,
      isDir: Boolean(e.isDir),
      sizeBytes: Number(e.sizeBytes ?? 0),
      ...(ref ? { ref } : {}),
    }));
  }

  static parseFilePreview(raw: unknown): WorkbenchFilePreview {
    const proto = decodeProto(FilePreviewSchema, raw);
    return {
      path: proto.path || '',
      ref: proto.ref || '',
      content: proto.content || '',
      sizeBytes: Number(proto.sizeBytes ?? 0),
      truncated: Boolean(proto.truncated),
      isBinary: Boolean(proto.isBinary),
      language: proto.language || '',
    };
  }

  static parseCandidateDiff(raw: unknown): CandidateDiffResult {
    const proto = decodeProto(CandidateDiffResponseSchema, raw);
    return {
      candidateId: proto.candidateId || '',
      baseBranch: proto.baseBranch || 'main',
      diff: proto.diff || '',
      files: mapFileChangeSummaries(proto.files),
    };
  }

  static parseRecipeInspection(raw: unknown): ContextRecipeComparison {
    const proto = decodeProto(RecipeInspectionResponseSchema, raw);
    return {
      mode: proto.mode || 'compare',
      recipe: mapProtoContextRecipe(proto.recipe),
      asSent: mapProtoCompiledBundle(proto.asSent),
      ...(proto.asNow ? { asNow: mapProtoCompiledBundle(proto.asNow) } : {}),
      ...(proto.currentConfigScope ? { currentConfigScope: proto.currentConfigScope } : {}),
      ...(proto.currentConfigSha ? { currentConfigSha: proto.currentConfigSha } : {}),
      ...(proto.delta ? { delta: mapProtoContextDelta(proto.delta) } : {}),
    };
  }

  static parseContextRecipeList(raw: unknown): ContextRecipeMeta[] {
    const proto = decodeProto(ContextRecipeListSchema, raw);
    return (proto.recipes || []).map(mapProtoContextRecipe);
  }
}