import { TestBed } from '@angular/core/testing';
import { CognitiveGraphFacade } from './cognitive-graph.facade';
import {
  ChatItem,
  CognitiveStore,
  FlowExecutionChatItem,
  FlowState,
  FlowStore,
  TimelineStore,
} from '@org/llm-state-chat';
import { signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { AttentionFocus, DigestMeta } from '@org/llm-core-facade';

interface MockCognitiveStore {
  activeDigests: WritableSignal<Record<string, DigestMeta>>;
  activeFocus: WritableSignal<AttentionFocus>;
}

interface MockTimelineStore {
  coreChat: WritableSignal<ChatItem[]>;
}

interface MockFlowStore {
  flowStates: WritableSignal<Map<string, FlowState>>;
  inspectedGraphId: WritableSignal<string | null>;
  inspectFlow: Mock<(item: FlowExecutionChatItem) => void>;
}

describe('CognitiveGraphFacade', () => {
  let facade: CognitiveGraphFacade;
  let mockCognitive: MockCognitiveStore;
  let mockTimeline: MockTimelineStore;
  let mockFlow: MockFlowStore;

  beforeEach(() => {
    mockCognitive = {
      activeDigests: signal({
        'node-1': {
          id: 'node-1',
          summary: 'System rule #auth',
          isSticky: true,
          tags: ['auth'],
          summarizedEvents: [],
        },
        'node-2': {
          id: 'node-2',
          summary: 'Past trajectory',
          isSticky: false,
          tags: ['database'],
          summarizedEvents: [],
        },
      }),
      activeFocus: signal({ primaryFocus: ['auth'], relatedContext: [], dormantLenses: [] }),
    };

    mockTimeline = { coreChat: signal([]) };
    mockFlow = {
      flowStates: signal(new Map<string, FlowState>()),
      inspectedGraphId: signal<string | null>(null),
      inspectFlow: vi.fn(),
    };

    TestBed.configureTestingModule({
      providers: [
        CognitiveGraphFacade,
        { provide: CognitiveStore, useValue: mockCognitive },
        { provide: TimelineStore, useValue: mockTimeline },
        { provide: FlowStore, useValue: mockFlow },
      ],
    });

    facade = TestBed.inject(CognitiveGraphFacade);
  });

  it('partitions sticky nodes from trajectory nodes', () => {
    expect(facade.stickyNodes().length).toBe(1);
    expect(facade.stickyNodes()[0].id).toBe('node-1');

    expect(facade.trajectoryNodes().length).toBe(1);
    expect(facade.trajectoryNodes()[0].id).toBe('node-2');
  });

  it('detects focus via structured DigestMeta tags as well as inline summary hashtags', () => {
    expect(facade.isDigestInFocus(facade.stickyNodes()[0])).toBe(true);
    expect(facade.isDigestInFocus(facade.trajectoryNodes()[0])).toBe(false);
    expect(facade.isNodeInFocus('System rule #auth')).toBe(true);
  });

  it('delegates inspectFlow and viewGraph to FlowStore', () => {
    const flowItem: FlowExecutionChatItem = {
      id: 'f-1',
      type: 'flow_execution',
      timestamp: Temporal.Now.instant(),
      tombstoned: false,
      flowId: 'flow-xyz',
      taskId: 'chat-1',
      task: 'Test flow',
      status: 'COMPLETED',
      error: '',
      content: 'Done',
      agents: [],
    };

    facade.inspectFlow(flowItem);
    expect(mockFlow.inspectFlow).toHaveBeenCalledWith(flowItem);

    facade.viewGraph('flow-xyz');
    expect(mockFlow.inspectedGraphId()).toBe('flow-xyz');
  });
});