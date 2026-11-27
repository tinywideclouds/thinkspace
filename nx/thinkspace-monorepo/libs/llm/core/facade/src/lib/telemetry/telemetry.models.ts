import { EscalationFlow } from '../turns/turns.models';

export interface FlowTelemetryPayload {
  type: 'flow';
  flowId: string;
  taskId: string;
  agentCount: number;
}

export interface AgentTelemetryPayload {
  type: 'agent';
  flowId: string;
  agentId: string;
  agentIndex: number;
  instruction: string;
  attempt: number;
  trace: string;
  candidateId: string;
  passed: boolean;
}

export interface TransitionTelemetryPayload {
  type: 'transition';
  targetThinkState: string;
}

export interface EscalationTelemetryPayload {
  type: 'escalation';
  objective: string;
  contextBrief: string;
  recommendedFlow: EscalationFlow;
}

export type TelemetryPayload =
  | FlowTelemetryPayload
  | AgentTelemetryPayload
  | TransitionTelemetryPayload
  | EscalationTelemetryPayload;

export interface TelemetryEvent {
  type: 'telemetry_event';
  channel: string;
  id: string;
  eventType: string;
  timestamp: Temporal.Instant;
  message: string;
  summary: string;
  payload?: TelemetryPayload;
}