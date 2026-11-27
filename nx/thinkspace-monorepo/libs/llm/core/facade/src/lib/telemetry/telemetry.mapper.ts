import { TelemetryEvent as ProtoTelemetryEvent } from '@org/llm-core-protos';
import { mapEscalationFlowFromProto } from '../turns/turns.mapper';
import { TelemetryEvent, TelemetryPayload } from './telemetry.models';

export function mapTelemetryEvent(telemetry: ProtoTelemetryEvent): TelemetryEvent {
  let domainPayload: TelemetryPayload | undefined = undefined;
  if (telemetry.event?.payload) {
    switch (telemetry.event.payload.case) {
      case 'flowPayload':
        domainPayload = {
          type: 'flow',
          flowId: telemetry.event.payload.value.flowId,
          taskId: telemetry.event.payload.value.taskId,
          agentCount: telemetry.event.payload.value.agentCount,
        };
        break;
      case 'agentPayload':
        domainPayload = {
          type: 'agent',
          flowId: telemetry.event.payload.value.flowId,
          agentId: telemetry.event.payload.value.agentId,
          agentIndex: telemetry.event.payload.value.agentIndex,
          instruction: telemetry.event.payload.value.instruction,
          attempt: telemetry.event.payload.value.attempt,
          trace: telemetry.event.payload.value.trace,
          candidateId: telemetry.event.payload.value.candidateId,
          passed: telemetry.event.payload.value.passed,
        };
        break;
      case 'transitionPayload':
        domainPayload = {
          type: 'transition',
          targetThinkState: telemetry.event.payload.value.targetThinkState,
        };
        break;
      case 'escalationPayload':
        domainPayload = {
          type: 'escalation',
          objective: telemetry.event.payload.value.objective,
          contextBrief: telemetry.event.payload.value.contextBrief,
          recommendedFlow: mapEscalationFlowFromProto(
            telemetry.event.payload.value.recommendedFlow
          ),
        };
        break;
    }
  }

  return {
    type: 'telemetry_event',
    channel: telemetry.channel,
    id: telemetry.event?.id || '',
    eventType: telemetry.event?.type || '',
    timestamp: telemetry.event?.timestamp
      ? Temporal.Instant.from(telemetry.event.timestamp)
      : Temporal.Now.instant(),
    message: telemetry.event?.message || '',
    summary: telemetry.event?.summary || '',
    payload: domainPayload,
  };
}