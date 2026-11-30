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

    it('should route chatStream, availableSpaces, and telemetryEvent payloads', () => {
      expect(
        LlmFacade.toDomain(
          create(WSEventSchema, {
            payload: { case: 'chatStream', value: { nodeId: 'n-1', text: 'chunk' } },
          })
        )
      ).toEqual({ type: 'chat_stream', nodeId: 'n-1', text: 'chunk' });

      const spacesEv = LlmFacade.toDomain(
        create(WSEventSchema, {
          payload: {
            case: 'availableSpaces',
            value: { spaces: [{ id: 'golang', name: 'Go', isConfigured: true }] },
          },
        })
      );
      expect(spacesEv?.type).toBe('available_spaces');

      const telEv = LlmFacade.toDomain(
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
      expect(telEv?.type).toBe('telemetry_event');
    });

    it('should route gate payloads (strategy with canChallenge, review, transition, phaseGate, planReview, previewContext)', () => {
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
              case: 'requestTransition',
              value: { targetThinkState: 'golang', reasoning: 'Code' },
            },
          })
        )
      ).toEqual({
        type: 'request_transition',
        targetThinkState: 'golang',
        reasoning: 'Code',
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
    it('should delegate outbound WSEvent construction to slice mappers', () => {
      const submit = LlmFacade.createSubmitPrompt('Hi', 'golang', 'c1', {
        flowOverride: EscalationFlow.GUIDED_EPIC,
        roleOverride: 'manager',
      });
      expect(submit.payload.case).toBe('submitPrompt');
      if (submit.payload.case === 'submitPrompt') {
        expect(submit.payload.value.flowOverride).toBe(ProtoEscalationFlow.GUIDED_EPIC);
      }

      const strat = LlmFacade.createSelectStrategy(
        DelegationStrategy.CHALLENGE,
        false,
        'ephemeral'
      );
      expect(strat.payload.case).toBe('selectStrategy');
      if (strat.payload.case === 'selectStrategy') {
        expect(strat.payload.value.strategyId).toBe(ProtoDelegationStrategy.CHALLENGE);
        expect(strat.payload.value.challengeRetention).toBe('ephemeral');
      }

      const pg = LlmFacade.createPhaseGateDecision(PhaseGateAction.STOP);
      expect(pg.payload.case).toBe('phaseGateDecision');
      if (pg.payload.case === 'phaseGateDecision') {
        expect(pg.payload.value.action).toBe(ProtoPhaseGateAction.STOP);
      }

      expect(LlmFacade.createPausePhaseGate(true).payload.case).toBe('pausePhaseGate');
      expect(
        LlmFacade.createPlanReviewDecision(true, { goal: 'G', invariants: '', packages: [] })
          .payload.case
      ).toBe('planReviewDecision');
      expect(LlmFacade.createReviewDecision('candidate/1', true).payload.case).toBe('reviewDecision');
      expect(LlmFacade.createApproveContext(true).payload.case).toBe('approveContext');
      expect(LlmFacade.createTransitionDecision(true).payload.case).toBe('transitionDecision');
      expect(LlmFacade.createLoadHistory('s', 'c', '', 50).payload.case).toBe('loadHistory');
      expect(LlmFacade.createLoadSubGraph('s', 'c', 'flow-1').payload.case).toBe('loadSubGraph');
      expect(LlmFacade.createForkChat('s', 'c', 'e1').payload.case).toBe('forkChat');
      expect(LlmFacade.createInlineEdit('s', 'c', 'e1', 'txt').payload.case).toBe('inlineEdit');
      expect(LlmFacade.createSwitchBranch('s', 'c', 'b2').payload.case).toBe('switchBranch');
    });
  });
});