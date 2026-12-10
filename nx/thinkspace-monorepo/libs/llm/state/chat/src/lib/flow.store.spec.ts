import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import {
  FlowStore,
  MAX_SYSTEM_LOGS,
  buildPlannedFlowStageNodes,
  extractNodeFileChanges,
  extractWorkPackageFileChanges,
} from './flow.store';
import { GraphStore } from './graph.store';
import { ThinkspaceStateService } from './thinkspace-state.service';
import { WorkbenchService } from './workbench.service';
import { ChatItem, FlowExecutionChatItem } from './chat.models';
import { ContextStage, PreviewContext } from '@org/llm-core-facade';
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

    const diffPromise = workbench.materializeCandidateDiff('cand-1', 'main');
    const request = httpMock.expectOne(
      (req) =>
        req.url === '/api/spaces/golang/workbench/diff' &&
        req.params.get('candidate_id') === 'cand-1'
    );
    request.flush({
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
    });
    await diffPromise;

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

  it('extracts candidate file changes for gate system nodes via candidate_ids metadata or parent join edges', () => {
    const candOutcome1: ChatItem = {
      id: 'out-1',
      type: 'candidate_resolution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      metadata: { agent_id: 'agent-1' },
      content: 'Candidate verified',
      candidateId: 'cand-shuruppak-1',
      accepted: true,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'accepted',
      targetRef: 'proposal-cand-shuruppak-1',
      reason: 'Merged by user',
      files: [{ path: 'docs/part-1.md', status: 'added', additions: 45, deletions: 0 }],
    };
    const candOutcome2: ChatItem = {
      id: 'out-2',
      type: 'candidate_resolution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      metadata: { agent_id: 'agent-2' },
      content: 'Candidate verified',
      candidateId: 'cand-other',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'rejected',
      targetRef: 'proposal-cand-other',
      reason: 'Rejected',
      files: [{ path: 'docs/unrelated.md', status: 'added', additions: 10, deletions: 0 }],
    };
    const joinNode: ChatItem = {
      id: 'join-1',
      type: 'system',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      edges: { parent_0: 'out-1' },
      content: '1 candidate ready',
    };

    const metaGateNode: ChatItem = {
      id: 'gate-meta',
      type: 'system',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      metadata: {
        gate_kind: 'candidate_review',
        flow_id: 'flow-1',
        candidate_ids: 'candidate/cand-shuruppak-1',
      },
      edges: { parent_id: 'join-1' },
      content: 'Awaiting manual review of candidate branches...',
    };

    const changesFromMeta = extractNodeFileChanges(metaGateNode, [
      candOutcome1,
      candOutcome2,
      joinNode,
      metaGateNode,
    ]);
    expect(changesFromMeta).toHaveLength(1);
    expect(changesFromMeta[0].path).toBe('docs/part-1.md');
    expect(changesFromMeta[0].resolutionStatus).toBe('accepted');

    const legacyGateNode: ChatItem = {
      id: 'gate-legacy',
      type: 'system',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      edges: { parent_id: 'join-1' },
      content: 'Awaiting manual review of candidate branches...',
    };
    const changesFromEdges = extractNodeFileChanges(legacyGateNode, [
      candOutcome1,
      candOutcome2,
      joinNode,
      legacyGateNode,
    ]);
    expect(changesFromEdges).toHaveLength(1);
    expect(changesFromEdges[0].path).toBe('docs/part-1.md');
  });

  it('supports Epic subgraph drill-down navigation, O(1) live flow lookup, work-package file scoping, and direct/collaborative/competitive stage nodes', () => {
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

    const pkgChanges = extractWorkPackageFileChanges(
      {
        id: 'wp-auth',
        title: 'Auth',
        instruction: 'Add auth',
        dependsOn: [],
        targetFiles: ['src/auth.go'],
        agentCount: 1,
        requireGate: false,
        status: 'completed',
        candidateId: 'cand-wp-auth',
        attempt: 1,
      },
      [
        {
          id: 'res-auth',
          type: 'candidate_resolution',
          timestamp: Temporal.Now.instant(),
          tombstoned: false,
          content: 'Verified',
          candidateId: 'cand-wp-auth',
          accepted: false,
          reason: '',
          files: [{ path: 'src/auth.go', status: 'added', additions: 10, deletions: 0 }],
        },
        {
          id: 'res-other',
          type: 'candidate_resolution',
          timestamp: Temporal.Now.instant(),
          tombstoned: false,
          content: 'Verified',
          candidateId: 'cand-wp-other',
          accepted: false,
          reason: '',
          files: [{ path: 'src/other.go', status: 'added', additions: 4, deletions: 0 }],
        },
      ]
    );
    expect(pkgChanges).toHaveLength(1);
    expect(pkgChanges[0].path).toBe('src/auth.go');

    const basePreview: PreviewContext = {
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Rules',
      longTermMemory: [],
      recentHistory: ['[agent-1] Approach A'],
      fileContexts: [{ path: 'src/a.go', level: 'injected', tokenCount: 80 }],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    };

    const directNodes = buildPlannedFlowStageNodes(basePreview, {
      fanInPreset: 'refine',
      autoAccept: true,
      challengePreset: 'off',
      challengeRetention: '',
      retainedFilePaths: ['src/a.go'],
      branchInstructions: { 'agent-1': 'Write tales' },
    });
    expect(directNodes.map((n) => n.kind)).toEqual(['branch', 'merge']);
    expect(directNodes[0].title).toBe('Worker Draft (agent-1)');

    const collabNodes = buildPlannedFlowStageNodes(
      basePreview,
      {
        fanInPreset: 'refine',
        autoAccept: true,
        challengePreset: 'off',
        challengeRetention: '',
        retainedFilePaths: ['src/a.go'],
        branchInstructions: { 'agent-1': 'File 1', 'agent-2': 'File 2' },
      },
      null,
      'collaborative'
    );
    expect(collabNodes.map((n) => n.kind)).toEqual(['branch', 'branch', 'fan_in', 'merge']);
    expect(collabNodes[2].title).toBe('Mechanical Branch Assembly');

    const competitiveNodes = buildPlannedFlowStageNodes(basePreview, {
      fanInPreset: 'refine',
      autoAccept: true,
      challengePreset: 'auto',
      challengeRetention: 'ephemeral',
      retainedFilePaths: ['src/a.go'],
      branchInstructions: {
        'agent-1': 'Approach A',
        'agent-2': 'Approach B',
      },
    });
    expect(competitiveNodes.map((node) => node.kind)).toEqual([
      'branch',
      'branch',
      'fan_in',
      'synthesis',
      'adversarial_audit',
      'merge',
    ]);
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