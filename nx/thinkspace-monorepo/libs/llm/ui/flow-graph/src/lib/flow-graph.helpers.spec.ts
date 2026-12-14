import { describe, it, expect } from 'vitest';
import {
  ChatItem,
  ContextStage,
  FlowExecutionChatItem,
  FlowStagePlanConfig,
  PreviewContext,
} from '@org/llm-domain-chat';
import { LayoutNode } from './flow-graph.models';
import {
  buildCandidateNodeBadges,
  buildFlowBranchSummaries,
  buildPlannedDagInputs,
  classifyFlowNodeSemanticKind,
  createDefaultStagePlanConfig,
  extractPlannedBranches,
  isFlowGateSystemItem,
  resolveFlowExecutionFrontier,
  resolveFlowNodesWithMainResolutions,
  resolveNodeParentIdsInFlow,
  styleFlowDagEdges,
} from './flow-graph.helpers';

describe('flow-graph.helpers', () => {
  const ts = () => ({ toString: () => '2026-12-08T12:00:00Z' }) as unknown as Temporal.Instant;

  describe('isFlowGateSystemItem & classifyFlowNodeSemanticKind', () => {
    it('classifies review, strategy, join, worker, synthesis, audit, and outcome nodes accurately', () => {
      const reviewByMeta: ChatItem = {
        id: 'g-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        metadata: { gate_kind: 'candidate_review' },
        content: 'Checkpoint',
      };
      const strategyByMeta: ChatItem = {
        id: 'g-2',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        metadata: { gate_kind: 'strategy' },
        content: 'Checkpoint',
      };
      const joinSys: ChatItem = {
        id: 'g-3',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        content: 'Generated 2 candidate branches.',
      };
      const workerPrompt: ChatItem = {
        id: 'w-1',
        type: 'prompt',
        timestamp: ts(),
        tombstoned: false,
        metadata: { agent_id: 'agent-1' },
        content: 'Write handler',
      };
      const synthModel: ChatItem = {
        id: 's-1',
        type: 'model',
        timestamp: ts(),
        tombstoned: false,
        metadata: { agent_id: 'synthesis' },
        content: '{"thought":"merge"}',
      };
      const auditModel: ChatItem = {
        id: 'a-1',
        type: 'model',
        timestamp: ts(),
        tombstoned: false,
        metadata: { agent_id: 'challenger' },
        content: '{"thought":"probe"}',
      };
      const plainModel: ChatItem = {
        id: 'm-1',
        type: 'model',
        timestamp: ts(),
        tombstoned: false,
        content: 'Awaiting manual review',
      };

      expect(isFlowGateSystemItem(reviewByMeta)).toBe('review');
      expect(isFlowGateSystemItem(strategyByMeta)).toBe('strategy');
      expect(isFlowGateSystemItem(joinSys)).toBe('join');
      expect(isFlowGateSystemItem(plainModel)).toBeNull();

      expect(classifyFlowNodeSemanticKind(reviewByMeta)).toBe('gate');
      expect(classifyFlowNodeSemanticKind(joinSys)).toBe('fan_in');
      expect(classifyFlowNodeSemanticKind(workerPrompt)).toBe('worker');
      expect(classifyFlowNodeSemanticKind(synthModel)).toBe('synthesis');
      expect(classifyFlowNodeSemanticKind(auditModel)).toBe('audit');
      expect(classifyFlowNodeSemanticKind(plainModel)).toBe('root');
    });
  });

  describe('resolveFlowExecutionFrontier & styleFlowDagEdges', () => {
    it('highlights running worker branches and activates planned synthesis/audit nodes from stageHeadline', () => {
      const nodes: LayoutNode[] = [
        {
          id: 'w1-task',
          x: 0,
          y: 120,
          isPlanned: false,
          data: {
            id: 'w1-task',
            type: 'prompt',
            timestamp: ts(),
            tombstoned: false,
            metadata: { agent_id: 'agent-1' },
            content: 'Task 1',
          },
        },
        {
          id: 'planned-branch-agent-2',
          x: 330,
          y: 120,
          isPlanned: true,
          planned: {
            id: 'planned-branch-agent-2',
            kind: 'branch',
            title: 'Branch: agent-2',
            subtitle: 'Task 2',
            agentId: 'agent-2',
          },
        },
        {
          id: 'planned-synthesis',
          x: 165,
          y: 320,
          isPlanned: true,
          planned: {
            id: 'planned-synthesis',
            kind: 'synthesis',
            title: 'Candidate Synthesis',
            subtitle: 'Merge',
          },
        },
      ];

      const workerFrontier = resolveFlowExecutionFrontier({
        nodes,
        liveStage: {
          isRunning: true,
          stageHeadline: 'Agents executing...',
          agents: new Map([
            [
              'agent-1',
              { agentId: 'agent-1', agentIndex: 1, status: 'running_tests', attempt: 2, passed: false },
            ],
            [
              'agent-2',
              { agentId: 'agent-2', agentIndex: 2, status: 'generating_patch', attempt: 1, passed: false },
            ],
          ]),
        },
      });

      expect(workerFrontier.activeNodeIds.has('w1-task')).toBe(true);
      expect(workerFrontier.activeNodeIds.has('planned-branch-agent-2')).toBe(true);
      expect(workerFrontier.nodeLiveCaptions.get('w1-task')).toBe('Attempt 2 · running tests');

      const styled = styleFlowDagEdges(
        [{ id: 'root->w1-task', sourceId: 'root', targetId: 'w1-task', pathData: 'M 0 0 L 0 120' }],
        nodes,
        workerFrontier.activeNodeIds
      );
      expect(styled[0].stroke).toBe('#38bdf8');

      // Once workers finish and synthesis headline arrives, planned-synthesis lights up
      const synthFrontier = resolveFlowExecutionFrontier({
        nodes,
        liveStage: {
          isRunning: true,
          stageHeadline: 'Synthesizing & verifying candidates...',
          agents: new Map([
            ['agent-1', { agentId: 'agent-1', agentIndex: 1, status: 'completed', attempt: 1, passed: true }],
            ['agent-2', { agentId: 'agent-2', agentIndex: 2, status: 'completed', attempt: 1, passed: true }],
          ]),
        },
      });
      expect(synthFrontier.activeNodeIds.has('planned-synthesis')).toBe(true);
      expect(synthFrontier.nodeLiveCaptions.get('planned-synthesis')).toBe(
        'Synthesizing & verifying candidates...'
      );
    });
  });

  describe('resolveFlowNodesWithMainResolutions, resolveNodeParentIdsInFlow & buildCandidateNodeBadges', () => {
    it('pulls main-timeline Proposal ACCEPTED nodes into the flow graph, attaches them below Review Gate, and upgrades PENDING REVIEW badges to MERGED', () => {
      const candId = 'chat-1-flow-123-agent-1';
      const pendingOutcome: ChatItem = {
        id: 'out-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        metadata: { agent_id: 'agent-1' },
        content: 'Candidate verified (3 files changed)',
        candidateId: candId,
        accepted: false,
        passed: true,
        verificationStatus: 'verified',
        resolutionStatus: 'pending',
        targetRef: `candidate/${candId}`,
        reason: '',
        files: [{ path: 'sumerian/part-1.md', status: 'added', additions: 201, deletions: 0 }],
      };
      const joinNode: ChatItem = {
        id: 'join-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        edges: { parent_0: 'out-1' },
        content: 'Generated 1 candidate branch.',
      };
      const reviewGateOnMain: ChatItem = {
        id: 'gate-rev-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        edges: { parent_id: 'join-1' },
        content: 'Awaiting manual review of candidate branches...',
      };
      const acceptedResolutionOnMain: ChatItem = {
        id: 'res-main-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        content: `Proposal ${candId} ACCEPTED. Reason: Accepted via roster review`,
        candidateId: candId,
        accepted: true,
        resolutionStatus: 'accepted',
        targetRef: `proposal-${candId}`,
        reason: 'Accepted via roster review',
      };
      const unrelatedMainResolution: ChatItem = {
        id: 'res-other',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Proposal other ACCEPTED',
        candidateId: 'chat-1-flow-999-agent-1',
        accepted: true,
        resolutionStatus: 'accepted',
        reason: 'Other flow',
      };

      const cache = new Map<string, ChatItem>([
        [pendingOutcome.id, pendingOutcome],
        [joinNode.id, joinNode],
        [reviewGateOnMain.id, reviewGateOnMain],
        [acceptedResolutionOnMain.id, acceptedResolutionOnMain],
        [unrelatedMainResolution.id, unrelatedMainResolution],
      ]);

      const flowNodes = resolveFlowNodesWithMainResolutions({
        targetFlowId: 'flow-123',
        localNodes: [pendingOutcome, joinNode],
        cache,
        flowItem: null,
      });

      expect(flowNodes.map((n) => n.id)).toEqual([
        'out-1',
        'join-1',
        'gate-rev-1',
        'res-main-1',
      ]);

      const liveMap = new Map(flowNodes.map((n) => [n.id, n]));
      expect(resolveNodeParentIdsInFlow(acceptedResolutionOnMain, liveMap)).toEqual([
        'gate-rev-1',
      ]);

      const outcomeBadges = buildCandidateNodeBadges(pendingOutcome, flowNodes);
      expect(outcomeBadges?.verificationLabel).toBe('VERIFIED');
      expect(outcomeBadges?.resolutionLabel).toBe('MERGED');

      const finalBadges = buildCandidateNodeBadges(acceptedResolutionOnMain, flowNodes);
      expect(finalBadges?.resolutionLabel).toBe('MERGED');
      expect(finalBadges?.fileCount).toBe(1);
      expect(finalBadges?.additions).toBe(201);
    });
  });

  describe('extractPlannedBranches & createDefaultStagePlanConfig', () => {
    it('extracts branch seeds from preview history and builds default FlowStagePlanConfig', () => {
      const preview: PreviewContext = {
        spaceId: 'golang',
        chatId: 'chat-1',
        stage: ContextStage.WORKER,
        managerSystemPrompt: 'Rules',
        longTermMemory: [],
        recentHistory: ['[catalyst] Draft part 1', '[agent-2] Draft part 2'],
        fileContexts: [
          { path: 'src/a.go', level: 'injected', tokenCount: 100 },
          { path: 'src/go.mod', level: 'structural', tokenCount: 10 },
        ],
        focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
      };

      const seeds = extractPlannedBranches(null, preview);
      expect(seeds).toEqual([
        { agentId: 'agent-1', instruction: 'Draft part 1' },
        { agentId: 'agent-2', instruction: 'Draft part 2' },
      ]);

      const cfg = createDefaultStagePlanConfig({
        flowItem: null,
        workerPreview: preview,
        supportsChallenge: true,
        challengeTrigger: 'auto_before_review',
        challengeRetention: 'ephemeral',
      });
      expect(cfg).toEqual({
        fanInPreset: 'ask_at_gate',
        autoAccept: false,
        challengePreset: 'auto',
        challengeRetention: 'ephemeral',
        retainedFilePaths: ['src/a.go'],
        branchInstructions: {
          'agent-1': 'Draft part 1',
          'agent-2': 'Draft part 2',
        },
      });
    });
  });

  describe('buildFlowBranchSummaries', () => {
    it('derives branch statuses (merged, failed, planned, running with liveDetail) and includes dynamic synthesis branches', () => {
      const flowItem: FlowExecutionChatItem = {
        id: 'f-1',
        type: 'flow_execution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Running',
        flowId: 'flow-1',
        taskId: 'chat-1',
        task: 'Task',
        status: 'RUNNING',
        error: '',
        agents: [
          {
            agentId: 'agent-1',
            candidateId: 'cand-1',
            passed: true,
            instruction: 'Impl A',
            rawPayload: '',
            verificationTrace: '',
            stateDelta: '',
            files: [{ path: 'src/a.go', status: 'modified', additions: 5, deletions: 1 }],
          },
          {
            agentId: 'agent-2',
            passed: false,
            instruction: 'Impl B',
            rawPayload: '',
            verificationTrace: '',
            stateDelta: '',
            files: [],
          },
        ],
      };

      const layoutNodes: LayoutNode[] = [
        {
          id: 'out-1',
          x: 0,
          y: 200,
          isPlanned: false,
          data: {
            id: 'out-1',
            type: 'candidate_resolution',
            timestamp: ts(),
            tombstoned: false,
            metadata: { agent_id: 'agent-1' },
            content: 'Merged',
            candidateId: 'cand-1',
            accepted: true,
            resolutionStatus: 'accepted',
            reason: '',
            files: [{ path: 'src/a.go', status: 'modified', additions: 5, deletions: 1 }],
          },
        },
        {
          id: 'planned-branch-agent-2',
          x: 330,
          y: 200,
          isPlanned: true,
          planned: {
            id: 'planned-branch-agent-2',
            kind: 'branch',
            title: 'Branch: agent-2',
            subtitle: 'Impl B',
            agentId: 'agent-2',
          },
        },
        {
          id: 'out-synth',
          x: 165,
          y: 400,
          isPlanned: false,
          data: {
            id: 'out-synth',
            type: 'candidate_resolution',
            timestamp: ts(),
            tombstoned: false,
            metadata: { agent_id: 'synthesis' },
            content: 'Verify failed',
            candidateId: 'cand-synth',
            accepted: false,
            passed: false,
            verificationStatus: 'verify_failed',
            resolutionStatus: 'pending',
            reason: 'compile err',
          },
        },
      ];

      const config: FlowStagePlanConfig = {
        fanInPreset: 'ask_at_gate',
        autoAccept: false,
        challengePreset: 'off',
        challengeRetention: '',
        retainedFilePaths: [],
        branchInstructions: { 'agent-2': 'Overridden Impl B' },
      };

      const summaries = buildFlowBranchSummaries({
        layoutNodes,
        flowItem,
        workerPreview: null,
        config,
      });

      expect(summaries).toEqual([
        {
          agentId: 'agent-1',
          instruction: 'Impl A',
          status: 'merged',
          targetNodeId: 'out-1',
          isPlanned: false,
          fileCount: 1,
        },
        {
          agentId: 'agent-2',
          instruction: 'Overridden Impl B',
          status: 'planned',
          targetNodeId: 'planned-branch-agent-2',
          isPlanned: true,
          fileCount: 0,
        },
        {
          agentId: 'synthesis',
          instruction: 'Verify failed',
          status: 'failed',
          targetNodeId: 'out-synth',
          isPlanned: false,
          fileCount: 0,
        },
      ]);
    });
  });

  describe('buildPlannedDagInputs', () => {
    it('omits planned-fan-in for single-agent runs and suppresses downstream planned stages once a live review gate is present', () => {
      const rootNode: ChatItem = {
        id: 'mgr-1',
        type: 'model',
        timestamp: ts(),
        tombstoned: false,
        content: 'Plan',
      };
      const singleBranchCfg: FlowStagePlanConfig = {
        fanInPreset: 'ask_at_gate',
        autoAccept: false,
        challengePreset: 'off',
        challengeRetention: '',
        retainedFilePaths: [],
        branchInstructions: { 'agent-1': 'Do A' },
      };

      const singleInputs = buildPlannedDagInputs({
        liveNodes: [rootNode],
        rootAnchorNode: rootNode,
        flowItem: {
          id: 'f-single',
          type: 'flow_execution',
          timestamp: ts(),
          tombstoned: false,
          content: 'Running',
          flowId: 'flow-single',
          taskId: 'chat-1',
          task: 'Single worker task',
          status: 'RUNNING',
          error: '',
          agents: [],
        },
        workerPreview: null,
        config: singleBranchCfg,
        supportsChallenge: false,
      });
      expect(singleInputs.map((n) => n.id)).toEqual([
        'mgr-1',
        'planned-branch-agent-1',
        'planned-merge',
      ]);

      const reviewGate: ChatItem = {
        id: 'gate-rev-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        metadata: { gate_kind: 'candidate_review', candidate_ids: 'cand-1' },
        edges: { parent_id: 'mgr-1' },
        content: 'Awaiting manual review of candidate branches...',
      };
      const cfg: FlowStagePlanConfig = {
        fanInPreset: 'refine',
        autoAccept: false,
        challengePreset: 'auto',
        challengeRetention: 'ephemeral',
        retainedFilePaths: [],
        branchInstructions: { 'agent-1': 'Do A' },
      };

      const dagInputs = buildPlannedDagInputs({
        liveNodes: [rootNode, reviewGate],
        rootAnchorNode: rootNode,
        flowItem: null,
        workerPreview: null,
        config: cfg,
        supportsChallenge: true,
        awaitingHumanResolution: true,
      });

      const ids = dagInputs.map((n) => n.id);
      expect(ids).toContain('gate-rev-1');
      expect(ids).not.toContain('planned-synthesis');
      expect(ids).not.toContain('planned-adversarial-audit');
      expect(ids).not.toContain('planned-merge');
    });
  });
});