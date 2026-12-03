import { describe, it, expect } from 'vitest';
import { ChatItem } from '@org/llm-state-chat';
import {
  isNodeActionRequired,
  resolveLinkedFailureTrace,
  tryParseWorkerModelJson,
} from './node-inspector.models';

describe('node-inspector.models', () => {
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

  describe('isNodeActionRequired', () => {
    it('flags strategy gate, manual review gate, matching candidate nodes, and scaffold prompts', () => {
      const strategySys: ChatItem = {
        id: 's-1',
        type: 'system',
        timestamp: ts(),
        tombstoned: false,
        content: 'Awaiting delegation strategy selection...',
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

      expect(
        isNodeActionRequired(candNode, {
          pendingStrategy: false,
          pendingReview: {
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
          },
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