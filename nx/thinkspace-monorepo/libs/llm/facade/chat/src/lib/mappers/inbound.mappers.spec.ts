import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  AsideRejoinedSchema,
  AsideStartedSchema,
  BranchJoinMode as ProtoBranchJoinMode,
  ChatRuntimeStateSchema,
  ContextStage as ProtoContextStage,
  DigestKind as ProtoDigestKind,
  DigestsUpsertedSchema,
  FileContextLevel as ProtoFileContextLevel,
  PreviewContextSchema,
  RequestModelFallbackSchema,
  RequestPhaseGateSchema,
  RequestPlanReviewSchema,
  RequestReviewSchema,
  TelemetryEventSchema,
} from '@org/llm-core-protos';
import { ContextStage } from '@org/llm-domain-chat';
import {
  mapAsideRejoined,
  mapAsideStarted,
  mapChatRuntimeState,
  mapDigestsUpserted,
  mapPreviewContext,
  mapRequestModelFallback,
  mapRequestPhaseGate,
  mapRequestPlanReview,
  mapRequestReview,
  mapTelemetryEvent,
} from './inbound.mappers';

describe('inbound.mappers', () => {
  it('maps PreviewContext, RequestReview (with legacy branch fallback), RequestPhaseGate, RequestPlanReview, and RequestModelFallback', () => {
    const preview = mapPreviewContext(
      create(PreviewContextSchema, {
        spaceId: 'golang',
        chatId: 'chat-1',
        stage: ProtoContextStage.WORKER,
        fileContexts: [
          { path: 'src/main.go', level: ProtoFileContextLevel.INJECTED, tokenCount: 120 },
        ],
      })
    );
    expect(preview.stage).toBe(ContextStage.WORKER);
    expect(preview.fileContexts[0].path).toBe('src/main.go');
    expect(preview.fileContexts[0].level).toBe('injected');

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

    const fallback = mapRequestModelFallback(
      create(RequestModelFallbackSchema, {
        spaceId: 'golang',
        chatId: 'chat-1',
        role: 'manager',
        primaryModel: 'gemini-4-carbon',
        fallbackModel: 'gemini-4-hydrogen',
        reason: '503 overloaded',
      })
    );
    expect(fallback.fallbackModel).toBe('gemini-4-hydrogen');
  });

  it('maps AsideStarted, AsideRejoined, DigestsUpserted, ChatRuntimeState, and TelemetryEvent payloads', () => {
    expect(
      mapAsideStarted(
        create(AsideStartedSchema, {
          spaceId: 'golang',
          chatId: 'chat-1',
          asideBranch: 'aside-0195',
          forkPoint: 'ev-2',
        })
      )
    ).toEqual({
      spaceId: 'golang',
      chatId: 'chat-1',
      asideBranch: 'aside-0195',
      forkPoint: 'ev-2',
    });

    const rejoined = mapAsideRejoined(
      create(AsideRejoinedSchema, {
        spaceId: 'golang',
        chatId: 'chat-1',
        asideBranch: 'aside-0195',
        mode: ProtoBranchJoinMode.ASIDE_DIGEST,
        joinNodeId: 'join-1',
        digests: [{ id: 'd-1', kind: ProtoDigestKind.ASIDE, summary: 'Digest' }],
      })
    );
    expect(rejoined.mode).toBe('aside_digest');
    expect(rejoined.parentBranch).toBe('main');
    expect(rejoined.digests[0].kind).toBe('aside');

    const upserted = mapDigestsUpserted(
      create(DigestsUpsertedSchema, {
        spaceId: 'golang',
        chatId: 'chat-1',
        digests: [
          {
            id: 'd-main-1',
            kind: ProtoDigestKind.MAIN,
            title: 'Ur III',
            summary: 'Main digest',
          },
        ],
      })
    );
    expect(upserted.digests[0]).toEqual({
      id: 'd-main-1',
      kind: 'main',
      title: 'Ur III',
      summary: 'Main digest',
      isSticky: false,
      tags: [],
      summarizedEvents: [],
    });

    expect(
      mapChatRuntimeState(
        create(ChatRuntimeStateSchema, {
          spaceId: 'golang',
          chatId: 'chat-1',
          mainTurnActive: true,
          mainAwaitingHumanGate: false,
          activeAsideBranches: ['aside-0195', ''],
        })
      )
    ).toEqual({
      spaceId: 'golang',
      chatId: 'chat-1',
      mainTurnActive: true,
      mainAwaitingHumanGate: false,
      activeAsideBranches: ['aside-0195'],
    });

    const tel = mapTelemetryEvent(
      create(TelemetryEventSchema, {
        channel: 'manager',
        event: {
          id: 't-1',
          type: 'flow_start',
          timestamp: '2026-10-23T12:00:00Z',
          message: 'Starting flow',
          payload: {
            case: 'flowPayload',
            value: { flowId: 'flow-1', taskId: 'task-1', agentCount: 2 },
          },
        },
      })
    );
    expect(tel.channel).toBe('manager');
    expect(tel.payload).toEqual({
      type: 'flow',
      flowId: 'flow-1',
      taskId: 'task-1',
      agentCount: 2,
    });
  });
});