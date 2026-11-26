import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import {
  WSEventSchema,
  DelegationStrategy as ProtoDelegationStrategy,
  MessageType,
  FlowStatus,
  ContextStage as ProtoContextStage,
} from '@org/llm-core-protos';
import { LlmFacade } from './facade';
import { ContextStage, DelegationStrategy } from './domain-models';

describe('LlmFacade', () => {
  describe('toDomain (Inbound)', () => {
    it('should map a chat stream event correctly', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'chatStream',
          value: { nodeId: 'node-1', text: 'Hello from model' },
        },
      });
      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'chat_stream',
        nodeId: 'node-1',
        text: 'Hello from model',
      });
    });

    it('should map a streamed graph event (File Delta) correctly using the strict payload', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'main',
            event: {
              id: 'event-1',
              timestamp: '2026-10-23T12:00:00Z',
              edges: { amended_by: 'event-2' },
              tags: ['ui'],
              metadata: { custom_info: 'test' },
              payload: {
                case: 'fileDelta',
                value: {
                  summary: 'test content',
                  path: 'src/main.ts',
                  previewSnippet: 'patch_data',
                  fileRef: 'ref-123',
                  parentId: 'model-1',
                },
              },
            },
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'streamed_graph_event',
        coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'main' },
        event: {
          id: 'event-1',
          type: 'file_delta',
          timestamp: expect.anything(),
          tags: ['ui'],
          content: 'test content',
          path: 'src/main.ts',
          previewSnippet: 'patch_data',
          fileRef: 'ref-123',
          parentId: 'model-1',
          tombstoned: false,
          metadata: { custom_info: 'test' },
          edges: { amended_by: 'event-2' },
        },
      });
    });

    it('should map a streamed graph event (Candidate Proposal) correctly', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'flow-1',
            event: {
              id: 'prop-1',
              timestamp: '2026-10-23T12:00:00Z',
              payload: {
                case: 'candidateProposal',
                value: {
                  candidateId: 'cand-prop-1',
                  description: 'Add auth middleware',
                  files: ['src/auth.go'],
                  diffSnippet: '--- a/src/auth.go\n+++ b/src/auth.go',
                },
              },
            },
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'streamed_graph_event',
        coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'flow-1' },
        event: {
          id: 'prop-1',
          type: 'candidate_proposal',
          timestamp: expect.anything(),
          tags: [],
          tombstoned: false,
          metadata: {},
          edges: {},
          content: 'Add auth middleware',
          candidateId: 'cand-prop-1',
          description: 'Add auth middleware',
          files: ['src/auth.go'],
          diffSnippet: '--- a/src/auth.go\n+++ b/src/auth.go',
        },
      });
    });

    it('should map a streamed graph event (Flow Execution) with agent pointer manifests', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'main',
            event: {
              id: 'event-3',
              timestamp: '2026-10-23T12:00:00Z',
              payload: {
                case: 'flowExecution',
                value: {
                  summary: 'Flow running',
                  flowId: 'flow-123',
                  taskId: 'task-123',
                  task: 'Build the thing',
                  status: FlowStatus.RUNNING,
                  error: '',
                  agents: [
                    {
                      agentId: 'agent-1',
                      candidateId: 'cand-123',
                      passed: true,
                      instruction: 'do work',
                      rawPayload: '',
                      verificationTrace: '',
                      stateDelta: '',
                      baseRef: 'main',
                      targetRef: 'candidate/cand-123',
                      files: [
                        {
                          path: 'src/server.go',
                          status: 'modified',
                          additions: 8,
                          deletions: 2,
                        },
                      ],
                    },
                  ],
                },
              },
            },
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'streamed_graph_event',
        coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'main' },
        event: {
          id: 'event-3',
          type: 'flow_execution',
          timestamp: expect.anything(),
          tags: [],
          content: 'Flow running',
          flowId: 'flow-123',
          taskId: 'task-123',
          task: 'Build the thing',
          status: 'RUNNING',
          error: '',
          agents: [
            {
              agentId: 'agent-1',
              candidateId: 'cand-123',
              passed: true,
              instruction: 'do work',
              rawPayload: '',
              verificationTrace: '',
              stateDelta: '',
              baseRef: 'main',
              targetRef: 'candidate/cand-123',
              files: [
                {
                  path: 'src/server.go',
                  oldPath: undefined,
                  status: 'modified',
                  additions: 8,
                  deletions: 2,
                },
              ],
            },
          ],
          tombstoned: false,
          metadata: {},
          edges: {},
        },
      });
    });

    it('should map a streamed graph event (Message) correctly', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'streamedGraphEvent',
          value: {
            spaceId: 'golang',
            chatId: 'chat-1',
            projectionId: 'main',
            event: {
              id: 'event-2',
              timestamp: '2026-10-23T12:05:00Z',
              payload: {
                case: 'message',
                value: {
                  type: MessageType.MODEL,
                  text: 'Here is the response',
                },
              },
            },
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'streamed_graph_event',
        coordinate: { spaceId: 'golang', chatId: 'chat-1', projectionId: 'main' },
        event: {
          id: 'event-2',
          type: 'model',
          timestamp: expect.anything(),
          tags: [],
          content: 'Here is the response',
          tombstoned: false,
          metadata: {},
          edges: {},
        },
      });
    });

    it('should map an available spaces event correctly', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'availableSpaces',
          value: {
            spaces: [
              { id: 'golang', name: 'Go Developer', isConfigured: true },
              { id: 'angular', name: 'Angular Expert', isConfigured: false },
            ],
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'available_spaces',
        spaces: [
          { id: 'golang', name: 'Go Developer', isConfigured: true },
          { id: 'angular', name: 'Angular Expert', isConfigured: false },
        ],
      });
    });

    it('should map a sync history event correctly and map the envelope coordinate', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'syncHistory',
          value: {
            spaceId: 'golang',
            chatId: 'chat-2',
            projectionId: 'branch-x',
            recentEvents: [
              {
                id: 'event-broken',
                timestamp: '2026-10-23T12:05:00Z',
              },
              {
                id: 'event-valid',
                timestamp: '2026-10-23T12:06:00Z',
                payload: {
                  case: 'message',
                  value: {
                    type: MessageType.PROMPT,
                    text: 'Valid prompt',
                  },
                },
              },
            ],
            digests: {},
            focus: {
              primaryFocus: ['architecture'],
              relatedContext: ['auth'],
              dormantLenses: ['database'],
            },
            nextCursor: 'cursor-123',
            hasMore: true,
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'sync_history',
        coordinate: { spaceId: 'golang', chatId: 'chat-2', projectionId: 'branch-x' },
        recentEvents: [
          {
            id: 'event-valid',
            type: 'prompt',
            timestamp: expect.anything(),
            tags: [],
            content: 'Valid prompt',
            tombstoned: false,
            metadata: {},
            edges: {},
          },
        ],
        digests: {},
        focus: {
          primaryFocus: ['architecture'],
          relatedContext: ['auth'],
          dormantLenses: ['database'],
        },
        nextCursor: 'cursor-123',
        hasMore: true,
      });
    });

    it('should map syncSubGraph candidateResolution nodes distinguishing pending verification outcomes from accepted proposals', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'syncSubGraph',
          value: {
            spaceId: 'golang',
            chatId: 'chat-3',
            projectionId: 'flow-y',
            events: [
              {
                id: 'out-pass',
                timestamp: '2026-10-23T12:07:00Z',
                edges: { parent_id: 'model-1' },
                metadata: { agent_id: 'agent-1' },
                payload: {
                  case: 'candidateResolution',
                  value: {
                    candidateId: 'cand-1',
                    accepted: false,
                    passed: true,
                    verificationStatus: 'verified',
                    resolutionStatus: 'pending',
                    baseRef: 'main',
                    targetRef: 'candidate/cand-1',
                    files: [
                      { path: 'src/auth.go', status: 'added', additions: 14, deletions: 0 },
                    ],
                  },
                },
              },
              {
                id: 'out-fail',
                timestamp: '2026-10-23T12:07:05Z',
                edges: { parent_id: 'model-2' },
                metadata: { agent_id: 'agent-2' },
                payload: {
                  case: 'candidateResolution',
                  value: {
                    candidateId: 'cand-2',
                    accepted: false,
                    passed: false,
                    verificationStatus: 'verify_failed',
                    resolutionStatus: 'pending',
                    baseRef: 'main',
                    targetRef: 'candidate/cand-2',
                    reason: 'verification failed:\n[VERIFY] go test ./...: FAILED',
                    files: [
                      { path: 'src/broken.go', status: 'modified', additions: 4, deletions: 1 },
                    ],
                  },
                },
              },
              {
                id: 'res-accepted',
                timestamp: '2026-10-23T12:08:00Z',
                payload: {
                  case: 'candidateResolution',
                  value: {
                    candidateId: 'cand-1',
                    accepted: true,
                    resolutionStatus: 'accepted',
                    baseRef: 'main',
                    targetRef: 'proposal-cand-1',
                    reason: 'Merged by user',
                  },
                },
              },
            ],
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'sync_subgraph',
        coordinate: { spaceId: 'golang', chatId: 'chat-3', projectionId: 'flow-y' },
        events: [
          {
            id: 'out-pass',
            type: 'candidate_resolution',
            timestamp: expect.anything(),
            tags: [],
            tombstoned: false,
            metadata: { agent_id: 'agent-1' },
            edges: { parent_id: 'model-1' },
            content: 'Candidate verified (1 file changed)',
            candidateId: 'cand-1',
            accepted: false,
            reason: '',
            passed: true,
            verificationStatus: 'verified',
            resolutionStatus: 'pending',
            baseRef: 'main',
            targetRef: 'candidate/cand-1',
            files: [
              {
                path: 'src/auth.go',
                oldPath: undefined,
                status: 'added',
                additions: 14,
                deletions: 0,
              },
            ],
          },
          {
            id: 'out-fail',
            type: 'candidate_resolution',
            timestamp: expect.anything(),
            tags: [],
            tombstoned: false,
            metadata: { agent_id: 'agent-2' },
            edges: { parent_id: 'model-2' },
            content: 'Candidate verification failed (1 file changed): [VERIFY] go test ./...: FAILED',
            candidateId: 'cand-2',
            accepted: false,
            reason: 'verification failed:\n[VERIFY] go test ./...: FAILED',
            passed: false,
            verificationStatus: 'verify_failed',
            resolutionStatus: 'pending',
            baseRef: 'main',
            targetRef: 'candidate/cand-2',
            files: [
              {
                path: 'src/broken.go',
                oldPath: undefined,
                status: 'modified',
                additions: 4,
                deletions: 1,
              },
            ],
          },
          {
            id: 'res-accepted',
            type: 'candidate_resolution',
            timestamp: expect.anything(),
            tags: [],
            tombstoned: false,
            metadata: {},
            edges: {},
            content: 'Proposal ACCEPTED: Merged by user',
            candidateId: 'cand-1',
            accepted: true,
            reason: 'Merged by user',
            passed: false,
            verificationStatus: '',
            resolutionStatus: 'accepted',
            baseRef: 'main',
            targetRef: 'proposal-cand-1',
            files: [],
          },
        ],
      });
    });

    it('should map a preview context event correctly including previewId, longTermMemory, and typed ContextStage', () => {
      const managerEvent = create(WSEventSchema, {
        payload: {
          case: 'previewContext',
          value: {
            spaceId: 'golang',
            chatId: 'chat-1',
            previewId: 'prev-123',
            stage: ProtoContextStage.MANAGER,
            managerSystemPrompt: 'Test rules',
            longTermMemory: ['Active memory'],
            fileContexts: [{ path: 'src/main.go', level: 'structural', tokenCount: 100 }],
            focus: {
              primaryFocus: ['golang'],
              relatedContext: [],
              dormantLenses: [],
            },
          },
        },
      });

      expect(LlmFacade.toDomain(managerEvent)).toEqual({
        type: 'preview_context',
        context: {
          spaceId: 'golang',
          chatId: 'chat-1',
          previewId: 'prev-123',
          stage: ContextStage.MANAGER,
          managerSystemPrompt: 'Test rules',
          longTermMemory: ['Active memory'],
          recentHistory: [],
          fileContexts: [{ path: 'src/main.go', level: 'structural', tokenCount: 100 }],
          focus: {
            primaryFocus: ['golang'],
            relatedContext: [],
            dormantLenses: [],
          },
        },
      });

      const workerEvent = create(WSEventSchema, {
        payload: {
          case: 'previewContext',
          value: {
            spaceId: 'golang',
            chatId: 'chat-1',
            previewId: 'prev-456',
            stage: ProtoContextStage.WORKER,
            managerSystemPrompt: 'Worker rules',
            longTermMemory: ['Context digest'],
            recentHistory: ['[agent-1] Implement handler'],
            fileContexts: [{ path: 'src/handler.go', level: 'injected', tokenCount: 250 }],
          },
        },
      });

      const mappedWorker = LlmFacade.toDomain(workerEvent);
      expect(mappedWorker?.type).toBe('preview_context');
      if (mappedWorker?.type === 'preview_context') {
        expect(mappedWorker.context.stage).toBe(ContextStage.WORKER);
        expect(mappedWorker.context.longTermMemory).toEqual(['Context digest']);
      }
    });

    it('should map a request transition event correctly', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'requestTransition',
          value: {
            targetThinkState: 'golang',
            reasoning: 'Need to compile things',
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'request_transition',
        targetThinkState: 'golang',
        reasoning: 'Need to compile things',
      });
    });

    it('should map a telemetry event correctly using the strict oneof payload', () => {
      const protocolBufferEvent = create(WSEventSchema, {
        payload: {
          case: 'telemetryEvent',
          value: {
            channel: 'agent-1',
            event: {
              id: 'uuid-123',
              type: 'flow_status',
              timestamp: '2026-09-02T15:00:00Z',
              message: 'Compiling Go AST...',
              summary: 'Testing AST',
              payload: {
                case: 'agentPayload',
                value: {
                  flowId: 'flow-1',
                  agentId: 'agent-1',
                  agentIndex: 1,
                  instruction: 'Build server',
                  attempt: 2,
                  trace: '',
                  candidateId: '',
                  passed: true,
                },
              },
            },
          },
        },
      });

      const domainEvent = LlmFacade.toDomain(protocolBufferEvent);
      expect(domainEvent).toEqual({
        type: 'telemetry_event',
        channel: 'agent-1',
        id: 'uuid-123',
        eventType: 'flow_status',
        timestamp: expect.anything(),
        message: 'Compiling Go AST...',
        summary: 'Testing AST',
        payload: {
          type: 'agent',
          flowId: 'flow-1',
          agentId: 'agent-1',
          agentIndex: 1,
          instruction: 'Build server',
          attempt: 2,
          trace: '',
          candidateId: '',
          passed: true,
        },
      });
    });

    it('should return null for undefined payload or case', () => {
      const emptyProtocolBufferEvent = create(WSEventSchema);
      expect(LlmFacade.toDomain(emptyProtocolBufferEvent)).toBeNull();
    });
  });

  describe('Outbound Builders', () => {
    it('should create a valid SubmitPrompt WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createSubmitPrompt('Write a test', 'golang', 'test-chat');

      expect(protocolBufferEvent.payload.case).toBe('submitPrompt');
      if (protocolBufferEvent.payload.case === 'submitPrompt') {
        expect(protocolBufferEvent.payload.value.text).toBe('Write a test');
        expect(protocolBufferEvent.payload.value.spaceId).toBe('golang');
        expect(protocolBufferEvent.payload.value.chatId).toBe('test-chat');
      }
    });

    it('should create a valid LoadHistory WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createLoadHistory('golang', 'chat-1', 'cursor-123', 20);

      expect(protocolBufferEvent.payload.case).toBe('loadHistory');
      if (protocolBufferEvent.payload.case === 'loadHistory') {
        expect(protocolBufferEvent.payload.value.spaceId).toBe('golang');
        expect(protocolBufferEvent.payload.value.chatId).toBe('chat-1');
        expect(protocolBufferEvent.payload.value.cursor).toBe('cursor-123');
        expect(protocolBufferEvent.payload.value.limit).toBe(20);
      }
    });

    it('should create a valid ApproveContext WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createApproveContext(true, ['src/main.go'], [0, 2]);

      expect(protocolBufferEvent.payload.case).toBe('approveContext');
      if (protocolBufferEvent.payload.case === 'approveContext') {
        expect(protocolBufferEvent.payload.value.approved).toBe(true);
        expect(protocolBufferEvent.payload.value.retainedFilePaths).toEqual(['src/main.go']);
        expect(protocolBufferEvent.payload.value.retainedHistoryIndices).toEqual([0, 2]);
      }
    });

    it('should create a valid SelectStrategy WSEvent with autoAccept', () => {
      const protocolBufferEvent = LlmFacade.createSelectStrategy(DelegationStrategy.REFINE, true);

      expect(protocolBufferEvent.payload.case).toBe('selectStrategy');
      if (protocolBufferEvent.payload.case === 'selectStrategy') {
        expect(protocolBufferEvent.payload.value.strategyId).toBe(ProtoDelegationStrategy.REFINE);
        expect(protocolBufferEvent.payload.value.autoAccept).toBe(true);
      }
    });

    it('should create a valid ReviewDecision WSEvent with reason', () => {
      const protocolBufferEvent = LlmFacade.createReviewDecision('candidate/123', true, 'looks clean');

      expect(protocolBufferEvent.payload.case).toBe('reviewDecision');
      if (protocolBufferEvent.payload.case === 'reviewDecision') {
        expect(protocolBufferEvent.payload.value.branch).toBe('candidate/123');
        expect(protocolBufferEvent.payload.value.accepted).toBe(true);
        expect(protocolBufferEvent.payload.value.reason).toBe('looks clean');
      }
    });

    it('should create a valid LoadSubGraph WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createLoadSubGraph('golang', 'chat-1', 'flow-123');

      expect(protocolBufferEvent.payload.case).toBe('loadSubGraph');
      if (protocolBufferEvent.payload.case === 'loadSubGraph') {
        expect(protocolBufferEvent.payload.value.spaceId).toBe('golang');
        expect(protocolBufferEvent.payload.value.chatId).toBe('chat-1');
        expect(protocolBufferEvent.payload.value.graphId).toBe('flow-123');
      }
    });

    it('should create a valid TransitionDecision WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createTransitionDecision(false);

      expect(protocolBufferEvent.payload.case).toBe('transitionDecision');
      if (protocolBufferEvent.payload.case === 'transitionDecision') {
        expect(protocolBufferEvent.payload.value.approved).toBe(false);
      }
    });

    it('should create a valid ForkChat WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createForkChat('golang', 'chat-1', 'event-456');

      expect(protocolBufferEvent.payload.case).toBe('forkChat');
      if (protocolBufferEvent.payload.case === 'forkChat') {
        expect(protocolBufferEvent.payload.value.spaceId).toBe('golang');
        expect(protocolBufferEvent.payload.value.chatId).toBe('chat-1');
        expect(protocolBufferEvent.payload.value.targetEventId).toBe('event-456');
      }
    });

    it('should create a valid InlineEdit WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createInlineEdit('golang', 'chat-1', 'event-456', 'New text');

      expect(protocolBufferEvent.payload.case).toBe('inlineEdit');
      if (protocolBufferEvent.payload.case === 'inlineEdit') {
        expect(protocolBufferEvent.payload.value.spaceId).toBe('golang');
        expect(protocolBufferEvent.payload.value.chatId).toBe('chat-1');
        expect(protocolBufferEvent.payload.value.targetEventId).toBe('event-456');
        expect(protocolBufferEvent.payload.value.newText).toBe('New text');
      }
    });

    it('should create a valid SwitchBranch WSEvent', () => {
      const protocolBufferEvent = LlmFacade.createSwitchBranch('golang', 'chat-1', 'feature-branch');

      expect(protocolBufferEvent.payload.case).toBe('switchBranch');
      if (protocolBufferEvent.payload.case === 'switchBranch') {
        expect(protocolBufferEvent.payload.value.spaceId).toBe('golang');
        expect(protocolBufferEvent.payload.value.chatId).toBe('chat-1');
        expect(protocolBufferEvent.payload.value.targetBranch).toBe('feature-branch');
      }
    });
  });
});