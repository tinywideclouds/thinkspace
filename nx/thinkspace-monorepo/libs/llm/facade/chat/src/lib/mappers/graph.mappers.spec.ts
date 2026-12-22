import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  BranchForkKind as ProtoBranchForkKind,
  BranchJoinMode as ProtoBranchJoinMode,
  CandidateResolutionStatus as ProtoCandidateResolutionStatus,
  CandidateVerificationStatus as ProtoCandidateVerificationStatus,
  FanInMode as ProtoFanInMode,
  FileChangeStatus as ProtoFileChangeStatus,
  FlowStatus,
  GraphEventSchema,
  MessageType,
  SyncHistorySchema,
  SyncSubGraphSchema,
  WorkPackageStatus as ProtoWorkPackageStatus,
} from '@org/llm-core-protos';
import {
  mapEpicPlanFromProto,
  mapEpicPlanToProto,
  mapGraphEvent,
  mapSyncHistory,
  mapSyncSubGraph,
} from './graph.mappers';

describe('graph.mappers', () => {
  it('maps message, candidateResolution (verified & verify_skipped), branchFork, branchJoin, and flowExecution events', () => {
    const promptEv = mapGraphEvent(
      create(GraphEventSchema, {
        id: 'ev-1',
        timestamp: '',
        payload: { case: 'message', value: { type: MessageType.PROMPT, text: 'Hi' } },
      })
    );
    expect(promptEv?.type).toBe('prompt');

    const resolutionEv = mapGraphEvent(
      create(GraphEventSchema, {
        id: 'ev-2',
        timestamp: '2026-10-23T12:00:00Z',
        payload: {
          case: 'candidateResolution',
          value: {
            candidateId: 'cand-1',
            accepted: false,
            passed: true,
            verificationStatus: ProtoCandidateVerificationStatus.VERIFIED,
            resolutionStatus: ProtoCandidateResolutionStatus.PENDING,
            files: [
              {
                path: 'src/a.go',
                status: ProtoFileChangeStatus.ADDED,
                additions: 10,
                deletions: 0,
              },
            ],
          },
        },
      })
    );
    expect(resolutionEv?.type).toBe('candidate_resolution');
    expect(resolutionEv?.content).toBe('Candidate verified (1 file changed)');

    const skippedEv = mapGraphEvent(
      create(GraphEventSchema, {
        id: 'ev-2b',
        timestamp: '2026-10-23T12:00:10Z',
        payload: {
          case: 'candidateResolution',
          value: {
            candidateId: 'cand-draft',
            accepted: false,
            passed: true,
            verificationStatus: ProtoCandidateVerificationStatus.SKIPPED,
            resolutionStatus: ProtoCandidateResolutionStatus.PENDING,
            files: [
              {
                path: 'src/draft.ts',
                status: ProtoFileChangeStatus.ADDED,
                additions: 12,
                deletions: 0,
              },
            ],
          },
        },
      })
    );
    expect(skippedEv?.type).toBe('candidate_resolution');
    if (skippedEv?.type === 'candidate_resolution') {
      expect(skippedEv.verificationStatus).toBe('verify_skipped');
      expect(skippedEv.content).toBe('Candidate draft (1 file changed · verification skipped)');
    }

    const branchForkEv = mapGraphEvent(
      create(GraphEventSchema, {
        id: 'ev-fork',
        timestamp: '2026-10-23T12:00:30Z',
        payload: {
          case: 'branchFork',
          value: {
            forkedBranch: 'main-01a2370e',
            parentBranch: 'main',
            forkPoint: 'ev-1',
            kind: ProtoBranchForkKind.MAIN,
            label: 'Forked conversation track main-01a2370e',
          },
        },
      })
    );
    expect(branchForkEv).toMatchObject({
      type: 'branch_fork',
      forkedBranch: 'main-01a2370e',
      parentBranch: 'main',
      forkPoint: 'ev-1',
      kind: 'main',
      label: 'Forked conversation track main-01a2370e',
    });

    const branchJoinEv = mapGraphEvent(
      create(GraphEventSchema, {
        id: 'ev-3',
        timestamp: '2026-10-23T12:01:00Z',
        payload: {
          case: 'branchJoin',
          value: {
            joinedBranch: 'aside-0195',
            forkPoint: 'ev-1',
            tipNodeId: 'aside-tip',
            mode: ProtoBranchJoinMode.ASIDE_DIGEST,
            digestId: 'd-aside',
            summary: 'Distilled aside note',
          },
        },
      })
    );
    expect(branchJoinEv).toMatchObject({
      type: 'branch_join',
      joinedBranch: 'aside-0195',
      mode: 'aside_digest',
      digestId: 'd-aside',
      content: 'Distilled aside note',
    });

    const flowMapped = mapGraphEvent(
      create(GraphEventSchema, {
        id: 'ev-4',
        timestamp: '2026-10-23T12:02:00Z',
        payload: {
          case: 'flowExecution',
          value: {
            flowId: 'epic-123',
            taskId: 'task-1',
            task: 'Refactor API',
            status: FlowStatus.RUNNING,
            summary: 'In progress',
            epicPlan: {
              goal: 'Refactor API',
              invariants: 'Pure',
              defaultFanInMode: ProtoFanInMode.TIMELINE_REVIEW,
              phaseFanInModes: { 1: ProtoFanInMode.BRIEF_RECEIPT },
              packages: [
                {
                  id: 'wp-1',
                  title: 'Core',
                  instruction: 'Define interfaces',
                  targetFiles: ['src/contracts.go'],
                  agentCount: 2,
                  requireGate: true,
                  status: ProtoWorkPackageStatus.COMPLETED,
                },
              ],
            },
          },
        },
      })
    );
    expect(flowMapped?.type).toBe('flow_execution');
    if (flowMapped?.type === 'flow_execution') {
      expect(mapEpicPlanFromProto(mapEpicPlanToProto(flowMapped.epicPlan))).toEqual(
        flowMapped.epicPlan
      );
    }
  });

  it('maps SyncHistory (defaulting empty projectionId to main) and SyncSubGraph payloads', () => {
    const msgProto = create(GraphEventSchema, {
      id: 'ev-10',
      timestamp: '2026-10-23T12:00:00Z',
      payload: { case: 'message', value: { type: MessageType.MODEL, text: 'Hello' } },
    });

    const hist = mapSyncHistory(
      create(SyncHistorySchema, {
        spaceId: 'golang',
        chatId: 'chat-1',
        projectionId: '',
        nextCursor: 'cur-1',
        hasMore: true,
        recentEvents: [msgProto],
        focus: { primaryFocus: ['golang'] },
      })
    );
    expect(hist.coordinate).toEqual({
      spaceId: 'golang',
      chatId: 'chat-1',
      projectionId: 'main',
    });
    expect(hist.recentEvents).toHaveLength(1);
    expect(hist.focus.primaryFocus).toEqual(['golang']);

    const sub = mapSyncSubGraph(
      create(SyncSubGraphSchema, {
        spaceId: 'golang',
        chatId: 'chat-1',
        projectionId: 'aside-0195',
        events: [msgProto],
      })
    );
    expect(sub.coordinate.projectionId).toBe('aside-0195');
    expect(sub.events).toHaveLength(1);
  });
});