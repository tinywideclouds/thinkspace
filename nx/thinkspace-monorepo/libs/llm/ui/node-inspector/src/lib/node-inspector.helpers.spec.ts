import { describe, it, expect } from 'vitest';
import { CandidateResolutionChatItem, ChatItem } from '@org/llm-core-facade';
import {
  isNodeActionRequired,
  resolveEffectiveCandidateResolution,
  resolveGateCandidateSummaries,
  resolveLinkedFailureTrace,
  tryParseWorkerModelJson,
} from './node-inspector.helpers';

describe('node-inspector.helpers', () => {
  const ts = () => Temporal.Now.instant();

  describe('tryParseWorkerModelJson', () => {
    it('parses valid worker JSON with thought and patches and supports path fallback', () => {
      const raw = JSON.stringify({
        thought: '  Extract route handlers  ',
        patches: [
          { file: 'src/routes.go', action: 'full_replace' },
          { path: 'src/math.go' },
        ],
      });

      expect(tryParseWorkerModelJson(raw)).toEqual({
        thought: 'Extract route handlers',
        patches: [
          { file: 'src/routes.go', action: 'full_replace' },
          { file: 'src/math.go', action: 'modify' },
        ],
      });
    });

    it('returns null for plain markdown, malformed JSON, or unrelated JSON objects', () => {
      expect(tryParseWorkerModelJson('Here is a normal markdown reply.')).toBeNull();
      expect(tryParseWorkerModelJson('{broken json}')).toBeNull();
      expect(tryParseWorkerModelJson('{"unrelated": 123}')).toBeNull();
    });
  });

  describe('resolveEffectiveCandidateResolution', () => {
    it('upgrades a pending candidate outcome when a terminal accepted resolution exists in contextItems', () => {
      const pendingOutcome: CandidateResolutionChatItem = {
        id: 'out-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Candidate verified',
        candidateId: 'cand-shuruppak',
        accepted: false,
        passed: true,
        verificationStatus: 'verified',
        resolutionStatus: 'pending',
        targetRef: 'candidate/cand-shuruppak',
        reason: '',
      };
      const mainAccepted: CandidateResolutionChatItem = {
        id: 'res-main-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Proposal cand-shuruppak ACCEPTED.',
        candidateId: 'cand-shuruppak',
        accepted: true,
        resolutionStatus: 'accepted',
        targetRef: 'proposal-cand-shuruppak',
        reason: 'Accepted via roster review',
      };

      const effective = resolveEffectiveCandidateResolution(pendingOutcome, [
        pendingOutcome,
        mainAccepted,
      ]);
      expect(effective.accepted).toBe(true);
      expect(effective.resolutionStatus).toBe('accepted');
      expect(effective.targetRef).toBe('proposal-cand-shuruppak');
    });
  });

  describe('resolveLinkedFailureTrace', () => {
    it('merges parent verification failure trace onto an accepted final candidate_resolution node', () => {
      const failedOutcome: ChatItem = {
        id: 'out-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Candidate verification failed',
        candidateId: 'candidate/cand-42',
        accepted: false,
        passed: false,
        verificationStatus: 'verify_failed',
        resolutionStatus: 'pending',
        reason: '[VERIFY] go test ./...: FAILED\nsrc/add_test.go:9: expected 5',
      };
      const acceptedResolution: ChatItem = {
        id: 'res-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Proposal ACCEPTED',
        candidateId: 'cand-42',
        accepted: true,
        resolutionStatus: 'accepted',
        reason: 'Accepted by user to fix manually',
      };

      const trace = resolveLinkedFailureTrace(acceptedResolution, [
        failedOutcome,
        acceptedResolution,
      ]);
      expect(trace).toContain('Accepted by user to fix manually');
      expect(trace).toContain('src/add_test.go:9: expected 5');
    });

    it('falls back to flow_execution agent verificationTrace for a failed worker model node', () => {
      const workerModel: ChatItem = {
        id: 'm-1',
        type: 'model',
        timestamp: ts(),
        tombstoned: false,
        metadata: { agent_id: 'synthesis' },
        content: '{"thought":"Attempt","patches":[]}',
      };
      const flowNode: ChatItem = {
        id: 'f-1',
        type: 'flow_execution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Synthesis failed',
        flowId: 'flow-1',
        taskId: 't-1',
        task: 'Merge',
        status: 'COMPLETED',
        error: 'Patch Error: invalid syntax',
        agents: [
          {
            agentId: 'synthesis',
            passed: false,
            instruction: 'Merge branches',
            rawPayload: '',
            verificationTrace: 'Patch Error: invalid syntax',
            stateDelta: '',
            files: [],
          },
        ],
      };

      expect(resolveLinkedFailureTrace(workerModel, [workerModel, flowNode])).toBe(
        'Patch Error: invalid syntax'
      );
      expect(resolveLinkedFailureTrace(flowNode, [flowNode])).toBe(
        'Patch Error: invalid syntax'
      );
    });
  });

  describe('resolveGateCandidateSummaries', () => {
    it('projects verification and resolution state for candidate_ids stamped on a review gate node and falls back to join edges for legacy gates', () => {
      const verifiedOutcome: ChatItem = {
        id: 'out-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        metadata: { agent_id: 'agent-1' },
        content: 'Candidate verified',
        candidateId: 'cand-1',
        accepted: false,
        passed: true,
        verificationStatus: 'verified',
        resolutionStatus: 'pending',
        targetRef: 'candidate/cand-1',
        reason: '',
        files: [{ path: 'docs/part-1.md', status: 'added', additions: 20, deletions: 0 }],
      };
      const finalAccepted: ChatItem = {
        id: 'res-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        metadata: { agent_id: 'agent-1' },
        content: 'Proposal ACCEPTED',
        candidateId: 'cand-1',
        accepted: true,
        passed: true,
        verificationStatus: 'verified',
        resolutionStatus: 'accepted',
        targetRef: 'proposal-cand-1',
        reason: 'Clean Sumerian edition',
      };
      const reviewGate: ChatItem = {
        id: 'gate-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        metadata: {
          gate_kind: 'candidate_review',
          flow_id: 'flow-1',
          candidate_ids: 'candidate/cand-1,cand-2',
        },
        content: 'Awaiting manual review of candidate branches...',
      };

      const summaries = resolveGateCandidateSummaries(reviewGate, [
        verifiedOutcome,
        finalAccepted,
        reviewGate,
      ]);
      expect(summaries).toHaveLength(2);
      expect(summaries[0]).toMatchObject({
        candidateId: 'cand-1',
        agentId: 'agent-1',
        verificationStatus: 'verified',
        resolutionStatus: 'accepted',
        accepted: true,
        targetRef: 'proposal-cand-1',
        fileCount: 1,
        reason: 'Clean Sumerian edition',
      });
      expect(summaries[1]).toMatchObject({
        candidateId: 'cand-2',
        resolutionStatus: 'pending',
        targetRef: 'candidate/cand-2',
      });

      const joinNode: ChatItem = {
        id: 'join-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        edges: { parent_0: 'out-1' },
        content: 'Generated 1 candidate branch.',
      };
      const legacyGate: ChatItem = {
        id: 'gate-legacy',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        edges: { parent_id: 'join-1' },
        content: 'Awaiting manual review of candidate branches...',
      };
      const legacySummaries = resolveGateCandidateSummaries(legacyGate, [
        verifiedOutcome,
        finalAccepted,
        joinNode,
        legacyGate,
      ]);
      expect(legacySummaries).toHaveLength(1);
      expect(legacySummaries[0].candidateId).toBe('cand-1');
    });
  });

  describe('isNodeActionRequired', () => {
    it('matches gate_kind metadata, candidate_ids intersection, candidate_resolution nodes, and scaffold prompts', () => {
      const strategySys: ChatItem = {
        id: 's-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        metadata: { gate_kind: 'strategy', candidate_ids: 'cand-1,cand-2' },
        content: 'Strategy gate',
      };
      const matchingReviewGate: ChatItem = {
        id: 's-rev-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        metadata: { gate_kind: 'candidate_review', candidate_ids: 'cand-1' },
        content: 'Awaiting manual review of candidate branches...',
      };
      const unrelatedOldReviewGate: ChatItem = {
        id: 's-rev-old',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        metadata: { gate_kind: 'candidate_review', candidate_ids: 'cand-old-99' },
        content: 'Awaiting manual review of candidate branches...',
      };
      const candNode: ChatItem = {
        id: 'c-1',
        type: 'candidate_resolution',
        timestamp: ts(),
        tombstoned: false,
        content: 'Candidate verified',
        candidateId: 'cand-1',
        accepted: false,
        reason: '',
      };
      const userPrompt: ChatItem = {
        id: 'p-1',
        type: 'prompt',
        timestamp: ts(),
        tombstoned: false,
        content: 'Write a Go server',
      };

      expect(
        isNodeActionRequired(strategySys, {
          pendingStrategy: true,
          pendingReview: null,
          pendingScaffold: null,
        })
      ).toBe(true);

      const pendingReview = {
        branch: 'candidate/cand-1',
        prompt: 'Review',
        candidates: [
          {
            candidateId: 'cand-1',
            branchRef: 'candidate/cand-1',
            agentId: 'agent-1',
            passed: true,
            isSynthesis: false,
            verificationTrace: '',
            files: [],
          },
        ],
      };

      expect(
        isNodeActionRequired(matchingReviewGate, {
          pendingStrategy: false,
          pendingReview,
          pendingScaffold: null,
        })
      ).toBe(true);

      expect(
        isNodeActionRequired(unrelatedOldReviewGate, {
          pendingStrategy: false,
          pendingReview,
          pendingScaffold: null,
        })
      ).toBe(false);

      expect(
        isNodeActionRequired(candNode, {
          pendingStrategy: false,
          pendingReview,
          pendingScaffold: null,
        })
      ).toBe(true);

      expect(
        isNodeActionRequired(userPrompt, {
          pendingStrategy: false,
          pendingReview: null,
          pendingScaffold: {
            targetThinkState: 'golang',
            reasoning: 'Need Go tools',
            runtime: 'container',
          },
        })
      ).toBe(true);
    });
  });
});