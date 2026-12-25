import { describe, it, expect } from 'vitest';
import {
  BranchJoinMode as ProtoBranchJoinMode,
  ChallengeRetention as ProtoChallengeRetention,
  DelegationStrategy as ProtoDelegationStrategy,
  EscalationFlow as ProtoEscalationFlow,
  ModelFallbackAction as ProtoModelFallbackAction,
  ModelFallbackScope as ProtoModelFallbackScope,
  PhaseGateAction as ProtoPhaseGateAction,
} from '@org/llm-core-protos';
import {
  DelegationStrategy,
  EscalationFlow,
  PhaseGateAction,
} from '@org/llm-domain-chat';
import {
  buildApproveContextEvent,
  buildCancelAsideTurnEvent,
  buildModelFallbackDecisionEvent,
  buildParkAsideEvent,
  buildPhaseGateDecisionEvent,
  buildPlanReviewDecisionEvent,
  buildRejoinAsideEvent,
  buildReviewDecisionEvent,
  buildSelectStrategyEvent,
  buildStartAsideEvent,
  buildSubmitAsidePromptEvent,
  buildSubmitPromptEvent,
} from './outbound.mappers';

describe('outbound.mappers', () => {
  it('builds prompt, aside, and context approval WSEvent commands with sanitized sources', () => {
    const submit = buildSubmitPromptEvent('Audit', 'golang', 'chat-1', {
      flowOverride: EscalationFlow.GUIDED_EPIC,
      roleOverride: 'manager',
      contextSources: [
        {
          kind: 'wikipedia',
          title: 'Epic of Gilgamesh',
          url: ' https://en.wikipedia.org/wiki/Epic_of_Gilgamesh ',
          retrievalUrl: '',
        },
      ],
    });
    expect(submit.payload.case).toBe('submitPrompt');
    if (submit.payload.case === 'submitPrompt') {
      expect(submit.payload.value.flowOverride).toBe(ProtoEscalationFlow.GUIDED_EPIC);
      expect(submit.payload.value.targetFlow).toBe('guided_epic');
      expect(submit.payload.value.contextSources[0].retrievalUrl).toBe(
        'https://en.wikipedia.org/wiki/Epic_of_Gilgamesh'
      );
    }

    const startAside = buildStartAsideEvent(' golang ', ' chat-1 ', {
      forkPoint: ' ev-2 ',
      initialPrompt: 'Quick question',
    });
    expect(startAside.payload.case).toBe('startAside');
    if (startAside.payload.case === 'startAside') {
      expect(startAside.payload.value.spaceId).toBe('golang');
      expect(startAside.payload.value.forkPoint).toBe('ev-2');
    }

    const asidePrompt = buildSubmitAsidePromptEvent(
      'golang',
      'chat-1',
      'aside-0195',
      'Follow-up'
    );
    expect(asidePrompt.payload.case).toBe('submitAsidePrompt');

    const rejoin = buildRejoinAsideEvent('golang', 'chat-1', 'aside-0195', 'aside_digest');
    expect(rejoin.payload.case).toBe('rejoinAside');
    if (rejoin.payload.case === 'rejoinAside') {
      expect(rejoin.payload.value.mode).toBe(ProtoBranchJoinMode.ASIDE_DIGEST);
    }

    const cancelAside = buildCancelAsideTurnEvent('golang', 'chat-1', 'aside-0195');
    expect(cancelAside.payload.case).toBe('cancelAsideTurn');

    const parkAside = buildParkAsideEvent(' golang ', ' chat-1 ', ' aside-0195 ');
    expect(parkAside.payload.case).toBe('parkAside');
    if (parkAside.payload.case === 'parkAside') {
      expect(parkAside.payload.value.asideBranch).toBe('aside-0195');
    }

    const approve = buildApproveContextEvent(true, ['src/a.go'], [0], { 'agent-1': 'Use mutex' });
    expect(approve.payload.case).toBe('approveContext');
  });

  it('builds strategy, review, phase gate, plan review, and fallback decision WSEvents', () => {
    const strat = buildSelectStrategyEvent(DelegationStrategy.REFINE, true, 'ephemeral');
    expect(strat.payload.case).toBe('selectStrategy');
    if (strat.payload.case === 'selectStrategy') {
      expect(strat.payload.value.strategyId).toBe(ProtoDelegationStrategy.REFINE);
      expect(strat.payload.value.autoAccept).toBe(true);
      expect(strat.payload.value.challengeRetention).toBe(
        ProtoChallengeRetention.EPHEMERAL
      );
    }

    const rev = buildReviewDecisionEvent('candidate/cand-1', true, 'LGTM');
    expect(rev.payload.case).toBe('reviewDecision');

    const gate = buildPhaseGateDecisionEvent(PhaseGateAction.STEER, 'Add nil checks');
    expect(gate.payload.case).toBe('phaseGateDecision');
    if (gate.payload.case === 'phaseGateDecision') {
      expect(gate.payload.value.action).toBe(ProtoPhaseGateAction.STEER);
    }

    const planDec = buildPlanReviewDecisionEvent(true, { goal: 'G', invariants: '', packages: [] });
    expect(planDec.payload.case).toBe('planReviewDecision');

    const fallback = buildModelFallbackDecisionEvent('use_fallback', 'next_hour');
    expect(fallback.payload.case).toBe('modelFallbackDecision');
    if (fallback.payload.case === 'modelFallbackDecision') {
      expect(fallback.payload.value.action).toBe(ProtoModelFallbackAction.USE_FALLBACK);
      expect(fallback.payload.value.scope).toBe(ProtoModelFallbackScope.NEXT_HOUR);
    }
  });

  it('encodes contextStrategy, modelOverride, thinkingOverride, and optional retainedDigestIndices', () => {
    const submit = buildSubmitPromptEvent('Quick check', 'golang', 'chat-1', {
      roleOverride: 'chat',
      contextStrategy: 'short',
      modelOverride: 'gemini-4-carbon',
      thinkingOverride: 'max',
    });
    expect(submit.payload.case).toBe('submitPrompt');
    if (submit.payload.case === 'submitPrompt') {
      expect(submit.payload.value.modelOverride).toBe('gemini-4-carbon');
      expect(submit.payload.value.thinkingOverride).toBe('max');
    }

    const approveWithDigests = buildApproveContextEvent(
      true,
      ['src/a.go'],
      [0, 1],
      {},
      [0, 2]
    );
    expect(approveWithDigests.payload.case).toBe('approveContext');
    if (approveWithDigests.payload.case === 'approveContext') {
      expect(approveWithDigests.payload.value.retainedDigestIndices).toEqual([0, 2]);
    }
  });
});