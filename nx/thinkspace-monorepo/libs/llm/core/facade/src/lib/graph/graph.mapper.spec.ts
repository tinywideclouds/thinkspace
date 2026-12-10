import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  FlowStatus,
  GraphEventSchema,
  MessageType,
  SyncHistorySchema,
  SyncSubGraphSchema,
} from '@org/llm-core-protos';
import {
  buildForkChatEvent,
  buildInlineEditEvent,
  buildLoadHistoryEvent,
  buildLoadSubGraphEvent,
  buildSwitchBranchEvent,
  mapEpicPlanFromProto,
  mapEpicPlanToProto,
  mapGraphEvent,
  mapSyncHistory,
  mapSyncSubGraph,
} from './graph.mapper';
import { deriveDigestHeading } from './graph.models';

describe('graph.mapper', () => {
  it('maps message, fileDelta, candidateResolution, flowExecution, and branchJoin GraphEvents and tolerates empty timestamps', () => {
    const promptProto = create(GraphEventSchema, {
      id: 'ev-1',
      timestamp: '',
      tags: ['arch'],
      payload: {
        case: 'message',
        value: { type: MessageType.MODEL, text: 'Model reply' },
      },
    });
    const promptMapped = mapGraphEvent(promptProto);
    expect(promptMapped?.type).toBe('model');
    expect(promptMapped?.timestamp.toString()).toBe('2026-10-23T12:00:00Z');
    if (promptMapped?.type === 'model') {
      expect(promptMapped.content).toBe('Model reply');
      expect(promptMapped.tags).toEqual(['arch']);
    }

    const deltaProto = create(GraphEventSchema, {
      id: 'ev-2',
      timestamp: '2026-10-23T12:00:00Z',
      payload: {
        case: 'fileDelta',
        value: {
          summary: 'Updated handler',
          path: 'src/handler.go',
          previewSnippet: '+func Handle() {}',
          fileRef: 'ref-1',
          parentId: 'ev-1',
        },
      },
    });
    const deltaMapped = mapGraphEvent(deltaProto);
    expect(deltaMapped?.type).toBe('file_delta');
    if (deltaMapped?.type === 'file_delta') {
      expect(deltaMapped.path).toBe('src/handler.go');
      expect(deltaMapped.parentId).toBe('ev-1');
    }

    const resolutionProto = create(GraphEventSchema, {
      id: 'ev-3',
      timestamp: '2026-10-23T12:00:00Z',
      payload: {
        case: 'candidateResolution',
        value: {
          candidateId: 'cand-1',
          passed: true,
          verificationStatus: 'verified',
          resolutionStatus: 'pending',
          baseRef: 'main',
          targetRef: 'candidate/cand-1',
          files: [{ path: 'src/handler.go', status: 'modified', additions: 5, deletions: 1 }],
        },
      },
    });
    const resMapped = mapGraphEvent(resolutionProto);
    expect(resMapped?.type).toBe('candidate_resolution');
    if (resMapped?.type === 'candidate_resolution') {
      expect(resMapped.content).toBe('Candidate verified (1 file changed)');
      expect(resMapped.files).toHaveLength(1);
    }

    const flowProto = create(GraphEventSchema, {
      id: 'ev-4',
      timestamp: '2026-10-23T12:00:00Z',
      payload: {
        case: 'flowExecution',
        value: {
          flowId: 'epic-123',
          taskId: 'task-1',
          task: 'Refactor API',
          status: FlowStatus.RUNNING,
          summary: 'In progress',
          agents: [
            {
              agentId: 'agent-1',
              candidateId: 'cand-1',
              passed: true,
              files: [{ path: 'src/server.go', status: 'modified', additions: 4, deletions: 2 }],
            },
          ],
          epicPlan: {
            goal: 'Refactor API in waves',
            invariants: 'Keep handlers pure',
            defaultFanInMode: 'timeline_review',
            phaseFanInModes: { 1: 'brief_receipt' },
            packages: [
              {
                id: 'wp-1',
                title: 'Core contracts',
                instruction: 'Define interfaces',
                targetFiles: ['src/contracts.go'],
                agentCount: 2,
                requireGate: true,
                status: 'completed',
                subFlowId: 'flow-sub-wp-1',
                fanInMode: 'graph_only',
              },
            ],
          },
        },
      },
    });
    const flowMapped = mapGraphEvent(flowProto);
    expect(flowMapped?.type).toBe('flow_execution');
    if (flowMapped?.type === 'flow_execution') {
      expect(flowMapped.status).toBe('RUNNING');
      expect(flowMapped.agents[0].files[0].path).toBe('src/server.go');
      expect(flowMapped.epicPlan?.goal).toBe('Refactor API in waves');
      expect(flowMapped.epicPlan?.defaultFanInMode).toBe('timeline_review');
      expect(flowMapped.epicPlan?.phaseFanInModes).toEqual({ 1: 'brief_receipt' });
      expect(flowMapped.epicPlan?.packages[0].subFlowId).toBe('flow-sub-wp-1');
      expect(flowMapped.epicPlan?.packages[0].fanInMode).toBe('graph_only');

      const roundTripped = mapEpicPlanFromProto(mapEpicPlanToProto(flowMapped.epicPlan));
      expect(roundTripped).toEqual(flowMapped.epicPlan);
    }

    const joinProto = create(GraphEventSchema, {
      id: 'ev-5',
      timestamp: '2026-10-23T12:00:00Z',
      edges: { parent_0: 'ev-4', parent_1: 'aside-tip' },
      payload: {
        case: 'branchJoin',
        value: {
          joinedBranch: 'aside-0195',
          forkPoint: 'ev-1',
          tipNodeId: 'aside-tip',
          mode: 'main_digest',
          digestId: 'd-99',
          compactedNodeIds: ['ev-4'],
          summary: 'Primary deep output distilled into digest · Aside thread spliced',
        },
      },
    });
    const joinMapped = mapGraphEvent(joinProto);
    expect(joinMapped?.type).toBe('branch_join');
    if (joinMapped?.type === 'branch_join') {
      expect(joinMapped.joinedBranch).toBe('aside-0195');
      expect(joinMapped.forkPoint).toBe('ev-1');
      expect(joinMapped.tipNodeId).toBe('aside-tip');
      expect(joinMapped.mode).toBe('main_digest');
      expect(joinMapped.digestId).toBe('d-99');
      expect(joinMapped.compactedNodeIds).toEqual(['ev-4']);
    }
  });

  it('returns null when GraphEvent has no payload', () => {
    expect(mapGraphEvent(create(GraphEventSchema, { id: 'empty' }))).toBeNull();
  });

  it('maps SyncHistory (including digest title) and SyncSubGraph envelopes with projection coordinates', () => {
    const syncHistory = create(SyncHistorySchema, {
      spaceId: 'golang',
      chatId: 'chat-1',
      projectionId: 'main',
      nextCursor: 'cur-2',
      hasMore: true,
      digests: {
        'd-1': {
          id: 'd-1',
          title: 'Core Architecture',
          summary: 'Core invariant',
          isSticky: true,
          tags: ['api'],
          summarizedEvents: ['ev-0'],
        },
      },
      focus: { primaryFocus: ['api'], relatedContext: [], dormantLenses: [] },
      recentEvents: [
        create(GraphEventSchema, {
          id: 'ev-1',
          timestamp: '2026-10-23T12:00:00Z',
          payload: { case: 'message', value: { type: MessageType.PROMPT, text: 'Hi' } },
        }),
      ],
    });

    const mappedHist = mapSyncHistory(syncHistory);
    expect(mappedHist.coordinate).toEqual({
      spaceId: 'golang',
      chatId: 'chat-1',
      projectionId: 'main',
    });
    expect(mappedHist.recentEvents).toHaveLength(1);
    expect(mappedHist.digests['d-1'].isSticky).toBe(true);
    expect(mappedHist.digests['d-1'].title).toBe('Core Architecture');
    expect(mappedHist.hasMore).toBe(true);

    const syncSub = create(SyncSubGraphSchema, {
      spaceId: 'golang',
      chatId: 'chat-1',
      projectionId: 'flow-9',
      events: [],
    });
    expect(mapSyncSubGraph(syncSub)).toEqual({
      events: [],
      coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'flow-9' },
    });
  });

  it('derives clean TOC headings from explicit title or legacy digest summaries', () => {
    expect(
      deriveDigestHeading({
        title: 'Hittite Decipherment',
        summary: 'Discussed Bedrich Hrozny',
        tags: ['hittites'],
      })
    ).toBe('Hittite Decipherment');

    expect(
      deriveDigestHeading({
        summary:
          "Discussed Bedřich Hrozný's 1915 decipherment of Hittite using Indo-European cognates.",
        tags: ['hittites', 'linguistics'],
      })
    ).toBe("Bedřich Hrozný's 1915 decipherment of Hittite using…");
  });

  it('builds graph navigation outbound WSEvents including digestLimit on loadHistory', () => {
    const loadHist = buildLoadHistoryEvent('s1', 'c1', 'cur', 20, 10);
    expect(loadHist.payload.case).toBe('loadHistory');
    if (loadHist.payload.case === 'loadHistory') {
      expect(loadHist.payload.value.limit).toBe(20);
      expect(loadHist.payload.value.digestLimit).toBe(10);
    }
    expect(buildLoadSubGraphEvent('s1', 'c1', 'flow-1').payload.case).toBe('loadSubGraph');
    expect(buildForkChatEvent('s1', 'c1', 'ev-1').payload.case).toBe('forkChat');
    expect(buildInlineEditEvent('s1', 'c1', 'ev-1', 'new').payload.case).toBe('inlineEdit');
    expect(buildSwitchBranchEvent('s1', 'c1', 'branch-2').payload.case).toBe('switchBranch');
  });
});