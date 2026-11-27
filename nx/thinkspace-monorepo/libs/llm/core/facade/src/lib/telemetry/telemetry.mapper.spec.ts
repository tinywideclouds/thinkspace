import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  EscalationFlow as ProtoEscalationFlow,
  TelemetryEventSchema,
} from '@org/llm-core-protos';
import { EscalationFlow } from '../turns/turns.models';
import { mapTelemetryEvent } from './telemetry.mapper';

describe('telemetry.mapper', () => {
  it('should map flow, agent, transition, and escalation telemetry payloads', () => {
    const flowEv = mapTelemetryEvent(
      create(TelemetryEventSchema, {
        channel: 'manager',
        event: {
          id: 't-1',
          type: 'flow_start',
          timestamp: '2026-11-27T18:00:00Z',
          message: 'Starting',
          payload: {
            case: 'flowPayload',
            value: { flowId: 'flow-1', taskId: 'chat-1', agentCount: 2 },
          },
        },
      })
    );
    expect(flowEv.payload).toEqual({
      type: 'flow',
      flowId: 'flow-1',
      taskId: 'chat-1',
      agentCount: 2,
    });

    const escEv = mapTelemetryEvent(
      create(TelemetryEventSchema, {
        channel: 'manager',
        event: {
          id: 't-2',
          type: 'role_escalation',
          timestamp: '2026-11-27T18:00:00Z',
          message: 'Escalating',
          payload: {
            case: 'escalationPayload',
            value: {
              objective: 'Audit tests',
              contextBrief: 'Additive only',
              recommendedFlow: ProtoEscalationFlow.GUIDED_EPIC,
            },
          },
        },
      })
    );
    expect(escEv.payload).toEqual({
      type: 'escalation',
      objective: 'Audit tests',
      contextBrief: 'Additive only',
      recommendedFlow: EscalationFlow.GUIDED_EPIC,
    });
  });
});