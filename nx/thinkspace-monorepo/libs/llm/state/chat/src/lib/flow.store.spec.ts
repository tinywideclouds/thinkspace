import { TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { ChatItem, FlowExecutionChatItem } from '@org/llm-domain-chat';
import { WorkbenchApiService } from '@org/llm-data-access-workbench';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import { WorkbenchService } from '@org/llm-state-workbench';
import { FlowStore, MAX_SYSTEM_LOGS } from './flow.store';
import { GraphStore } from './graph.store';

describe('FlowStore', () => {
  let store: FlowStore;
  let graphStore: GraphStore;
  let workbench: WorkbenchService;
  let workbenchApiMock: { getCandidateDiff: ReturnType<typeof vi.fn> };

  beforeEach(() => {
    workbenchApiMock = {
      getCandidateDiff: vi.fn().mockResolvedValue({
        candidateId: 'cand-1',
        baseBranch: 'main',
        diff: [
          'diff --git a/src/auth.go b/src/auth.go',
          'new file mode 100644',
          '--- /dev/null',
          '+++ b/src/auth.go',
          '@@ -0,0 +1,2 @@',
          '+package auth',
          '+func Verify() {}',
        ].join('\n'),
        files: [],
      }),
    };

    TestBed.configureTestingModule({
      providers: [
        FlowStore,
        GraphStore,
        WorkbenchService,
        { provide: WorkbenchApiService, useValue: workbenchApiMock },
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
    workbench = TestBed.inject(WorkbenchService);
  });

  it('processes telemetry events immutably, tracks retry attempts and completedCount, and auto-vivifies Epic wave flows', () => {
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

    const firstAgentSnapshot = store.flowStates().get('f1')?.agents.get('agent-1');
    expect(firstAgentSnapshot?.status).toBe('Executing instructions...');
    expect(firstAgentSnapshot?.attempt).toBe(1);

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
        attempt: 2,
        trace: '',
        candidateId: 'cand-1',
        passed: true,
      },
    });

    const completedAgentSnapshot = store.flowStates().get('f1')?.agents.get('agent-1');
    expect(completedAgentSnapshot).not.toBe(firstAgentSnapshot);
    expect(completedAgentSnapshot?.status).toBe('completed');
    expect(completedAgentSnapshot?.attempt).toBe(2);
    expect(completedAgentSnapshot?.passed).toBe(true);
    expect(store.flowStates().get('f1')?.completedCount).toBe(1);

    store.processTelemetry({
      type: 'telemetry_event',
      channel: 'wp-1',
      id: '4',
      eventType: 'flow_status',
      timestamp: Temporal.Now.instant(),
      message: 'Running tests and verification...',
      summary: '',
      payload: {
        type: 'agent',
        flowId: 'epic-55',
        agentId: 'wp-1',
        agentIndex: 1,
        instruction: 'Write interfaces',
        attempt: 1,
        trace: '',
        candidateId: '',
        passed: false,
      },
    });
    expect(store.flowStates().get('epic-55')?.agents.get('wp-1')?.status).toBe(
      'Running tests and verification...'
    );
  });

  it('projects lean pointer manifests first and reactively upgrades blocks once WorkbenchService materializes the diff', async () => {
    const coordinate = { spaceId: 'golang', chatId: 'chat-1', projectionId: 'flow-abc' };
    const outcomeItem: ChatItem = {
      id: 'out-1',
      type: 'candidate_resolution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      metadata: { agent_id: 'agent-1' },
      content: 'Candidate verified (1 file changed)',
      candidateId: 'cand-1',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      baseRef: 'main',
      targetRef: 'candidate/cand-1',
      reason: 'Verified auth tests',
      files: [{ path: 'src/auth.go', status: 'added', additions: 2, deletions: 0 }],
    };

    graphStore.upsert([outcomeItem]);
    graphStore.resetProjection(coordinate, ['out-1']);
    store.inspectedGraphId.set('flow-abc');

    expect(store.inspectedFileChanges()).toEqual([
      {
        path: 'src/auth.go',
        oldPath: undefined,
        status: 'added',
        additions: 2,
        deletions: 0,
        blocks: [],
        candidateId: 'cand-1',
        agentId: 'agent-1',
        passed: true,
        verificationStatus: 'verified',
        resolutionStatus: 'pending',
        accepted: false,
        baseRef: 'main',
        targetRef: 'candidate/cand-1',
        traceSummary: 'Verified auth tests',
        hydrated: false,
      },
    ]);

    await workbench.materializeCandidateDiff('cand-1', 'main');
    expect(workbenchApiMock.getCandidateDiff).toHaveBeenCalledWith('golang', 'cand-1', 'main');

    const hydratedChanges = store.inspectedFileChanges();
    expect(hydratedChanges).toHaveLength(1);
    expect(hydratedChanges[0].hydrated).toBe(true);
    expect(hydratedChanges[0].blocks).toEqual([
      {
        kind: 'added',
        oldStart: 1,
        oldCount: 0,
        newStart: 1,
        newCount: 2,
        oldLines: undefined,
        newLines: ['package auth', 'func Verify() {}'],
      },
    ]);

    store.clearSession();
    expect(store.inspectedSubGraphItems()).toEqual([]);
    expect(store.inspectedFileChanges()).toEqual([]);
  });

  it('supports Epic subgraph drill-down navigation and O(1) live flow lookup', () => {
    const epicFlowItem: FlowExecutionChatItem = {
      id: 'epic-node-1',
      type: 'flow_execution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      content: 'Running Epic',
      flowId: 'epic-1',
      taskId: 'chat-1',
      task: 'Build Epic',
      status: 'RUNNING',
      error: '',
      agents: [],
    };

    graphStore.upsert([epicFlowItem]);
    store.inspectFlow(epicFlowItem);
    expect(store.inspectedGraphId()).toBe('epic-1');
    expect(store.inspectedLiveFlowItem()?.id).toBe('epic-node-1');
    expect(store.inspectedParentGraphId()).toBeNull();

    store.drillIntoSubGraph('flow-child-wp-2');
    expect(store.inspectedGraphId()).toBe('flow-child-wp-2');
    expect(store.inspectedParentGraphId()).toBe('epic-1');

    store.returnToParentGraph();
    expect(store.inspectedGraphId()).toBe('epic-1');
    expect(store.inspectedParentGraphId()).toBeNull();

    store.closeInspection();
    expect(store.inspectedGraphId()).toBeNull();
    expect(store.inspectedFlow()).toBeNull();
  });

  it('caps retained systemLogs at MAX_SYSTEM_LOGS and clears logs when resetTurn is called with retainLogs false', () => {
    store.toggleRetainLogs();
    expect(store.retainLogs()).toBe(true);

    for (let i = 0; i < MAX_SYSTEM_LOGS + 25; i++) {
      store.appendSystemLog('INFO', `Log ${i}`);
    }
    expect(store.systemLogs()).toHaveLength(MAX_SYSTEM_LOGS);
    expect(store.systemLogs()[0].message).toBe('Log 25');

    store.toggleRetainLogs();
    store.resetTurn();
    expect(store.systemLogs().length).toBe(0);
  });
});