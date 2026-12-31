import {
  create,
  DescMessage,
  fromJson,
  JsonValue,
  MessageShape,
  toJson,
} from '@bufbuild/protobuf';
import {
  BatchUpdateEventTagsRequestSchema,
  BatchUpdateEventTagsResponseSchema,
  CompiledBundle as ProtoCompiledBundle,
  ContextDelta as ProtoContextDelta,
  ContextRecipe as ProtoContextRecipe,
  ContextRecipeListSchema,
  DetachEventRequestSchema,
  DigestListSchema,
  DigestMetaSchema,
  GraphEventListSchema,
  PatchDigestRequestSchema,
  PinEventRequestSchema,
  RecipeInspectionResponseSchema,
  WSEvent,
} from '@org/llm-core-protos';
import {
  AppEvent,
  BatchUpdateEventTagsInput,
  BranchJoinMode,
  CompiledThinkBundle,
  ContextRecipeComparison,
  ContextRecipeDelta,
  ContextRecipeMeta,
  DelegationStrategy,
  DigestMeta,
  EpicGraphPlan,
  FlowRecoveryDecision,
  GraphEvent,
  ModelFallbackAction,
  ModelFallbackScope,
  PatchDigestInput,
  PhaseGateAction,
  RetryTurnOptions,
  ScaffoldDecisionInput,
  StartAsideOptions,
  SubmitAsidePromptOptions,
  SubmitPromptOptions,
} from '@org/llm-domain-chat';
import { ChallengeRetention } from '@org/llm-domain-thinkspace';
import {
  mapAvailableSpaces,
  mapScaffoldSpecFromProto,
} from '@org/llm-facade-thinkspace';
import {
  mapConfigScopeFromProto,
  mapDigestMetaFromProto,
  mapFileContextDeltaStatusFromProto,
  mapProjectionCoordinateFromProto,
  mapRecipeInspectionModeFromProto,
} from './mappers/shared.mappers';
import {
  mapGraphEvent,
  mapSyncHistory,
  mapSyncSubGraph,
} from './mappers/graph.mappers';
import {
  mapAsideRejoined,
  mapAsideStarted,
  mapChatRuntimeState,
  mapDigestsUpserted,
  mapPreviewContext,
  mapRequestFlowRecovery,
  mapRequestModelFallback,
  mapRequestPhaseGate,
  mapRequestPlanReview,
  mapRequestReview,
  mapTelemetryEvent,
} from './mappers/inbound.mappers';
import {
  buildApproveContextEvent,
  buildCancelAsideTurnEvent,
  buildCancelTurnEvent,
  buildFlowRecoveryDecisionEvent,
  buildForkChatEvent,
  buildInlineEditEvent,
  buildLoadHistoryEvent,
  buildLoadSubGraphEvent,
  buildModelFallbackDecisionEvent,
  buildParkAsideEvent,
  buildPausePhaseGateEvent,
  buildPhaseGateDecisionEvent,
  buildPlanReviewDecisionEvent,
  buildRejoinAsideEvent,
  buildRetryTurnEvent,
  buildReviewDecisionEvent,
  buildScaffoldDecisionEvent,
  buildSelectStrategyEvent,
  buildStartAsideEvent,
  buildSubmitAsidePromptEvent,
  buildSubmitPromptEvent,
  buildSwitchBranchEvent,
} from './mappers/outbound.mappers';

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

