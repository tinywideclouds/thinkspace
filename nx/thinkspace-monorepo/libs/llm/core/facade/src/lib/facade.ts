import { WSEvent } from '@org/llm-core-protos';
import {
  CandidateReviewOption,
  DelegationStrategy,
  ModelFallbackAction,
  ModelFallbackRequest,
  ModelFallbackScope,
  PhaseGateAction,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
} from './gates/gates.models';
import {
  buildApproveContextEvent,
  buildModelFallbackDecisionEvent,
  buildPausePhaseGateEvent,
  buildPhaseGateDecisionEvent,
  buildPlanReviewDecisionEvent,
  buildReviewDecisionEvent,
  buildScaffoldDecisionEvent,
  buildSelectStrategyEvent,
  mapPreviewContext,
  mapRequestModelFallback,
  mapRequestPhaseGate,
  mapRequestPlanReview,
  mapRequestReview,
} from './gates/gates.mapper';
import {
  AttentionFocus,
  DigestMeta,
  EpicGraphPlan,
  GraphEvent,
  ProjectionCoordinate,
} from './graph/graph.models';
import {
  buildForkChatEvent,
  buildInlineEditEvent,
  buildLoadHistoryEvent,
  buildLoadSubGraphEvent,
  buildSwitchBranchEvent,
  mapGraphEvent,
  mapSyncHistory,
  mapSyncSubGraph,
} from './graph/graph.mapper';
import { SpaceInfo } from './spaces/spaces.models';
import { mapAvailableSpaces } from './spaces/spaces.mapper';
import { TelemetryEvent } from './telemetry/telemetry.models';
import { mapTelemetryEvent } from './telemetry/telemetry.mapper';
import { SubmitPromptOptions } from './turns/turns.models';
import {
  buildCancelTurnEvent,
  buildRetryTurnEvent,
  buildSubmitPromptEvent,
} from './turns/turns.mapper';

export type AppEvent =
  | { type: 'chat_stream'; nodeId: string; text: string }
  | { type: 'request_strategy'; active: boolean; canChallenge: boolean }
  | {
      type: 'request_review';
      branch: string;
      prompt: string;
      candidates: CandidateReviewOption[];
    }
  | {
      type: 'request_scaffold';
      targetThinkState: string;
      reasoning: string;
      runtime?: string;
      image?: string;
      scaffoldDirectories?: string[];
    }
  | { type: 'request_phase_gate'; gate: PhaseGateState }
  | { type: 'request_plan_review'; review: PlanReviewRequest }
  | { type: 'request_model_fallback'; request: ModelFallbackRequest }
  | { type: 'available_spaces'; spaces: SpaceInfo[] }
  | {
      type: 'sync_history';
      recentEvents: GraphEvent[];
      digests: Record<string, DigestMeta>;
      focus: AttentionFocus;
      nextCursor: string;
      hasMore: boolean;
      coordinate: ProjectionCoordinate;
    }
  | { type: 'sync_subgraph'; events: GraphEvent[]; coordinate: ProjectionCoordinate }
  | { type: 'preview_context'; context: PreviewContext }
  | { type: 'streamed_graph_event'; event: GraphEvent; coordinate: ProjectionCoordinate }
  | TelemetryEvent;

export class LlmFacade {
  static toDomain(protocolBufferEvent: WSEvent): AppEvent | null {
    if (!protocolBufferEvent.payload || protocolBufferEvent.payload.case === undefined) {
      return null;
    }

    switch (protocolBufferEvent.payload.case) {
      case 'chatStream':
        return {
          type: 'chat_stream',
          nodeId: protocolBufferEvent.payload.value.nodeId,
          text: protocolBufferEvent.payload.value.text,
        };

      case 'requestStrategy':
        return {
          type: 'request_strategy',
          active: protocolBufferEvent.payload.value.active,
          canChallenge: Boolean(protocolBufferEvent.payload.value.canChallenge),
        };

      case 'requestReview':
        return {
          type: 'request_review',
          ...mapRequestReview(protocolBufferEvent.payload.value),
        };

      case 'requestScaffold': {
        const val = protocolBufferEvent.payload.value;
        const event: Extract<AppEvent, { type: 'request_scaffold' }> = {
          type: 'request_scaffold',
          targetThinkState: val.targetThinkState,
          reasoning: val.reasoning,
        };
        if (val.runtime) {
          event.runtime = val.runtime;
        }
        if (val.image) {
          event.image = val.image;
        }
        if (val.scaffoldDirectories && val.scaffoldDirectories.length > 0) {
          event.scaffoldDirectories = [...val.scaffoldDirectories];
        }
        return event;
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
          `[LlmFacade] Unhandled inbound protocol buffer case: ${protocolBufferEvent.payload.case}`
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
    branchInstructions: Record<string, string> = {}
  ): WSEvent {
    return buildApproveContextEvent(
      approved,
      retainedFilePaths,
      retainedHistoryIndices,
      branchInstructions
    );
  }

  static createSelectStrategy(
    strategy: DelegationStrategy,
    autoAccept = false,
    challengeRetention = ''
  ): WSEvent {
    return buildSelectStrategyEvent(strategy, autoAccept, challengeRetention);
  }

  static createReviewDecision(branch: string, accepted: boolean, reason = ''): WSEvent {
    return buildReviewDecisionEvent(branch, accepted, reason);
  }

  static createLoadSubGraph(spaceId: string, chatId: string, graphId: string): WSEvent {
    return buildLoadSubGraphEvent(spaceId, chatId, graphId);
  }

  static createScaffoldDecision(approved: boolean): WSEvent {
    return buildScaffoldDecisionEvent(approved);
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
    options?: Pick<SubmitPromptOptions, 'roleOverride' | 'targetFlow' | 'flowOverride'>
  ): WSEvent {
    return buildRetryTurnEvent(spaceId, chatId, targetEventId, options);
  }

  static createCancelTurn(spaceId: string, chatId: string): WSEvent {
    return buildCancelTurnEvent(spaceId, chatId);
  }
}