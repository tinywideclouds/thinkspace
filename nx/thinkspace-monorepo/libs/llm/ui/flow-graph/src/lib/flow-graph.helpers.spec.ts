import { describe, it, expect } from 'vitest';
import { ContextStage, FlowStagePlanConfig, PreviewContext } from '@org/llm-core-facade';
import { ChatItem, FlowExecutionChatItem } from '@org/llm-state-chat';
import { LayoutNode } from './flow-graph.models';
import {
  buildCandidateNodeBadges,
  buildFlowBranchSummaries,
  buildPlannedDagInputs,
  createDefaultStagePlanConfig,
  extractPlannedBranches,
  isFlowGateSystemItem,
  resolveFlowNodesWithMainResolutions,
  resolveNodeParentIdsInFlow,
} from './flow-graph.helpers';

describe('flow-graph.helpers', () => {
  const ts = () => ({ toString: () => '2026-12-08T12:00:00Z' }) as unknown as Temporal.Instant;

  describe('isFlowGateSystemItem', () => {
    it('classifies review, strategy, and join system items via durable gate_kind metadata or legacy content', () => {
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
    it('derives branch statuses (merged, failed, planned) and includes dynamic synthesis branches', () => {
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
    it('suppresses downstream planned synthesis/merge nodes once a live review gate is already present', () => {
      const rootNode: ChatItem = {
        id: 'mgr-1',
        type: 'model',
        timestamp: ts(),
        tombstoned: false,
        content: 'Plan',
      };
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