function mapProtoContextRecipe(proto: ProtoContextRecipe | undefined): ContextRecipeMeta {
  const summary = proto?.tokenSummary;
  const configScope = mapConfigScopeFromProto(proto?.configScope);
  return {
    id: proto?.id || '',
    targetNodeId: proto?.targetNodeId || '',
    ...(proto?.catalystNodeId ? { catalystNodeId: proto.catalystNodeId } : {}),
    subGraphName: proto?.subGraphName || '',
    role: proto?.role || '',
    ...(proto?.intention ? { intention: proto.intention } : {}),
    model: proto?.model || '',
    ...(proto?.thinking ? { thinking: proto.thinking } : {}),
    ...(proto?.contextStrategy ? { contextStrategy: proto.contextStrategy } : {}),
    ...(proto?.routerMode ? { routerMode: proto.routerMode } : {}),
    ...(proto?.routingReason ? { routingReason: proto.routingReason } : {}),
    ...(proto?.cacheAffinityHit ? { cacheAffinityHit: true } : {}),
    thinkState: proto?.thinkState || '',
    ...(configScope ? { configScope } : {}),
    ...(proto?.configBlobSha ? { configBlobSha: proto.configBlobSha } : {}),
    iteration: proto?.iteration ?? 0,
    createdAt: proto?.createdAt || '',
    workbenchHeads: proto?.workbenchHeads ? { ...proto.workbenchHeads } : {},
    primaryFocus: proto?.primaryFocus ? [...proto.primaryFocus] : [],
    relatedContext: proto?.relatedContext ? [...proto.relatedContext] : [],
    dormantLenses: proto?.dormantLenses ? [...proto.dormantLenses] : [],
    ...(proto?.droppedDigestIds && proto.droppedDigestIds.length > 0
      ? { droppedDigestIds: [...proto.droppedDigestIds] }
      : {}),
    droppedNodeIds: proto?.droppedNodeIds ? [...proto.droppedNodeIds] : [],
    droppedFilePaths: proto?.droppedFilePaths ? [...proto.droppedFilePaths] : [],
    tokenSummary: {
      rulesTokens: summary?.rulesTokens ?? 0,
      mapbookTokens: summary?.mapbookTokens ?? 0,
      ...(summary?.stableMemoryTokens ? { stableMemoryTokens: summary.stableMemoryTokens } : {}),
      ...(summary?.recalledTokens ? { recalledTokens: summary.recalledTokens } : {}),
      longTermTokens: summary?.longTermTokens ?? 0,
      workingMemTokens: summary?.workingMemTokens ?? 0,
      catalystTokens: summary?.catalystTokens ?? 0,
      ...(summary?.inTurnTokens ? { inTurnTokens: summary.inTurnTokens } : {}),
      workbenchTokens: summary?.workbenchTokens ?? 0,
      totalTokens: summary?.totalTokens ?? 0,
      ...(summary?.promptTokens ? { promptTokens: summary.promptTokens } : {}),
      ...(summary?.cachedTokens ? { cachedTokens: summary.cachedTokens } : {}),
      ...(summary?.thoughtsTokens ? { thoughtsTokens: summary.thoughtsTokens } : {}),
      ...(summary?.outputTokens ? { outputTokens: summary.outputTokens } : {}),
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
    ...(proto?.stableMemory && proto.stableMemory.length > 0
      ? { stableMemory: [...proto.stableMemory] }
      : {}),
    ...(proto?.recalledMemory && proto.recalledMemory.length > 0
      ? { recalledMemory: [...proto.recalledMemory] }
      : {}),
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
    ...(proto?.contextStrategy ? { contextStrategy: proto.contextStrategy } : {}),
  };
}

function mapProtoContextDelta(proto: ProtoContextDelta): ContextRecipeDelta {
  const oldConfigScope = mapConfigScopeFromProto(proto.oldConfigScope);
  const newConfigScope = mapConfigScopeFromProto(proto.newConfigScope);
  return {
    identical: Boolean(proto.identical),
    configChanged: Boolean(proto.configChanged),
    ...(oldConfigScope ? { oldConfigScope } : {}),
    ...(newConfigScope ? { newConfigScope } : {}),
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
      status: mapFileContextDeltaStatusFromProto(fd.status),
      oldTokens: fd.oldTokens ?? 0,
      newTokens: fd.newTokens ?? 0,
    })),
    tokenDelta: proto.tokenDelta ?? 0,
  };
}

