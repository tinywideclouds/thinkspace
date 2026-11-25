import { Injectable, computed, inject, signal } from '@angular/core';
import {
  FileChangeRecord,
  createFileChangeRecord,
  diffTextToChangeBlocks,
  summarizeTraceOrInstruction,
} from '@org/core-file-utils';
import { TelemetryEvent } from '@org/llm-core-facade';
import {
  ChatItem,
  FlowAgentState,
  FlowExecutionChatItem,
  FlowState,
  LogItem,
  TimelineEntry,
} from './chat.models';
import { GraphStore } from './graph.store';
import { ThinkspaceStateService } from './thinkspace-state.service';

function extractFileChangesFromItems(items: ChatItem[]): FileChangeRecord[] {
  const acceptedByCandidate = new Map<string, boolean>();
  for (const item of items) {
    if (item.type === 'candidate_resolution' && item.candidateId) {
      acceptedByCandidate.set(item.candidateId, item.accepted);
    }
  }

  const records: FileChangeRecord[] = [];
  for (const item of items) {
    if (item.type === 'flow_execution') {
      for (const agent of item.agents) {
        if (!agent.stateDelta) {
          continue;
        }
        const pathMatch = /^\+\+\+ b\/(.+)$/m.exec(agent.stateDelta) ?? /^--- a\/(.+)$/m.exec(agent.stateDelta);
        const filePath = pathMatch ? pathMatch[1].trim() : `${agent.agentId}/delta`;
        const blocks = diffTextToChangeBlocks(agent.stateDelta);
        const accepted = agent.candidateId ? acceptedByCandidate.get(agent.candidateId) : undefined;
        records.push(
          createFileChangeRecord({
            path: filePath,
            blocks,
            candidateId: agent.candidateId || undefined,
            agentId: agent.agentId,
            passed: agent.passed,
            accepted,
            traceSummary: summarizeTraceOrInstruction(agent.verificationTrace, agent.instruction),
          })
        );
      }
    } else if (item.type === 'file_delta' && item.path) {
      const blocks = item.previewSnippet ? diffTextToChangeBlocks(item.previewSnippet) : [];
      records.push(
        createFileChangeRecord({
          path: item.path,
          blocks,
          traceSummary: summarizeTraceOrInstruction(item.content),
        })
      );
    }
  }

  return records;
}

@Injectable({ providedIn: 'root' })
export class FlowStore {
  private graph = inject(GraphStore);
  private workspace = inject(ThinkspaceStateService);

  public flowStates = signal(new Map<string, FlowState>());
  public systemLogs = signal<LogItem[]>([]);
  public retainLogs = signal(false);

  public inspectedFlow = signal<FlowExecutionChatItem | null>(null);
  public inspectedGraphId = signal<string | null>(null);

  public inspectedSubGraphItems = computed<ChatItem[]>(() => {
    const spaceId = this.workspace.activeSpaceId();
    const chatId = this.workspace.activeChatId();
    const graphId = this.inspectedGraphId() || this.inspectedFlow()?.flowId;
    if (!spaceId || !chatId || !graphId) {
      return [];
    }
    return this.graph.getProjectionItems({ spaceId, chatId, projectionId: graphId });
  });

  public inspectedFileChanges = computed<FileChangeRecord[]>(() => {
    const items = this.inspectedSubGraphItems();
    if (items.length > 0) {
      return extractFileChangesFromItems(items);
    }
    const flow = this.inspectedFlow();
    return flow ? extractFileChangesFromItems([flow]) : [];
  });

  public appendSystemLog(level: string, message: string): void {
    this.systemLogs.update((logs) => [
      ...logs,
      {
        id: crypto.randomUUID(),
        timestamp: Date.now(),
        level,
        message,
      },
    ]);
  }

  public manualClearLogs(): void {
    this.systemLogs.set([]);
  }

  public processTelemetry(event: TelemetryEvent): void {
    if (event.channel === 'manager') {
      this.appendSystemLog('INFO', event.message || event.summary || event.eventType);

      if (event.payload?.type === 'flow') {
        const payload = event.payload;
        if (event.eventType === 'flow_start') {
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
        const flow = newMap.get(payload.flowId);
        if (!flow) return newMap;

        const agents = new Map(flow.agents);
        const existingAgent = agents.get(payload.agentId);

        const agent: FlowAgentState = existingAgent || {
          agentId: payload.agentId,
          agentIndex: payload.agentIndex,
          instruction: payload.instruction,
          status: 'running',
          attempt: 1,
          trace: '',
          passed: false,
          timeline: [],
        };

        const timelineEntry: TimelineEntry = {
          id: event.id || crypto.randomUUID(),
          timestamp: Date.now(),
          message: event.message || event.eventType,
          isError: event.eventType.includes('error') || event.eventType.includes('failed'),
        };

        if (event.eventType === 'agent_status' || event.eventType === 'flow_status') {
          agent.status = event.message || 'running';
        } else if (event.eventType === 'agent_complete' || event.eventType === 'flow_complete') {
          agent.status = payload.passed ? 'completed' : 'failed';
          agent.passed = payload.passed;
          agent.trace = payload.trace;
        } else if (event.eventType === 'agent_error' || event.eventType === 'flow_error') {
          agent.status = event.message || 'verification failed';
          agent.passed = false;
          agent.trace = payload.trace;
        }

        agent.timeline = [...agent.timeline, timelineEntry];
        agents.set(payload.agentId, agent);
        newMap.set(payload.flowId, { ...flow, agents });

        return newMap;
      });
    }
  }

  public inspectFlow(item: FlowExecutionChatItem): void {
    this.inspectedFlow.set(item);
    this.inspectedGraphId.set(item.flowId);
  }

  public resetTurn(): void {
    if (!this.retainLogs()) {
      this.systemLogs.set([]);
    }
  }

  public clearSession(): void {
    this.flowStates.set(new Map<string, FlowState>());
    this.systemLogs.set([]);
    this.inspectedFlow.set(null);
    this.inspectedGraphId.set(null);
  }
}