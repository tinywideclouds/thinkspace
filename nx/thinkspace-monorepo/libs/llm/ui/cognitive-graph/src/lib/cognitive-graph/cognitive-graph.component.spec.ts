import { ComponentFixture, TestBed } from '@angular/core/testing';
import { CognitiveGraphComponent } from './cognitive-graph.component';
import { CognitiveGraphFacade } from '../cognitive-graph.facade';
import { signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';
import { ChatItem, FlowExecutionChatItem, FlowState } from '@org/llm-state-chat';
import { DigestMeta } from '@org/llm-core-facade';

interface MockCognitiveGraphFacade {
  stickyNodes: WritableSignal<DigestMeta[]>;
  trajectoryNodes: WritableSignal<DigestMeta[]>;
  activeFeed: WritableSignal<ChatItem[]>;
  flowStates: WritableSignal<Map<string, FlowState>>;
  isDigestInFocus: Mock<(node: DigestMeta) => boolean>;
  isNodeInFocus: Mock<(summary: string) => boolean>;
  inspectFlow: Mock<(item: FlowExecutionChatItem) => void>;
  viewGraph: Mock<(flowId: string) => void>;
}

describe('CognitiveGraphComponent', () => {
  let fixture: ComponentFixture<CognitiveGraphComponent>;
  let mockFacade: MockCognitiveGraphFacade;

  beforeEach(async () => {
    mockFacade = {
      stickyNodes: signal([
        {
          id: 'sticky-1',
          summary: 'Global architecture rule',
          isSticky: true,
          tags: [],
          summarizedEvents: [],
        },
      ]),
      trajectoryNodes: signal([
        {
          id: 'traj-1',
          summary: 'Refactored auth module',
          isSticky: false,
          tags: [],
          summarizedEvents: [],
        },
      ]),
      activeFeed: signal([
        {
          id: 'msg-1',
          type: 'prompt',
          content: 'What next?',
          timestamp: Temporal.Now.instant(),
          tombstoned: false,
        } as ChatItem,
      ]),
      flowStates: signal(new Map<string, FlowState>()),
      isDigestInFocus: vi.fn(() => false),
      isNodeInFocus: vi.fn(() => false),
      inspectFlow: vi.fn(),
      viewGraph: vi.fn(),
    };

    await TestBed.configureTestingModule({
      imports: [CognitiveGraphComponent],
      providers: [{ provide: CognitiveGraphFacade, useValue: mockFacade }],
    }).compileComponents();

    fixture = TestBed.createComponent(CognitiveGraphComponent);
    fixture.detectChanges();
  });

  it('renders Core Anchors, Cognitive Trajectory, and Digestion Horizon Working Memory', () => {
    const compiled = fixture.nativeElement as HTMLElement;

    expect(compiled.textContent).toContain('Core Anchors');
    expect(compiled.textContent).toContain('Global architecture rule');
    expect(compiled.textContent).toContain('Cognitive Trajectory');
    expect(compiled.textContent).toContain('Refactored auth module');
    expect(compiled.textContent).toContain('Digestion Horizon');
    expect(compiled.textContent).toContain('What next?');
  });
});