export class ChatWsFacade {
  static toDomain(protocolBufferEvent: WSEvent): AppEvent | null {
    if (!protocolBufferEvent.payload || protocolBufferEvent.payload.case === undefined) {
      return null;
    }

    switch (protocolBufferEvent.payload.case) {
      case 'chatStream': {
        const val = protocolBufferEvent.payload.value;
        const coord = mapProjectionCoordinateFromProto(val.coordinate);
        return {
          type: 'chat_stream',
          nodeId: val.nodeId,
          text: val.text,
          ...(coord ? { coordinate: coord } : {}),
        };
      }

      case 'asideStarted':
        return {
          type: 'aside_started',
          ...mapAsideStarted(protocolBufferEvent.payload.value),
        };

      case 'asideRejoined':
        return {
          type: 'aside_rejoined',
          ...mapAsideRejoined(protocolBufferEvent.payload.value),
        };

      case 'digestsUpserted':
        return {
          type: 'digests_upserted',
          ...mapDigestsUpserted(protocolBufferEvent.payload.value),
        };

      case 'chatRuntimeState':
        return {
          type: 'chat_runtime_state',
          ...mapChatRuntimeState(protocolBufferEvent.payload.value),
        };

      case 'requestStrategy': {
        const val = protocolBufferEvent.payload.value;
        return {
          type: 'request_strategy',
          active: val.active,
          canChallenge: Boolean(val.canChallenge),
          ...(val.canMerge ? { canMerge: true } : {}),
        };
      }

      case 'requestReview':
        return {
          type: 'request_review',
          ...mapRequestReview(protocolBufferEvent.payload.value),
        };

      case 'requestScaffold': {
        const val = protocolBufferEvent.payload.value;
        return {
          type: 'request_scaffold',
          reasoning: val.reasoning || '',
          spec: mapScaffoldSpecFromProto(val.spec),
        };
      }

      case 'requestPhaseGate':
        return {
          type: 'request_phase_gate',
          gate: mapRequestPhaseGate(protocolBufferEvent.payload.value),
        };

      case 'requestPlanReview':
        return {
          type: 'request_plan_review',
          review: mapRequestPlanReview(protocolBufferEvent.payload.value),
        };

      case 'requestModelFallback':
        return {
          type: 'request_model_fallback',
          request: mapRequestModelFallback(protocolBufferEvent.payload.value),
        };

      case 'requestFlowRecovery':
        return {
          type: 'request_flow_recovery',
          request: mapRequestFlowRecovery(protocolBufferEvent.payload.value),
        };

      case 'availableSpaces':
        return {
          type: 'available_spaces',
          spaces: mapAvailableSpaces(protocolBufferEvent.payload.value),
        };

      case 'syncHistory':
        return {
          type: 'sync_history',
          ...mapSyncHistory(protocolBufferEvent.payload.value),
        };

      case 'syncSubGraph':
        return {
          type: 'sync_subgraph',
          ...mapSyncSubGraph(protocolBufferEvent.payload.value),
        };

      case 'previewContext':
        return {
          type: 'preview_context',
          context: mapPreviewContext(protocolBufferEvent.payload.value),
        };

      case 'telemetryEvent':
        return mapTelemetryEvent(protocolBufferEvent.payload.value);

      case 'streamedGraphEvent': {
        const protoGraphEvent = protocolBufferEvent.payload.value.event;
        if (!protoGraphEvent) return null;

        const mappedDomainEvent = mapGraphEvent(protoGraphEvent);
        if (!mappedDomainEvent) return null;

        return {
          type: 'streamed_graph_event',
          event: mappedDomainEvent,
          coordinate: {
            spaceId: protocolBufferEvent.payload.value.spaceId,
            chatId: protocolBufferEvent.payload.value.chatId,
            projectionId: protocolBufferEvent.payload.value.projectionId,
          },
        };
      }

      default:
        console.warn(
          `[ChatWsFacade] Unhandled inbound protocol buffer case: ${protocolBufferEvent.payload.case}`
        );
        return null;
    }
  }

  static createSubmitPrompt(
    text: string,
    spaceId: string,
    chatId: string,
    options?: SubmitPromptOptions
  ): WSEvent {
    return buildSubmitPromptEvent(text, spaceId, chatId, options);
  }

