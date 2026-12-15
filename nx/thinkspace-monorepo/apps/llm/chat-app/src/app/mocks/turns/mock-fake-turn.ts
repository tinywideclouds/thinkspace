import {
  DigestKind,
  FileChangeStatus,
  FlowStatus,
  MessageType,
  WSEvent,
  WSEventSchema,
} from '@org/llm-core-protos';
import { create, fromJson } from '@bufbuild/protobuf';

const PROTO_PARSE_OPTS = { ignoreUnknownFields: true } as const;

export function playMockFakeTurn(params: {
  promptText: string;
  spaceId: string;
  chatId: string;
  nowIso: () => string;
  emit: (event: WSEvent) => void;
}): void {
  const { promptText, spaceId, chatId, nowIso, emit } = params;
  const flowId = `flow-${crypto.randomUUID()}`;
  const taskId = `task-${flowId.substring(5, 10)}`;
  const durableEventId = crypto.randomUUID();
  const messageNodeId = crypto.randomUUID();

  setTimeout(() => {
    const startAnchor = create(WSEventSchema, {
      payload: {
        case: 'streamedGraphEvent',
        value: {
          spaceId,
          chatId,
          projectionId: 'main',
          event: {
            id: durableEventId,
            timestamp: nowIso(),
            tags: [],
            tombstoned: false,
            metadata: {},
            payload: {
              case: 'flowExecution',
              value: {
                summary: 'Orchestrating agents...',
                flowId,
                taskId,
                task: 'Synthesize Response',
                status: FlowStatus.RUNNING,
                error: '',
                agents: [],
              },
            },
          },
        },
      },
    });
    emit(startAnchor);
  }, 100);

  setTimeout(() => {
    const startTelemetry = create(WSEventSchema, {
      payload: {
        case: 'telemetryEvent',
        value: {
          channel: 'manager',
          event: {
            id: crypto.randomUUID(),
            type: 'flow_start',
            timestamp: nowIso(),
            message: 'Starting Flow Execution',
            summary: 'Synthesizing response...',
            payload: {
              case: 'flowPayload',
              value: { flowId, taskId, agentCount: 1 },
            },
          },
        },
      },
    });
    emit(startTelemetry);
  }, 200);

  setTimeout(() => {
    const emptyModelShell = create(WSEventSchema, {
      payload: {
        case: 'streamedGraphEvent',
        value: {
          spaceId,
          chatId,
          projectionId: 'main',
          event: {
            id: messageNodeId,
            timestamp: nowIso(),
            tags: [],
            tombstoned: false,
            metadata: {},
            payload: {
              case: 'message',
              value: { type: MessageType.MODEL, text: '' },
            },
          },
        },
      },
    });
    emit(emptyModelShell);
  }, 300);

  setTimeout(() => {
    const streamChunk = fromJson(
      WSEventSchema,
      { chatStream: { nodeId: messageNodeId, text: `Mock response to: "${promptText}"` } },
      PROTO_PARSE_OPTS
    );
    emit(streamChunk);
  }, 800);

  setTimeout(() => {
    const endTelemetry = create(WSEventSchema, {
      payload: {
        case: 'telemetryEvent',
        value: {
          channel: 'manager',
          event: {
            id: crypto.randomUUID(),
            type: 'flow_complete',
            timestamp: nowIso(),
            message: 'Flow pipeline completed',
            summary: '',
            payload: {
              case: 'agentPayload',
              value: {
                flowId,
                agentId: 'mock-agent',
                agentIndex: 1,
                instruction: 'Write answer',
                attempt: 1,
                trace: '',
                candidateId: 'cand-mock-1',
                passed: true,
              },
            },
          },
        },
      },
    });
    emit(endTelemetry);
  }, 1200);

  setTimeout(() => {
    const endAnchor = create(WSEventSchema, {
      payload: {
        case: 'streamedGraphEvent',
        value: {
          spaceId,
          chatId,
          projectionId: 'main',
          event: {
            id: durableEventId,
            timestamp: nowIso(),
            tags: [],
            tombstoned: false,
            metadata: {},
            payload: {
              case: 'flowExecution',
              value: {
                summary: 'Response synthesized successfully.',
                flowId,
                taskId,
                task: 'Synthesize Response',
                status: FlowStatus.COMPLETED,
                error: '',
                agents: [
                  {
                    agentId: 'mock-agent',
                    candidateId: 'cand-mock-1',
                    passed: true,
                    instruction: 'Write answer',
                    verificationTrace: '[VERIFY] go test ./...: OK',
                    baseRef: 'main',
                    targetRef: 'candidate/cand-mock-1',
                    files: [
                      {
                        path: 'src/main.go',
                        status: FileChangeStatus.MODIFIED,
                        additions: 3,
                        deletions: 1,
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
    emit(endAnchor);
  }, 1300);

  setTimeout(() => {
    emit(
      create(WSEventSchema, {
        payload: {
          case: 'digestsUpserted',
          value: {
            spaceId,
            chatId,
            digests: [
              {
                id: `019d-${crypto.randomUUID().slice(0, 8)}`,
                kind: DigestKind.MAIN,
                title: promptText.slice(0, 42) || 'Mock Turn Digest',
                summary: `Background memory distillation for: "${promptText}"`,
                isSticky: false,
                tags: ['mock'],
                summarizedEvents: [messageNodeId],
              },
            ],
          },
        },
      })
    );
  }, 1600);
}

export function showMockToast(message: string): void {
  const toast = document.createElement('div');
  toast.textContent = message;
  toast.style.cssText = [
    'position: fixed',
    'bottom: 80px',
    'left: 50%',
    'transform: translateX(-50%)',
    'background-color: #1e1e1e',
    'color: #4ade80',
    'padding: 10px 20px',
    'border-radius: 8px',
    'z-index: 99999',
    'font-family: monospace',
    'font-size: 12px',
    'font-weight: bold',
    'box-shadow: 0 4px 12px rgba(0,0,0,0.3)',
    'pointer-events: none',
    'transition: opacity 0.3s',
  ].join('; ');

  document.body.appendChild(toast);
  setTimeout(() => {
    toast.style.opacity = '0';
    setTimeout(() => toast.remove(), 300);
  }, 2500);
}