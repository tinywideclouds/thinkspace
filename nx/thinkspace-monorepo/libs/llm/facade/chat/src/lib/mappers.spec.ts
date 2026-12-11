import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  EscalationFlow as ProtoEscalationFlow,
  FlowStatus,
  GraphEventSchema,
  MessageType,
  PhaseGateAction as ProtoPhaseGateAction,
  PreviewContextSchema,
  RequestPhaseGateSchema,
  RequestPlanReviewSchema,
  RequestReviewSchema,
} from '@org/llm-core-protos';
import {
  ContextStage,
  DelegationStrategy,
  EscalationFlow,
  PhaseGateAction,
} from '@org/llm-domain-chat';
import {
  buildApproveContextEvent,
  buildPlanReviewDecisionEvent,
  buildSelectStrategyEvent,
  buildSubmitPromptEvent,
  mapDelegationStrategyToProto,
  mapEpicPlanFromProto,
  mapEpicPlanToProto,
  mapEscalationFlowFromProto,
  mapEscalationFlowToProto,
  mapGraphEvent,
  mapPhaseGateActionToProto,
  mapPreviewContext,
  mapRequestPhaseGate,
  mapRequestPlanReview,
  mapRequestReview,
} from './mappers';

describe('llm-facade-chat mappers', () => {
  it('maps enums bidirectionally without unsafe casts', () => {
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.GUIDED_EPIC)).toBe(
      EscalationFlow.GUIDED_EPIC
    );
    expect(mapEscalationFlowToProto(EscalationFlow.FANOUT)).toBe(ProtoEscalationFlow.FANOUT);
    expect(mapDelegationStrategyToProto(DelegationStrategy.CHALLENGE)).toBe(
      ProtoDelegationStrategy.CHALLENGE
    );
    expect(mapPhaseGateActionToProto(PhaseGateAction.STEER)).toBe(ProtoPhaseGateAction.STEER);
  });

  it('maps PreviewContext, RequestReview, RequestPhaseGate, and RequestPlanReview', () => {
    const preview = mapPreviewContext(
      create(PreviewContextSchema, {
        spaceId: 'golang',
        chatId: 'chat-1',
        stage: ProtoContextStage.WORKER,
        fileContexts: [{ path: 'src/main.go', level: 'injected', tokenCount: 120 }],
      })
    );
    expect(preview.stage).toBe(ContextStage.WORKER);
    expect(preview.fileContexts[0].path).toBe('src/main.go');

    const review = mapRequestReview(
      create(RequestReviewSchema, { branch: 'candidate/cand-legacy' })
    );
    expect(review.candidates).toHaveLength(1);
    expect(review.candidates[0].candidateId).toBe('cand-legacy');

    const gate = mapRequestPhaseGate(
      create(RequestPhaseGateSchema, {
        phaseIndex: 1,
        autoContinueAt: 'bad-timestamp',
        remainingSeconds: 140,
        paused: true,
      })
    );
    expect(gate.autoContinueAt).toBeNull();
    expect(gate.paused).toBe(true);

    const planReview = mapRequestPlanReview(
      create(RequestPlanReviewSchema, {
        prompt: 'Review blueprint',
        plan: { goal: 'Decouple models', invariants: 'Pure', packages: [] },
      })
    );
    expect(planReview.plan.goal).toBe('Decouple models');
  });

  it('maps GraphEvents and round-trips EpicGraphPlan', () => {
    const flowMapped = mapGraphEvent(
      create(GraphEventSchema, {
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
            epicPlan: {
              goal: 'Refactor API',
              invariants: 'Pure',
              defaultFanInMode: 'timeline_review',
              phaseFanInModes: { 1: 'brief_receipt' },
              packages: [
                {
                  id: 'wp-1',
                  title: 'Core',
                  instruction: 'Define interfaces',
                  targetFiles: ['src/contracts.go'],
                  agentCount: 2,
                  requireGate: true,
                  status: 'completed',
                },
              ],
            },
          },
        },
      })
    );
    expect(flowMapped?.type).toBe('flow_execution');
    if (flowMapped?.type === 'flow_execution') {
      expect(mapEpicPlanFromProto(mapEpicPlanToProto(flowMapped.epicPlan))).toEqual(
        flowMapped.epicPlan
      );
    }

    const msgMapped = mapGraphEvent(
      create(GraphEventSchema, {
        id: 'ev-1',
        timestamp: '',
        payload: { case: 'message', value: { type: MessageType.PROMPT, text: 'Hi' } },
      })
    );
    expect(msgMapped?.type).toBe('prompt');
  });

  it('builds outbound WSEvent commands cleanly', () => {
    const submit = buildSubmitPromptEvent('Audit', 'golang', 'chat-1', {
      flowOverride: EscalationFlow.GUIDED_EPIC,
      roleOverride: 'manager',
    });
    expect(submit.payload.case).toBe('submitPrompt');

    const approve = buildApproveContextEvent(true, ['src/a.go'], [0], { 'agent-1': 'Use mutex' });
    expect(approve.payload.case).toBe('approveContext');

    const strat = buildSelectStrategyEvent(DelegationStrategy.REFINE, true);
    expect(strat.payload.case).toBe('selectStrategy');

    const planDec = buildPlanReviewDecisionEvent(true, { goal: 'G', invariants: '', packages: [] });
    expect(planDec.payload.case).toBe('planReviewDecision');
  });
});