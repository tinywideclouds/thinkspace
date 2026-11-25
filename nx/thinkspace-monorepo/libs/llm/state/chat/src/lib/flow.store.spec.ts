import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { FlowStore } from './flow.store';
import { GraphStore } from './graph.store';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { ChatItem } from './chat.models';
import { describe, beforeEach, it, expect } from 'vitest';

describe('FlowStore', () => {
  let store: FlowStore;
  let graphStore: GraphStore;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        FlowStore,
        GraphStore,
        provideHttpClient(),
        provideHttpClientTesting(),
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('golang'),
            activeChatId: signal('chat-1'),
          },
        },
      ],
    });
    store = TestBed.inject(FlowStore);
    graphStore = TestBed.inject(GraphStore);
  });

  it('should process telemetry events and update flow and agent states across channels', () => {
    store.processTelemetry({
      type: 'telemetry_event',
      channel: 'manager',
      id: '1',
      eventType: 'flow_start',
      timestamp: Temporal.Now.instant(),
      message: '',
      summary: '',
      payload: { type: 'flow', flowId: 'f1', taskId: 't1', agentCount: 1 },
    });

    expect(store.flowStates().has('f1')).toBe(true);
    expect(store.flowStates().get('f1')?.status).toBe('running');

    store.processTelemetry({
      type: 'telemetry_event',
      channel: 'agent-1',
      id: '2',
      eventType: 'agent_status',
      timestamp: Temporal.Now.instant(),
      message: 'Executing instructions...',
      summary: '',
      payload: {
        type: 'agent',
        flowId: 'f1',
        agentId: 'agent-1',
        agentIndex: 1,
        instruction: 'Do task',
        attempt: 1,
        trace: '',
        candidateId: '',
        passed: false,
      },
    });

    expect(store.flowStates().get('f1')?.agents.has('agent-1')).toBe(true);
    expect(store.flowStates().get('f1')?.agents.get('agent-1')?.status).toBe('Executing instructions...');

    store.processTelemetry({
      type: 'telemetry_event',
      channel: 'manager',
      id: '3',
      eventType: 'flow_complete',
      timestamp: Temporal.Now.instant(),
      message: 'Flow pipeline completed',
      summary: '',
      payload: {
        type: 'agent',
        flowId: 'f1',
        agentId: 'agent-1',
        agentIndex: 1,
        instruction: '',
        attempt: 1,
        trace: '',
        candidateId: 'cand-1',
        passed: true,
      },
    });

    const agentState = store.flowStates().get('f1')?.agents.get('agent-1');
    expect(agentState?.status).toBe('completed');
    expect(agentState?.passed).toBe(true);

    store.processTelemetry({
      type: 'telemetry_event',
      channel: 'manager',
      id: '4',
      eventType: 'flow_complete',
      timestamp: Temporal.Now.instant(),
      message: '',
      summary: '',
      payload: { type: 'flow', flowId: 'f1', taskId: 't1', agentCount: 1 },
    });

    expect(store.flowStates().get('f1')?.status).toBe('completed');
  });

  it('should compute inspectedSubGraphItems and inspectedFileChanges for the active subgraph', () => {
    const coord = { spaceId: 'golang', chatId: 'chat-1', projectionId: 'flow-abc' };
    const flowItem = {
      id: 'exec-1',
      type: 'flow_execution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      content: 'Flow',
      flowId: 'flow-abc',
      taskId: 't1',
      task: 'Refactor auth',
      status: 'COMPLETED',
      error: '',
      agents: [
        {
          agentId: 'agent-1',
          candidateId: 'cand-1',
          passed: true,
          instruction: 'Refactor',
          rawPayload: '',
          verificationTrace: 'Verified auth tests',
          stateDelta: '--- a/src/auth.go\n+++ b/src/auth.go\n@@ -1 +1,2 @@\n package auth\n+func Verify() {}',
        },
      ],
    } as ChatItem;
    const resItem = {
      id: 'res-1',
      type: 'candidate_resolution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      content: 'ACCEPTED',
      candidateId: 'cand-1',
      accepted: true,
      reason: 'LGTM',
    } as ChatItem;

    graphStore.upsert([flowItem, resItem]);
    graphStore.resetProjection(coord, ['exec-1', 'res-1']);

    store.inspectedGraphId.set('flow-abc');
    expect(store.inspectedSubGraphItems()).toEqual([flowItem, resItem]);
    expect(store.inspectedFileChanges()).toEqual([
      {
        path: 'src/auth.go',
        oldPath: undefined,
        status: 'added',
        additions: 1,
        deletions: 0,
        candidateId: 'cand-1',
        agentId: 'agent-1',
        passed: true,
        accepted: true,
        traceSummary: 'Verified auth tests',
        blocks: [
          {
            kind: 'added',
            oldStart: 2,
            oldCount: 0,
            newStart: 2,
            newCount: 1,
            oldLines: undefined,
            newLines: ['func Verify() {}'],
          },
        ],
      },
    ]);

    store.clearSession();
    expect(store.inspectedSubGraphItems()).toEqual([]);
    expect(store.inspectedFileChanges()).toEqual([]);
  });

  it('should clear logs when resetTurn is called and retainLogs is false', () => {
    store.appendSystemLog('INFO', 'Test');
    store.retainLogs.set(false);
    store.resetTurn();
    expect(store.systemLogs().length).toBe(0);
  });
});