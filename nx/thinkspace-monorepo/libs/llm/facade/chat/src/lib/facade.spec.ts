import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  DigestKind as ProtoDigestKind,
  DigestsUpsertedSchema,
  EscalationFlow as ProtoEscalationFlow,
  FlowStatus,
  GraphEventSchema,
  MessageType,
  PhaseGateAction as ProtoPhaseGateAction,
  SyncHistorySchema,
  SyncSubGraphSchema,
  WSEventSchema,
} from '@org/llm-core-protos';
import {
  DelegationStrategy,
  EscalationFlow,
  PhaseGateAction,
} from '@org/llm-domain-chat';
import { ChatRestFacade, ChatWsFacade } from './facade';

describe('ChatWsFacade & ChatRestFacade', () => {
  it('routes inbound WSEvent payloads (including digestsUpserted) and builds outbound WSEvent commands', () => {
    expect(ChatWsFacade.toDomain(create(WSEventSchema))).toBeNull();

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'chatStream',
            value: {
              nodeId: 'n-2',
              text: 'aside chunk',
              coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'aside-0195' },
            },
          },
        })
      )
    ).toEqual({
      type: 'chat_stream',
      nodeId: 'n-2',
      text: 'aside chunk',
      coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'aside-0195' },
    });

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'digestsUpserted',
            value: create(DigestsUpsertedSchema, {
              spaceId: 'golang',
              chatId: 'chat-1',
              digests: [
                {
                  id: 'd-1',
                  kind: ProtoDigestKind.MAIN,
                  title: 'Ur III',
                  summary: 'Summary',
                },
              ],
            }),
          },
        })
      )
    ).toEqual({
      type: 'digests_upserted',
      spaceId: 'golang',
      chatId: 'chat-1',
      digests: [
        {
          id: 'd-1',
          kind: 'main',
          title: 'Ur III',
          summary: 'Summary',
          isSticky: false,
          tags: [],
          summarizedEvents: [],
        },
      ],
    });

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'requestStrategy',
            value: { active: true, canChallenge: true },
          },
        })
      )
    ).toEqual({ type: 'request_strategy', active: true, canChallenge: true });

    expect(
      ChatWsFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'previewContext',
            value: { spaceId: 'golang', chatId: 'c1', stage: ProtoContextStage.MANAGER },
          },
        })
      )?.type
    ).toBe('preview_context');

    const submitEvent = ChatWsFacade.createSubmitPrompt('Hi', 'golang', 'c1', {
      flowOverride: EscalationFlow.GUIDED_EPIC,
      roleOverride: 'manager',
    });
    expect(submitEvent.payload.case).toBe('submitPrompt');
    if (submitEvent.payload.case === 'submitPrompt') {
      expect(submitEvent.payload.value.flowOverride).toBe(ProtoEscalationFlow.GUIDED_EPIC);
    }

    const strategyEvent = ChatWsFacade.createSelectStrategy(
      DelegationStrategy.CHALLENGE,
      false,
      'ephemeral'
    );
    expect(strategyEvent.payload.case).toBe('selectStrategy');
    if (strategyEvent.payload.case === 'selectStrategy') {
      expect(strategyEvent.payload.value.strategyId).toBe(ProtoDelegationStrategy.CHALLENGE);
    }

    const phaseGateEvent = ChatWsFacade.createPhaseGateDecision(PhaseGateAction.STOP);
    expect(phaseGateEvent.payload.case).toBe('phaseGateDecision');
    if (phaseGateEvent.payload.case === 'phaseGateDecision') {
      expect(phaseGateEvent.payload.value.action).toBe(ProtoPhaseGateAction.STOP);
    }
  });

  it('maps GraphEvents, SyncHistory, SyncSubGraph, Digests, and Recipe inspections', () => {
    const flowProto = create(GraphEventSchema, {
      id: 'ev-4',
      timestamp: '2026-10-23T12:00:00Z',
      payload: {
        case: 'flowExecution',
        value: {
          flowId: 'epic-123',
          taskId: 'task-1',
          task: 'Refactor API',
          status: FlowStatus.RUNNING,
          summary: 'In progress',
          agents: [],
        },
      },
    });
    const events = ChatRestFacade.parseGraphEvents({
      events: [
        {
          id: 'ev-1',
          timestamp: '2026-10-23T12:00:00Z',
          message: { type: MessageType.PROMPT, text: 'Translate Shuruppak' },
        },
      ],
    });
    expect(events).toHaveLength(1);
    expect(events[0].type).toBe('prompt');

    const syncHist = ChatWsFacade.toDomain(
      create(WSEventSchema, {
        payload: {
          case: 'syncHistory',
          value: create(SyncHistorySchema, {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'main',
            nextCursor: 'cur-2',
            hasMore: true,
            recentEvents: [flowProto],
          }),
        },
      })
    );
    expect(syncHist?.type).toBe('sync_history');

    const syncSub = ChatWsFacade.toDomain(
      create(WSEventSchema, {
        payload: {
          case: 'syncSubGraph',
          value: create(SyncSubGraphSchema, {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'flow-9',
            events: [],
          }),
        },
      })
    );
    expect(syncSub?.type).toBe('sync_subgraph');

    const recipeCmp = ChatRestFacade.parseRecipeInspection({
      mode: 'RECIPE_INSPECTION_MODE_COMPARE',
      recipe: {
        id: 'rec-1',
        targetNodeId: 'node-1',
        subGraphName: 'main',
        role: 'manager',
        model: 'gemini-4-carbon',
        thinkState: 'concept',
        configScope: 'CONFIG_SCOPE_SPACE',
        tokenSummary: { totalTokens: 512 },
      },
      asSent: {
        persona: 'Sumerian scholar',
        catalyst: { role: 'user', content: 'Translate' },
      },
      delta: { identical: true },
    });
    expect(recipeCmp.mode).toBe('compare');
    expect(recipeCmp.recipe.configScope).toBe('space');
    expect(recipeCmp.recipe.tokenSummary.totalTokens).toBe(512);
    expect(recipeCmp.delta?.identical).toBe(true);
  });
});