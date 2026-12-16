import { Injectable, computed, inject, signal } from '@angular/core';
import {
  ChatItem,
  FlowExecutionChatItem,
  InspectedFileChange,
  TelemetryEvent,
  extractInspectedFileChanges,
} from '@org/llm-domain-chat';
import { CandidateDiffLookup } from '@org/llm-domain-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import { GraphStore } from './graph.store';

export interface LogItem {
  id: string;
  timestamp: number;
  level: string;
  message: string;
}

export interface TimelineEntry {
  id: string;
  timestamp: number;
  message: string;
  isError: boolean;
}

export interface FlowAgentState {
  agentId: string;
  agentIndex: number;
  instruction: string;
  status: string;
  attempt: number;
  trace: string;
  passed: boolean;
  timeline: TimelineEntry[];
}

export interface FlowState {
  flowId: string;
  taskId: string;
  agentCount: number;
  completedCount: number;
  status: 'running' | 'completed';
  agents: Map<string, FlowAgentState>;
}

export const MAX_SYSTEM_LOGS = 500;

let fallbackIdCounter = 0;

function generateClientId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  fallbackIdCounter += 1;
  return `id-${Date.now()}-${fallbackIdCounter}`;
}

@Injectable({ providedIn: 'root' })
export class FlowStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);
  private workbench = inject(WorkbenchService);

  public flowStates = signal(new Map<string, FlowState>());
  public systemLogs = signal<LogItem[]>([]);
  public retainLogs = signal(false);

  public inspectedFlow = signal<FlowExecutionChatItem | null>(null);
  public inspectedGraphId = signal<string | null>(null);
  public inspectedParentGraphId = signal<string | null>(null);

  public inspectedLiveFlowItem = computed<FlowExecutionChatItem | null>(() => {
    const graphId = this.inspectedGraphId();
    if (!graphId) {
      return null;
    }
    const indexed = this.graph.getFlowNode(graphId);
    if (indexed) {
      return indexed;
    }
    const snapshot = this.inspectedFlow();
    return snapshot?.flowId === graphId ? snapshot : null;
  });

  public inspectedSubGraphItems = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const graphId = this.inspectedGraphId() || this.inspectedFlow()?.flowId;
    if (!spaceId || !chatId || !graphId) {
      return [];
    }
    return this.graph.getProjectionItems({ spaceId, chatId, projectionId: graphId });
  });

  public inspectedFileChanges = computed<InspectedFileChange[]>(() => {
    const lookup: CandidateDiffLookup = (candId, baseBranch) =>
      this.workbench.getCachedCandidateDiff(candId, baseBranch);
    const subItems = this.inspectedSubGraphItems();
    const flow = this.inspectedLiveFlowItem() || this.inspectedFlow();
    const combined =
      subItems.length > 0
        ? flow && !subItems.some((item) => item.id === flow.id)
          ? [flow, ...subItems]
          : subItems
        : flow
          ? [flow]
          : [];
    return combined.length > 0 ? extractInspectedFileChanges(combined, lookup) : [];
  });

  public toggleRetainLogs(): void {
    this.retainLogs.update((current) => !current);
  }

  public appendSystemLog(level: string, message: string): void {
    const entry: LogItem = {
      id: generateClientId(),
      timestamp: Date.now(),
      level,
      message,
    };
    this.systemLogs.update((logs) => {
      const next = [...logs, entry];
      return next.length > MAX_SYSTEM_LOGS ? next.slice(next.length - MAX_SYSTEM_LOGS) : next;
    });
  }

  public manualClearLogs(): void {
    this.systemLogs.set([]);
  }

  public processTelemetry(event: TelemetryEvent): void {
    if (event.channel === 'manager') {
      const logLevel =
        event.eventType === 'flow_attempt_failed' || event.eventType.includes('error')
          ? 'WARN'
          : 'INFO';
      this.appendSystemLog(logLevel, event.message || event.summary || event.eventType);

      if (event.payload?.type === 'flow') {
        const payload = event.payload;
        if (event.eventType === 'flow_start' || event.eventType === 'flow_retry') {
          this.flowStates.update((map) => {
            const newMap = new Map(map);
            newMap.set(payload.flowId, {
              flowId: payload.flowId,
              taskId: payload.taskId,
              agentCount: payload.agentCount,
              completedCount: 0,
              status: 'running',
              agents: new Map<string, FlowAgentState>(),
            });
            return newMap;
          });
        } else if (event.eventType === 'flow_complete') {
          this.flowStates.update((map) => {
            const newMap = new Map(map);
            const flow = newMap.get(payload.flowId);
            if (flow) {
              newMap.set(payload.flowId, { ...flow, status: 'completed' });
            }
            return newMap;
          });
        }
        return;
      }
    }

    if (event.payload?.type === 'agent') {
      const payload = event.payload;

      this.flowStates.update((map) => {
        const newMap = new Map(map);
        const existingFlow = newMap.get(payload.flowId) ?? {
          flowId: payload.flowId,
          taskId: this.workspace.activeChatId() || '',
          agentCount: Math.max(1, payload.agentIndex || 1),
          completedCount: 0,
          status: 'running' as const,
          agents: new Map<string, FlowAgentState>(),
        };

        const agents = new Map(existingFlow.agents);
        const previousAgent = agents.get(payload.agentId);

        let nextStatus = previousAgent?.status ?? 'running';
        let nextPassed = previousAgent?.passed ?? false;
        let nextTrace = previousAgent?.trace ?? '';

        if (event.eventType === 'agent_status' || event.eventType === 'flow_status') {
          nextStatus = event.message || 'running';
        } else if (event.eventType === 'agent_complete' || event.eventType === 'flow_complete') {
          nextStatus = payload.passed ? 'completed' : 'failed';
          nextPassed = payload.passed;
          nextTrace = payload.trace;
        } else if (event.eventType === 'agent_error' || event.eventType === 'flow_error') {
          nextStatus = event.message || 'verification failed';
          nextPassed = false;
          nextTrace = payload.trace;
        }

        const timelineEntry: TimelineEntry = {
          id: event.id || generateClientId(),
          timestamp: Date.now(),
          message: event.message || event.eventType,
          isError: event.eventType.includes('error') || event.eventType.includes('failed'),
        };

        const updatedAgent: FlowAgentState = {
          agentId: payload.agentId,
          agentIndex: payload.agentIndex || previousAgent?.agentIndex || agents.size + 1,
          instruction: payload.instruction || previousAgent?.instruction || '',
          status: nextStatus,
          attempt: payload.attempt > 0 ? payload.attempt : (previousAgent?.attempt ?? 1),
          trace: nextTrace,
          passed: nextPassed,
          timeline: [...(previousAgent?.timeline ?? []), timelineEntry],
        };

        agents.set(payload.agentId, updatedAgent);

        let completedCount = 0;
        for (const candidateAgent of agents.values()) {
          if (candidateAgent.status === 'completed' || candidateAgent.status === 'failed') {
            completedCount++;
          }
        }

        newMap.set(payload.flowId, {
          ...existingFlow,
          agentCount: Math.max(existingFlow.agentCount, agents.size),
          completedCount,
          agents,
        });

        return newMap;
      });
    }
  }

  public inspectFlow(item: FlowExecutionChatItem): void {
    this.inspectedParentGraphId.set(null);
    this.inspectedFlow.set(item);
    this.inspectedGraphId.set(item.flowId);
  }

  public drillIntoSubGraph(subFlowId: string): void {
    const trimmed = subFlowId.trim();
    if (!trimmed) {
      return;
    }
    const currentGraphId = this.inspectedGraphId();
    if (currentGraphId && currentGraphId !== trimmed && !this.inspectedParentGraphId()) {
      this.inspectedParentGraphId.set(currentGraphId);
    }
    this.inspectedGraphId.set(trimmed);
  }

  public returnToParentGraph(): void {
    const parentGraphId = this.inspectedParentGraphId();
    if (!parentGraphId) {
      return;
    }
    this.inspectedGraphId.set(parentGraphId);
    this.inspectedParentGraphId.set(null);
  }

  public closeInspection(): void {
    this.inspectedFlow.set(null);
    this.inspectedGraphId.set(null);
    this.inspectedParentGraphId.set(null);
  }

  public resetTurn(): void {
    if (!this.retainLogs()) {
      this.systemLogs.set([]);
    }
  }

  public clearSession(): void {
    this.flowStates.set(new Map<string, FlowState>());
    this.systemLogs.set([]);
    this.closeInspection();
  }
}