  static createStartAside(
    spaceId: string,
    chatId: string,
    options?: StartAsideOptions
  ): WSEvent {
    return buildStartAsideEvent(spaceId, chatId, options);
  }

  static createSubmitAsidePrompt(
    spaceId: string,
    chatId: string,
    asideBranch: string,
    text: string,
    options?: SubmitAsidePromptOptions
  ): WSEvent {
    return buildSubmitAsidePromptEvent(spaceId, chatId, asideBranch, text, options);
  }

  static createRejoinAside(
    spaceId: string,
    chatId: string,
    asideBranch: string,
    mode: BranchJoinMode = 'splice'
  ): WSEvent {
    return buildRejoinAsideEvent(spaceId, chatId, asideBranch, mode);
  }

  static createCancelAsideTurn(
    spaceId: string,
    chatId: string,
    asideBranch = ''
  ): WSEvent {
    return buildCancelAsideTurnEvent(spaceId, chatId, asideBranch);
  }

  static createParkAside(
    spaceId: string,
    chatId: string,
    asideBranch: string
  ): WSEvent {
    return buildParkAsideEvent(spaceId, chatId, asideBranch);
  }

  static createLoadHistory(
    spaceId: string,
    chatId: string,
    cursor: string,
    limit: number,
    digestLimit = 0
  ): WSEvent {
    return buildLoadHistoryEvent(spaceId, chatId, cursor, limit, digestLimit);
  }

  static createApproveContext(
    approved: boolean,
    retainedFilePaths: string[] = [],
    retainedHistoryIndices: number[] = [],
    branchInstructions: Record<string, string> = {},
    retainedDigestIndices?: number[]
  ): WSEvent {
    return buildApproveContextEvent(
      approved,
      retainedFilePaths,
      retainedHistoryIndices,
      branchInstructions,
      retainedDigestIndices
    );
  }

  static createSelectStrategy(
    strategy: DelegationStrategy,
    autoAccept = false,
    challengeRetention: ChallengeRetention | '' = ''
  ): WSEvent {
    return buildSelectStrategyEvent(strategy, autoAccept, challengeRetention);
  }

  static createReviewDecision(
    branch: string,
    accepted: boolean,
    reason = '',
    selectedBranches: string[] = []
  ): WSEvent {
    return buildReviewDecisionEvent(branch, accepted, reason, selectedBranches);
  }

  static createLoadSubGraph(spaceId: string, chatId: string, graphId: string): WSEvent {
    return buildLoadSubGraphEvent(spaceId, chatId, graphId);
  }

  static createScaffoldDecision(decision: ScaffoldDecisionInput): WSEvent {
    return buildScaffoldDecisionEvent(decision);
  }

  static createPhaseGateDecision(action: PhaseGateAction, guidance = ''): WSEvent {
    return buildPhaseGateDecisionEvent(action, guidance);
  }

  static createPausePhaseGate(paused: boolean): WSEvent {
    return buildPausePhaseGateEvent(paused);
  }

  static createPlanReviewDecision(
    approved: boolean,
    tunedPlan?: EpicGraphPlan,
    reason = ''
  ): WSEvent {
    return buildPlanReviewDecisionEvent(approved, tunedPlan, reason);
  }

  static createModelFallbackDecision(
    action: ModelFallbackAction,
    scope: ModelFallbackScope | '' = ''
  ): WSEvent {
    return buildModelFallbackDecisionEvent(action, scope);
  }

  static createFlowRecoveryDecision(decision: FlowRecoveryDecision): WSEvent {
    return buildFlowRecoveryDecisionEvent(decision);
  }

  static createForkChat(spaceId: string, chatId: string, targetEventId: string): WSEvent {
    return buildForkChatEvent(spaceId, chatId, targetEventId);
  }

  static createInlineEdit(
    spaceId: string,
    chatId: string,
    targetEventId: string,
    newText: string
  ): WSEvent {
    return buildInlineEditEvent(spaceId, chatId, targetEventId, newText);
  }

