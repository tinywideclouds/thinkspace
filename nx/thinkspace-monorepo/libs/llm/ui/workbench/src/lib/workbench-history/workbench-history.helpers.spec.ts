import { describe, it, expect } from 'vitest';
import {
  buildWorkbenchHistoryEntries,
  buildWorkbenchOpenEntries,
  extractBranchLabelFromCandidateId,
  extractFlowIdFromCandidateId,
  formatCandidateTimestampLabel,
} from './workbench-history.helpers';
import { WorkbenchProposalMetadata } from './workbench-history.models';

describe('workbench-history.helpers', () => {
  const flowUuid = '0193a2b4-1234-7000-8000-abcdef123456';
  const flowId = `flow-${flowUuid}`;

  it('extracts flowId, branch label, and formatted timestamp or short SHA fallback', () => {
    const candId = `chat-1-${flowId}-agent-1`;
    expect(extractFlowIdFromCandidateId(candId)).toBe(flowId);
    expect(extractBranchLabelFromCandidateId(candId)).toBe('agent-1');
    expect(formatCandidateTimestampLabel('non-uuid-cand', 'abcdef123456')).toBe('abcdef1');
    expect(formatCandidateTimestampLabel('non-uuid-cand')).toBe('Recent');
  });

  it('groups accepted and rejected proposals by flowId and nests rejected alternatives only when includeRejected is true', () => {
    const winnerCand = `chat-1-${flowId}-synthesis`;
    const loserCand = `chat-1-${flowId}-agent-1`;
    const rejectedOnlyCand = 'chat-1-standalone-rejected';

    const proposalMetadata = new Map<string, WorkbenchProposalMetadata>([
      [
        flowId,
        {
          title: 'Compile Hurrian Hymn No. 6 Edition',
          explanation: 'Synthesized 2 candidate drafts.',
          flowId,
        },
      ],
    ]);

    const proposals = [
      {
        candidateId: winnerCand,
        status: 'accepted',
        commitSha: '1111111222',
        message: 'Merged winner',
      },
      {
        candidateId: loserCand,
        status: 'rejected',
        commitSha: '3333333444',
        message: 'Superseded by synthesis',
      },
      {
        candidateId: rejectedOnlyCand,
        status: 'rejected',
        commitSha: '5555555666',
        message: 'User cancelled',
      },
      {
        candidateId: 'chat-1-inflight',
        status: 'in_flight',
        commitSha: '',
        message: '',
      },
    ];

    const acceptedOnly = buildWorkbenchHistoryEntries({
      proposals,
      proposalMetadata,
      includeRejected: false,
    });
    expect(acceptedOnly).toHaveLength(1);
    expect(acceptedOnly[0].title).toBe('Compile Hurrian Hymn No. 6 Edition');
    expect(acceptedOnly[0].alternatives).toEqual([]);

    const withRejected = buildWorkbenchHistoryEntries({
      proposals,
      proposalMetadata,
      includeRejected: true,
    });
    expect(withRejected).toHaveLength(2);
    expect(withRejected[0].alternatives).toHaveLength(1);
    expect(withRejected[0].alternatives[0].label).toBe('agent-1');
    expect(withRejected[1].candidateId).toBe(rejectedOnlyCand);
    expect(withRejected[1].status).toBe('rejected');
  });

  it('marks active candidates as Awaiting Review when matching reviewableCandidateIds and Orphaned otherwise', () => {
    const entries = buildWorkbenchOpenEntries({
      activeCandidates: ['candidate/cand-live', 'cand-orphan'],
      proposalMetadata: null,
      reviewableCandidateIds: ['candidate/cand-live'],
    });

    expect(entries).toHaveLength(2);
    expect(entries[0].hasActiveReviewGate).toBe(true);
    expect(entries[1].hasActiveReviewGate).toBe(false);
    expect(entries[1].explanation).toContain('Orphaned branch');
  });
});