import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { FlowStore } from './flow.store';
import { GraphStore } from './graph.store';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { WorkbenchService } from './workbench.service';
import { ChatItem } from './chat.models';
import { describe, beforeEach, afterEach, it, expect } from 'vitest';

describe('FlowStore', () => {
  let store: FlowStore;
  let graphStore: GraphStore;
  let workbench: WorkbenchService;
  let httpMock: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [
        FlowStore,
        GraphStore,
        WorkbenchService,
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
    workbench = TestBed.inject(WorkbenchService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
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
    expect(store.flowStates().get('f1')?.agents.get('agent-1')?.status).toBe(
      'Executing instructions...'
    );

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

  it('should project lean pointer manifests first and reactively upgrade blocks once WorkbenchService materializes the diff', async () => {
    const coord = { spaceId: 'golang', chatId: 'chat-1', projectionId: 'flow-abc' };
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
    graphStore.resetProjection(coord, ['out-1']);
    store.inspectedGraphId.set('flow-abc');

    // Before lazy diff fetch: pointer manifest renders immediately with empty blocks and hydrated=false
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

    // Trigger lazy diff materialization via WorkbenchService
    const diffPromise = workbench.materializeCandidateDiff('cand-1', 'main');
    const req = httpMock.expectOne(
      (r) =>
        r.url === '/api/spaces/golang/workbench/diff' &&
        r.params.get('candidate_id') === 'cand-1'
    );
    req.flush({
      candidate_id: 'cand-1',
      base_branch: 'main',
      diff: [
        'diff --git a/src/auth.go b/src/auth.go',
        'new file mode 100644',
        '--- /dev/null',
        '+++ b/src/auth.go',
        '@@ -0,0 +1,2 @@',
        '+package auth',
        '+func Verify() {}',
      ].join('\n'),
    });
    await diffPromise;

    // Signal automatically upgrades to hydrated=true with parsed ChangeBlocks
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

  it('should clear logs when resetTurn is called and retainLogs is false', () => {
    store.appendSystemLog('INFO', 'Test');
    store.retainLogs.set(false);
    store.resetTurn();
    expect(store.systemLogs().length).toBe(0);
  });
});