import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  EscalationFlow as ProtoEscalationFlow,
  MessageType,
  PhaseGateAction as ProtoPhaseGateAction,
  WSEventSchema,
} from '@org/llm-core-protos';
import {
  DelegationStrategy,
  EscalationFlow,
  LlmFacade,
  PhaseGateAction,
} from '../index';

describe('LlmFacade (WSEvent Router)', () => {
  describe('toDomain', () => {
    it('should return null when WSEvent payload is unset', () => {
      expect(LlmFacade.toDomain(create(WSEventSchema))).toBeNull();
    });

    it('should route chatStream (with and without ProjectionCoordinate), asideStarted, asideRejoined, availableSpaces, and telemetryEvent payloads', () => {
      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: { case: 'chatStream', value: { nodeId: 'n-1', text: 'chunk' } },
          })
        )
      ).toEqual({ type: 'chat_stream', nodeId: 'n-1', text: 'chunk' });

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'chatStream',
              value: {
                nodeId: 'n-2',
                text: 'aside chunk',
                coordinate: {
                  spaceId: 'golang',
                  chatId: 'chat-1',
                  projectionId: 'aside-0195',
                },
              },
            },
          })
        )
      ).toEqual({
        type: 'chat_stream',
        nodeId: 'n-2',
        text: 'aside chunk',
        coordinate: {
          spaceId: 'golang',
          chatId: 'chat-1',
          projectionId: 'aside-0195',
        },
      });

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'asideStarted',
              value: {
                spaceId: 'golang',
                chatId: 'chat-1',
                asideBranch: 'aside-0195',
                forkPoint: 'ev-1',
              },
            },
          })
        )
      ).toEqual({
        type: 'aside_started',
        spaceId: 'golang',
        chatId: 'chat-1',
        asideBranch: 'aside-0195',
        forkPoint: 'ev-1',
      });

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'asideRejoined',
              value: {
                spaceId: 'golang',
                chatId: 'chat-1',
                asideBranch: 'aside-0195',
                parentBranch: 'main',
                joinNodeId: 'join-1',
                mode: 'aside_digest',
                digests: [
                  {
                    id: 'd-1',
                    title: 'Aside Takeaways',
                    summary: 'Key notes',
                    tags: ['aside'],
                    summarizedEvents: ['a-1'],
                  },
                ],
              },
            },
          })
        )
      ).toEqual({
        type: 'aside_rejoined',
        spaceId: 'golang',
        chatId: 'chat-1',
        asideBranch: 'aside-0195',
        parentBranch: 'main',
        joinNodeId: 'join-1',
        mode: 'aside_digest',
        digests: [
          {
            id: 'd-1',
            title: 'Aside Takeaways',
            summary: 'Key notes',
            isSticky: false,
            tags: ['aside'],
            summarizedEvents: ['a-1'],
          },
        ],
      });

      const spacesEvent = LlmFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'availableSpaces',
            value: { spaces: [{ id: 'golang', name: 'Go', isConfigured: true }] },
          },
        })
      );
      expect(spacesEvent?.type).toBe('available_spaces');

      const telemetryEvent = LlmFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'telemetryEvent',
            value: {
              channel: 'manager',
              event: {
                id: 'tel-1',
                type: 'role_escalation',
                payload: {
                  case: 'escalationPayload',
                  value: {
                    objective: 'Plan refactor',
                    contextBrief: 'Brief',
                    recommendedFlow: ProtoEscalationFlow.GUIDED_EPIC,
                  },
                },
              },
            },
          },
        })
      );
      expect(telemetryEvent?.type).toBe('telemetry_event');
    });

    it('should route gate payloads (strategy, review, scaffold, phaseGate, planReview, modelFallback, previewContext)', () => {
      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'requestStrategy',
              value: { active: true, canChallenge: true },
            },
          })
        )
      ).toEqual({ type: 'request_strategy', active: true, canChallenge: true });

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'requestReview',
              value: { branch: 'candidate/1', prompt: 'Pick' },
            },
          })
        )?.type
      ).toBe('request_review');

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'requestScaffold',
              value: {
                targetThinkState: 'golang',
                reasoning: 'Code',
                runtime: 'container',
                image: 'thinkspace/golang-plugin:latest',
                scaffoldDirectories: ['src'],
              },
            },
          })
        )
      ).toEqual({
        type: 'request_scaffold',
        targetThinkState: 'golang',
        reasoning: 'Code',
        runtime: 'container',
        image: 'thinkspace/golang-plugin:latest',
        scaffoldDirectories: ['src'],
      });

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'requestModelFallback',
              value: {
                spaceId: 'golang',
                chatId: 'c1',
                role: 'manager',
                primaryModel: 'gemini-4-carbon',
                fallbackModel: 'gemini-4-hydrogen',
                reason: '503 overloaded',
              },
            },
          })
        )
      ).toEqual({
        type: 'request_model_fallback',
        request: {
          spaceId: 'golang',
          chatId: 'c1',
          role: 'manager',
          primaryModel: 'gemini-4-carbon',
          fallbackModel: 'gemini-4-hydrogen',
          reason: '503 overloaded',
        },
      });

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'requestPhaseGate',
              value: { phaseIndex: 1, prompt: 'Phase 1 done', paused: true },
            },
          })
        )?.type
      ).toBe('request_phase_gate');

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'requestPlanReview',
              value: {
                prompt: 'Review blueprint',
                plan: { goal: 'Epic goal', invariants: 'Pure', packages: [] },
              },
            },
          })
        )?.type
      ).toBe('request_plan_review');

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'previewContext',
              value: { spaceId: 'golang', chatId: 'c1', stage: ProtoContextStage.MANAGER },
            },
          })
        )?.type
      ).toBe('preview_context');
    });

    it('should route syncHistory, syncSubGraph, and streamedGraphEvent payloads', () => {
      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'syncHistory',
              value: { spaceId: 'golang', chatId: 'c1', projectionId: 'main' },
            },
          })
        )?.type
      ).toBe('sync_history');

      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: {
              case: 'syncSubGraph',
              value: { spaceId: 'golang', chatId: 'c1', projectionId: 'flow-1' },
            },
          })
        )?.type
      ).toBe('sync_subgraph');

      const streamed = LlmFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'streamedGraphEvent',
            value: {
              spaceId: 'golang',
              chatId: 'c1',
              projectionId: 'main',
              event: {
                id: 'ev-1',
                timestamp: '2026-10-23T12:00:00Z',
                payload: { case: 'message', value: { type: MessageType.PROMPT, text: 'Hi' } },
              },
            },
          },
        })
      );
      expect(streamed?.type).toBe('streamed_graph_event');
    });
  });

  describe('outbound builders', () => {
    it('should delegate outbound WSEvent construction to slice mappers including fallback, retry, cancel, and aside commands', () => {
      const submitEvent = LlmFacade.createSubmitPrompt('Hi', 'golang', 'c1', {
        flowOverride: EscalationFlow.GUIDED_EPIC,
        roleOverride: 'manager',
      });
      expect(submitEvent.payload.case).toBe('submitPrompt');
      if (submitEvent.payload.case === 'submitPrompt') {
        expect(submitEvent.payload.value.flowOverride).toBe(ProtoEscalationFlow.GUIDED_EPIC);
      }

      const startAsideEvent = LlmFacade.createStartAside('golang', 'c1', {
        forkPoint: 'ev-1',
        initialPrompt: 'Quick question',
      });
      expect(startAsideEvent.payload.case).toBe('startAside');
      if (startAsideEvent.payload.case === 'startAside') {
        expect(startAsideEvent.payload.value.forkPoint).toBe('ev-1');
        expect(startAsideEvent.payload.value.initialPrompt).toBe('Quick question');
      }

      const asidePromptEvent = LlmFacade.createSubmitAsidePrompt(
        'golang',
        'c1',
        'aside-0195',
        'Follow-up',
        { additionalContext: 'Extra' }
      );
      expect(asidePromptEvent.payload.case).toBe('submitAsidePrompt');
      if (asidePromptEvent.payload.case === 'submitAsidePrompt') {
        expect(asidePromptEvent.payload.value.asideBranch).toBe('aside-0195');
        expect(asidePromptEvent.payload.value.text).toBe('Follow-up');
      }

      const rejoinAsideEvent = LlmFacade.createRejoinAside(
        'golang',
        'c1',
        'aside-0195',
        'main_digest'
      );
      expect(rejoinAsideEvent.payload.case).toBe('rejoinAside');
      if (rejoinAsideEvent.payload.case === 'rejoinAside') {
        expect(rejoinAsideEvent.payload.value.mode).toBe('main_digest');
      }

      const cancelAsideEvent = LlmFacade.createCancelAsideTurn('golang', 'c1', 'aside-0195');
      expect(cancelAsideEvent.payload.case).toBe('cancelAsideTurn');

      const strategyEvent = LlmFacade.createSelectStrategy(
        DelegationStrategy.CHALLENGE,
        false,
        'ephemeral'
      );
      expect(strategyEvent.payload.case).toBe('selectStrategy');
      if (strategyEvent.payload.case === 'selectStrategy') {
        expect(strategyEvent.payload.value.strategyId).toBe(ProtoDelegationStrategy.CHALLENGE);
        expect(strategyEvent.payload.value.challengeRetention).toBe('ephemeral');
      }

      const fallbackDecisionEvent = LlmFacade.createModelFallbackDecision(
        'use_fallback',
        'next_hour'
      );
      expect(fallbackDecisionEvent.payload.case).toBe('modelFallbackDecision');
      if (fallbackDecisionEvent.payload.case === 'modelFallbackDecision') {
        expect(fallbackDecisionEvent.payload.value.action).toBe('use_fallback');
        expect(fallbackDecisionEvent.payload.value.scope).toBe('next_hour');
      }

      const cancelTurnEvent = LlmFacade.createCancelTurn('golang', 'c1');
      expect(cancelTurnEvent.payload.case).toBe('cancelTurn');
      if (cancelTurnEvent.payload.case === 'cancelTurn') {
        expect(cancelTurnEvent.payload.value).toMatchObject({
          spaceId: 'golang',
          chatId: 'c1',
        });
      }

      const retryTurnEvent = LlmFacade.createRetryTurn('golang', 'c1', 'ev-99', {
        roleOverride: 'manager',
      });
      expect(retryTurnEvent.payload.case).toBe('retryTurn');

      const phaseGateEvent = LlmFacade.createPhaseGateDecision(PhaseGateAction.STOP);
      expect(phaseGateEvent.payload.case).toBe('phaseGateDecision');
      if (phaseGateEvent.payload.case === 'phaseGateDecision') {
        expect(phaseGateEvent.payload.value.action).toBe(ProtoPhaseGateAction.STOP);
      }

      const approveContextEvent = LlmFacade.createApproveContext(
        true,
        ['src/main.go'],
        [0],
        { 'agent-1': 'Refine handler' }
      );
      expect(approveContextEvent.payload.case).toBe('approveContext');
      if (approveContextEvent.payload.case === 'approveContext') {
        expect(approveContextEvent.payload.value.approved).toBe(true);
        expect(approveContextEvent.payload.value.retainedFilePaths).toEqual(['src/main.go']);
        expect(approveContextEvent.payload.value.retainedHistoryIndices).toEqual([0]);
        expect(approveContextEvent.payload.value.branchInstructions).toEqual({
          'agent-1': 'Refine handler',
        });
      }

      expect(LlmFacade.createPausePhaseGate(true).payload.case).toBe('pausePhaseGate');
      expect(
        LlmFacade.createPlanReviewDecision(true, { goal: 'G', invariants: '', packages: [] })
          .payload.case
      ).toBe('planReviewDecision');
      expect(LlmFacade.createReviewDecision('candidate/1', true).payload.case).toBe('reviewDecision');
      expect(LlmFacade.createScaffoldDecision(true).payload.case).toBe('scaffoldDecision');
      expect(LlmFacade.createLoadHistory('s', 'c', '', 50).payload.case).toBe('loadHistory');
      expect(LlmFacade.createLoadSubGraph('s', 'c', 'flow-1').payload.case).toBe('loadSubGraph');
      expect(LlmFacade.createForkChat('s', 'c', 'e1').payload.case).toBe('forkChat');
      expect(LlmFacade.createInlineEdit('s', 'c', 'e1', 'txt').payload.case).toBe('inlineEdit');
      expect(LlmFacade.createSwitchBranch('s', 'c', 'b2').payload.case).toBe('switchBranch');
    });
  });
});