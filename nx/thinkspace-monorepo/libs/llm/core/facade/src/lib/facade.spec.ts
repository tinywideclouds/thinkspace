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

    it('should map requestReview with a full candidate roster and support single-branch fallback', () => {
      const rosterEvent = create(WSEventSchema, {
        payload: {
          case: 'requestReview',
          value: {
            branch: 'candidate/cand-synth',
            prompt: 'Synthesis failed verification. Select a branch or reject all.',
            candidates: [
              {
                candidateId: 'cand-synth',
                branchRef: 'candidate/cand-synth',
                agentId: 'synthesis',
                passed: false,
                isSynthesis: true,
                verificationTrace: 'go test failed',
                files: [{ path: 'src/merged.go', status: 'modified', additions: 10, deletions: 2 }],
              },
              {
                candidateId: 'cand-w1',
                branchRef: 'candidate/cand-w1',
                agentId: 'agent-1',
                passed: true,
                isSynthesis: false,
                verificationTrace: '',
                files: [{ path: 'src/w1.go', status: 'added', additions: 8, deletions: 0 }],
              },
            ],
          },
        },
      });

      expect(LlmFacade.toDomain(rosterEvent)).toEqual({
        type: 'request_review',
        branch: 'candidate/cand-synth',
        prompt: 'Synthesis failed verification. Select a branch or reject all.',
        candidates: [
          {
            candidateId: 'cand-synth',
            branchRef: 'candidate/cand-synth',
            agentId: 'synthesis',
            passed: false,
            isSynthesis: true,
            verificationTrace: 'go test failed',
            files: [
              {
                path: 'src/merged.go',
                oldPath: undefined,
                status: 'modified',
                additions: 10,
                deletions: 2,
              },
            ],
          },
          {
            candidateId: 'cand-w1',
            branchRef: 'candidate/cand-w1',
            agentId: 'agent-1',
            passed: true,
            isSynthesis: false,
            verificationTrace: '',
            files: [
              {
                path: 'src/w1.go',
                oldPath: undefined,
                status: 'added',
                additions: 8,
                deletions: 0,
              },
            ],
          },
        ],
      });

      const legacyEvent = create(WSEventSchema, {
        payload: {
          case: 'requestReview',
          value: {
            branch: 'candidate/cand-legacy',
          },
        },
      });
      const mappedLegacy = LlmFacade.toDomain(legacyEvent);
      expect(mappedLegacy?.type).toBe('request_review');
      if (mappedLegacy?.type === 'request_review') {
        expect(mappedLegacy.candidates).toHaveLength(1);
        expect(mappedLegacy.candidates[0].branchRef).toBe('candidate/cand-legacy');
      }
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
      expect(domainEvent?.type).toBe('streamed_graph_event');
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
    });

    it('should create a valid SelectStrategy WSEvent with autoAccept', () => {
      const protocolBufferEvent = LlmFacade.createSelectStrategy(DelegationStrategy.REFINE, true);
      expect(protocolBufferEvent.payload.case).toBe('selectStrategy');
      if (protocolBufferEvent.payload.case === 'selectStrategy') {
        expect(protocolBufferEvent.payload.value.strategyId).toBe(ProtoDelegationStrategy.REFINE);
        expect(protocolBufferEvent.payload.value.autoAccept).toBe(true);
      }
    });

    it('should create a valid ReviewDecision WSEvent with selected branch and reason', () => {
      const protocolBufferEvent = LlmFacade.createReviewDecision('candidate/123', true, 'looks clean');

      expect(protocolBufferEvent.payload.case).toBe('reviewDecision');
      if (protocolBufferEvent.payload.case === 'reviewDecision') {
        expect(protocolBufferEvent.payload.value.branch).toBe('candidate/123');
        expect(protocolBufferEvent.payload.value.accepted).toBe(true);
        expect(protocolBufferEvent.payload.value.reason).toBe('looks clean');
      }
    });
  });
});