import { describe, it, expect } from 'vitest';
import { ChatItem, ContextStage, PreviewContext } from './models';
import {
  buildPlannedFlowStageNodes,
  extractNodeFileChanges,
  extractWorkPackageFileChanges,
} from './projections';

describe('llm-domain-chat projections', () => {
  it('extracts candidate file changes for gate system nodes via metadata and parent join edges', () => {
    const candOutcome: ChatItem = {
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
    const joinNode: ChatItem = {
      id: 'join-1',
      type: 'system',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      edges: { parent_0: 'out-1' },
      content: '1 candidate ready',
    };
    const metaGate: ChatItem = {
      id: 'gate-meta',
      type: 'system',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      metadata: {
        gate_kind: 'candidate_review',
        candidate_ids: 'candidate/cand-shuruppak-1',
      },
      edges: { parent_id: 'join-1' },
      content: 'Awaiting manual review of candidate branches...',
    };

    const changes = extractNodeFileChanges(metaGate, [candOutcome, joinNode, metaGate]);
    expect(changes).toHaveLength(1);
    expect(changes[0].path).toBe('docs/part-1.md');
    expect(changes[0].resolutionStatus).toBe('accepted');
  });

  it('scopes work package file changes and builds direct/collaborative/competitive planned stages', () => {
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

    const competitiveNodes = buildPlannedFlowStageNodes(basePreview, {
      fanInPreset: 'refine',
      autoAccept: true,
      challengePreset: 'auto',
      challengeRetention: 'ephemeral',
      retainedFilePaths: ['src/a.go'],
      branchInstructions: { 'agent-1': 'Approach A', 'agent-2': 'Approach B' },
    });
    expect(competitiveNodes.map((n) => n.kind)).toEqual([
      'branch',
      'branch',
      'fan_in',
      'synthesis',
      'adversarial_audit',
      'merge',
    ]);
  });
});