  static createSwitchBranch(spaceId: string, chatId: string, targetBranch: string): WSEvent {
    return buildSwitchBranchEvent(spaceId, chatId, targetBranch);
  }

  static createRetryTurn(
    spaceId: string,
    chatId: string,
    targetEventId: string,
    options?: RetryTurnOptions
  ): WSEvent {
    return buildRetryTurnEvent(spaceId, chatId, targetEventId, options);
  }

  static createCancelTurn(spaceId: string, chatId: string): WSEvent {
    return buildCancelTurnEvent(spaceId, chatId);
  }
}

export class ChatRestFacade {
  static parseGraphEvents(raw: unknown): GraphEvent[] {
    const proto = decodeProto(GraphEventListSchema, raw);
    return (proto.events || [])
      .map((ev) => mapGraphEvent(ev))
      .filter((ev): ev is GraphEvent => ev !== null);
  }

  static parseDigestList(raw: unknown): DigestMeta[] {
    const proto = decodeProto(DigestListSchema, raw);
    return (proto.digests || []).map(mapDigestMetaFromProto);
  }

  static parseDigestMeta(raw: unknown): DigestMeta {
    return mapDigestMetaFromProto(decodeProto(DigestMetaSchema, raw));
  }

 static buildPatchDigestBody(patch: PatchDigestInput): JsonValue {
    const msg = create(PatchDigestRequestSchema, {
      ...(patch.isSticky !== undefined ? { isSticky: patch.isSticky } : {}),
      ...(patch.title !== undefined ? { title: patch.title } : {}),
      ...(patch.tags && patch.tags.length > 0 ? { tags: [...patch.tags] } : {}),
      ...(patch.replaceTags ? { replaceTags: true } : {}),
    });
    return toJson(PatchDigestRequestSchema, msg);
  }

  static buildBatchUpdateEventTagsBody(input: BatchUpdateEventTagsInput): JsonValue {
    const msg = create(BatchUpdateEventTagsRequestSchema, {
      eventIds: input.eventIds.map((id) => id.trim()).filter(Boolean),
      ...(input.addTags && input.addTags.length > 0 ? { addTags: [...input.addTags] } : {}),
      ...(input.removeTags && input.removeTags.length > 0
        ? { removeTags: [...input.removeTags] }
        : {}),
      ...(input.replaceTags && input.replaceTags.length > 0
        ? { replaceTags: [...input.replaceTags] }
        : {}),
      ...(input.clearExisting ? { clearExisting: true } : {}),
    });
    return toJson(BatchUpdateEventTagsRequestSchema, msg);
  }

  static parseBatchUpdateEventTagsResponse(raw: unknown): GraphEvent[] {
    const proto = decodeProto(BatchUpdateEventTagsResponseSchema, raw);
    return (proto.events || [])
      .map((ev) => mapGraphEvent(ev))
      .filter((ev): ev is GraphEvent => ev !== null);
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

  static parseRecipeInspection(raw: unknown): ContextRecipeComparison {
    const proto = decodeProto(RecipeInspectionResponseSchema, raw);
    const currentConfigScope = mapConfigScopeFromProto(proto.currentConfigScope);
    return {
      mode: mapRecipeInspectionModeFromProto(proto.mode),
      recipe: mapProtoContextRecipe(proto.recipe),
      asSent: mapProtoCompiledBundle(proto.asSent),
      ...(proto.asNow ? { asNow: mapProtoCompiledBundle(proto.asNow) } : {}),
      ...(currentConfigScope ? { currentConfigScope } : {}),
      ...(proto.currentConfigSha ? { currentConfigSha: proto.currentConfigSha } : {}),
      ...(proto.delta ? { delta: mapProtoContextDelta(proto.delta) } : {}),
    };
  }

  static parseContextRecipeList(raw: unknown): ContextRecipeMeta[] {
    const proto = decodeProto(ContextRecipeListSchema, raw);
    return (proto.recipes || []).map(mapProtoContextRecipe);
  }
}