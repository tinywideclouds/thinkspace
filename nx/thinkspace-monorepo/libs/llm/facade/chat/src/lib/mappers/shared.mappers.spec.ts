import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  ContextStage as ProtoContextStage,
  DelegationStrategy as ProtoDelegationStrategy,
  DigestMetaSchema,
  EscalationFlow as ProtoEscalationFlow,
  PhaseGateAction as ProtoPhaseGateAction,
  ProjectionCoordinateSchema,
} from '@org/llm-core-protos';
import {
  ContextStage,
  DelegationStrategy,
  EscalationFlow,
  PhaseGateAction,
} from '@org/llm-domain-chat';
import {
  mapContextStageFromProto,
  mapDelegationStrategyToProto,
  mapDigestMetaFromProto,
  mapEscalationFlowFromProto,
  mapEscalationFlowToProto,
  mapPhaseGateActionToProto,
  mapProjectionCoordinateFromProto,
  normalizeBranchJoinMode,
} from './shared.mappers';

describe('shared.mappers', () => {
  it('maps escalation, context stage, strategy, and phase gate enums bidirectionally', () => {
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.AUTO)).toBe(EscalationFlow.AUTO);
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.FANOUT)).toBe(EscalationFlow.FANOUT);
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.GUIDED_EPIC)).toBe(
      EscalationFlow.GUIDED_EPIC
    );
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.EPIC)).toBe(EscalationFlow.EPIC);
    expect(mapEscalationFlowFromProto(ProtoEscalationFlow.UNSPECIFIED)).toBe(
      EscalationFlow.UNSPECIFIED
    );

    expect(mapEscalationFlowToProto(EscalationFlow.FANOUT)).toBe(ProtoEscalationFlow.FANOUT);
    expect(mapEscalationFlowToProto(EscalationFlow.GUIDED_EPIC)).toBe(
      ProtoEscalationFlow.GUIDED_EPIC
    );

    expect(mapContextStageFromProto(ProtoContextStage.MANAGER)).toBe(ContextStage.MANAGER);
    expect(mapContextStageFromProto(ProtoContextStage.WORKER)).toBe(ContextStage.WORKER);
    expect(mapContextStageFromProto(ProtoContextStage.UNSPECIFIED)).toBe(
      ContextStage.UNSPECIFIED
    );

    expect(mapDelegationStrategyToProto(DelegationStrategy.CHALLENGE)).toBe(
      ProtoDelegationStrategy.CHALLENGE
    );
    expect(mapDelegationStrategyToProto(DelegationStrategy.REFINE)).toBe(
      ProtoDelegationStrategy.REFINE
    );

    expect(mapPhaseGateActionToProto(PhaseGateAction.STEER)).toBe(ProtoPhaseGateAction.STEER);
    expect(mapPhaseGateActionToProto(PhaseGateAction.STOP)).toBe(ProtoPhaseGateAction.STOP);
  });

  it('normalizes projection coordinates, branch join modes, and digest metadata', () => {
    expect(mapProjectionCoordinateFromProto(undefined)).toBeUndefined();
    expect(mapProjectionCoordinateFromProto(create(ProjectionCoordinateSchema))).toBeUndefined();
    expect(
      mapProjectionCoordinateFromProto(
        create(ProjectionCoordinateSchema, {
          spaceId: ' golang ',
          chatId: ' chat-1 ',
          projectionId: '',
        })
      )
    ).toEqual({
      spaceId: 'golang',
      chatId: 'chat-1',
      projectionId: 'main',
    });

    expect(normalizeBranchJoinMode('aside_digest')).toBe('aside_digest');
    expect(normalizeBranchJoinMode('MAIN_DIGEST')).toBe('main_digest');
    expect(normalizeBranchJoinMode('unknown')).toBe('splice');
    expect(normalizeBranchJoinMode(undefined)).toBe('splice');

    const digest = mapDigestMetaFromProto(
      create(DigestMetaSchema, {
        id: 'd-1',
        title: 'Hittite Archives',
        summary: 'Tapikka tablets',
        isSticky: true,
        tags: ['hittites'],
        summarizedEvents: ['ev-1'],
      })
    );
    expect(digest).toEqual({
      id: 'd-1',
      title: 'Hittite Archives',
      summary: 'Tapikka tablets',
      isSticky: true,
      tags: ['hittites'],
      summarizedEvents: ['ev-1'],
    });
  });
});