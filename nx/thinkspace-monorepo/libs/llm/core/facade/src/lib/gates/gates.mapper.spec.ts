import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  PhaseGateAction as ProtoPhaseGateAction,
  PreviewContextSchema,
  RequestPhaseGateSchema,
  RequestPlanReviewSchema,
  RequestReviewSchema,
} from '@org/llm-core-protos';
import {
  buildApproveContextEvent,
  buildPausePhaseGateEvent,
  buildPhaseGateDecisionEvent,
  buildPlanReviewDecisionEvent,
  buildReviewDecisionEvent,
  buildScaffoldDecisionEvent,
  buildSelectStrategyEvent,
  mapDelegationStrategyToProto,
  mapPhaseGateActionToProto,
  mapPreviewContext,
  mapRequestPhaseGate,
  mapRequestPlanReview,
  mapRequestReview,
} from './gates.mapper';
import { ContextStage, DelegationStrategy, PhaseGateAction } from './gates.models';

describe('gates.mapper', () => {
  it('maps PreviewContext including ContextStage and fileContexts', () => {
    const proto = create(PreviewContextSchema, {
      spaceId: 'golang',
      chatId: 'chat-1',
      previewId: 'prev-1',
      stage: ProtoContextStage.WORKER,
      managerSystemPrompt: 'Worker rules',
      longTermMemory: ['Digest 1'],
      recentHistory: ['[user] Hi'],
      fileContexts: [{ path: 'src/main.go', level: 'injected', tokenCount: 120 }],
      focus: { primaryFocus: ['golang'], relatedContext: [], dormantLenses: [] },
    });

    expect(mapPreviewContext(proto)).toEqual({
      spaceId: 'golang',
      chatId: 'chat-1',
      previewId: 'prev-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Worker rules',
      longTermMemory: ['Digest 1'],
      recentHistory: ['[user] Hi'],
      fileContexts: [{ path: 'src/main.go', level: 'injected', tokenCount: 120 }],
      focus: { primaryFocus: ['golang'], relatedContext: [], dormantLenses: [] },
    });
  });

  it('maps RequestReview with candidate roster and single-branch legacy fallback', () => {
    const roster = mapRequestReview(
      create(RequestReviewSchema, {
        branch: 'candidate/cand-synth',
        prompt: 'Pick winner',
        candidates: [
          {
            candidateId: 'cand-synth',
            branchRef: 'candidate/cand-synth',
            agentId: 'synthesis',
            passed: false,
            isSynthesis: true,
            verificationTrace: 'test failed',
            files: [{ path: 'src/a.go', status: 'modified', additions: 3, deletions: 1 }],
          },
        ],
      })
    );
    expect(roster.candidates).toHaveLength(1);
    expect(roster.candidates[0].isSynthesis).toBe(true);
    expect(roster.candidates[0].files[0].path).toBe('src/a.go');

    const legacy = mapRequestReview(
      create(RequestReviewSchema, { branch: 'candidate/cand-legacy' })
    );
    expect(legacy.candidates).toHaveLength(1);
    expect(legacy.candidates[0].candidateId).toBe('cand-legacy');
  });

  it('maps RequestPhaseGate with Temporal deadline, paused state, and safe fallback on malformed dates', () => {
    const active = mapRequestPhaseGate(
      create(RequestPhaseGateSchema, {
        phaseIndex: 1,
        totalPackages: 3,
        completedPackages: 1,
        completedPackageIds: ['wp-1'],
        nextPackageIds: ['wp-2'],
        prompt: 'Phase 1 merged.',
        summaryNodeId: 'node-1',
        autoContinueAt: '2026-11-27T18:30:00Z',
        remainingSeconds: 300,
        paused: false,
      })
    );
    expect(active.autoContinueAt?.toString()).toBe('2026-11-27T18:30:00Z');
    expect(active.paused).toBe(false);
    expect(active.nextPackageIds).toEqual(['wp-2']);

    const malformed = mapRequestPhaseGate(
      create(RequestPhaseGateSchema, {
        phaseIndex: 1,
        autoContinueAt: 'bad-timestamp',
        remainingSeconds: 140,
        paused: true,
      })
    );
    expect(malformed.autoContinueAt).toBeNull();
    expect(malformed.paused).toBe(true);
  });

  it('maps RequestPlanReview and builds PlanReviewDecision with tuned EpicGraphPlan', () => {
    const mapped = mapRequestPlanReview(
      create(RequestPlanReviewSchema, {
        prompt: 'Review blueprint',
        plan: {
          goal: 'Decouple models',
          invariants: 'Pure domain',
          packages: [
            {
              id: 'wp-1',
              title: 'Core specs',
              instruction: 'Add ModelSpec',
              dependsOn: [],
              targetFiles: ['internal/thinkstate/config.go'],
              agentCount: 1,
              requireGate: true,
              status: 'pending',
            },
          ],
        },
      })
    );
    expect(mapped.plan.goal).toBe('Decouple models');
    expect(mapped.plan.packages[0].requireGate).toBe(true);

    const tunedPlan = {
      ...mapped.plan,
      packages: [{ ...mapped.plan.packages[0], agentCount: 2 }],
    };
    const outbound = buildPlanReviewDecisionEvent(true, tunedPlan, 'Use 2 agents');
    expect(outbound.payload.case).toBe('planReviewDecision');
    if (outbound.payload.case === 'planReviewDecision') {
      expect(outbound.payload.value.approved).toBe(true);
      expect(outbound.payload.value.reason).toBe('Use 2 agents');
      expect(outbound.payload.value.tunedPlan?.packages[0].agentCount).toBe(2);
    }
  });

  it('maps all DelegationStrategy and PhaseGateAction enums exhaustively without unsafe casts', () => {
    expect(mapDelegationStrategyToProto(DelegationStrategy.SKIP)).toBe(
      ProtoDelegationStrategy.SKIP
    );
    expect(mapDelegationStrategyToProto(DelegationStrategy.MANUAL)).toBe(
      ProtoDelegationStrategy.MANUAL
    );
    expect(mapDelegationStrategyToProto(DelegationStrategy.REVIEW)).toBe(
      ProtoDelegationStrategy.REVIEW
    );
    expect(mapDelegationStrategyToProto(DelegationStrategy.REFINE)).toBe(
      ProtoDelegationStrategy.REFINE
    );
    expect(mapDelegationStrategyToProto(DelegationStrategy.CHALLENGE)).toBe(
      ProtoDelegationStrategy.CHALLENGE
    );

    expect(mapPhaseGateActionToProto(PhaseGateAction.UNSPECIFIED)).toBe(
      ProtoPhaseGateAction.UNSPECIFIED
    );
    expect(mapPhaseGateActionToProto(PhaseGateAction.CONTINUE)).toBe(
      ProtoPhaseGateAction.CONTINUE
    );
    expect(mapPhaseGateActionToProto(PhaseGateAction.STEER)).toBe(ProtoPhaseGateAction.STEER);
    expect(mapPhaseGateActionToProto(PhaseGateAction.STOP)).toBe(ProtoPhaseGateAction.STOP);
  });

  it('builds outbound gate decision WSEvents', () => {
    const strategyEvent = buildSelectStrategyEvent(DelegationStrategy.REFINE, true);
    expect(strategyEvent.payload.case).toBe('selectStrategy');
    if (strategyEvent.payload.case === 'selectStrategy') {
      expect(strategyEvent.payload.value.strategyId).toBe(ProtoDelegationStrategy.REFINE);
      expect(strategyEvent.payload.value.autoAccept).toBe(true);
    }

    expect(buildReviewDecisionEvent('candidate/1', true, 'ship it').payload.case).toBe(
      'reviewDecision'
    );

    const approveContextEvent = buildApproveContextEvent(
      true,
      ['src/a.go'],
      [0, 1],
      { 'agent-1': 'Use sync.Map for cache' }
    );
    expect(approveContextEvent.payload.case).toBe('approveContext');
    if (approveContextEvent.payload.case === 'approveContext') {
      expect(approveContextEvent.payload.value.approved).toBe(true);
      expect(approveContextEvent.payload.value.retainedFilePaths).toEqual(['src/a.go']);
      expect(approveContextEvent.payload.value.retainedHistoryIndices).toEqual([0, 1]);
      expect(approveContextEvent.payload.value.branchInstructions).toEqual({
        'agent-1': 'Use sync.Map for cache',
      });
    }

    expect(buildScaffoldDecisionEvent(true).payload.case).toBe('scaffoldDecision');

    const phaseGateEvent = buildPhaseGateDecisionEvent(
      PhaseGateAction.STEER,
      'Add helper tests'
    );
    expect(phaseGateEvent.payload.case).toBe('phaseGateDecision');
    if (phaseGateEvent.payload.case === 'phaseGateDecision') {
      expect(phaseGateEvent.payload.value.action).toBe(ProtoPhaseGateAction.STEER);
      expect(phaseGateEvent.payload.value.guidance).toBe('Add helper tests');
    }

    expect(buildPausePhaseGateEvent(true).payload.case).toBe('pausePhaseGate');
  });
});