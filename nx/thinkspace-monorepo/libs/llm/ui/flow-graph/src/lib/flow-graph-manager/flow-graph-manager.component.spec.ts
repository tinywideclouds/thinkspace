import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal, WritableSignal } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import { FlowGraphManagerComponent } from './flow-graph-manager.component';
import {
  ChatConnectionService,
  ChatItem,
  GraphStore,
  ThinkspaceStateService,
  WorkbenchService,
} from '@org/llm-state-chat';

describe('FlowGraphManagerComponent', () => {
  let component: FlowGraphManagerComponent;
  let fixture: ComponentFixture<FlowGraphManagerComponent>;
  let nodesSignal: WritableSignal<Map<string, ChatItem>>;
  let projectionsSignal: WritableSignal<Map<string, string[]>>;
beforeEach(async () => {
    vi.stubGlobal('Temporal', {
      Now: { instant: () => ({ toString: () => '2026-10-23T12:00:00Z' }) },
      Instant: { from: (s: string) => ({ toString: () => s }) },
    });

    nodesSignal = signal(new Map<string, ChatItem>());
    projectionsSignal = signal(new Map<string, string[]>());

    await TestBed.configureTestingModule({
      imports: [FlowGraphManagerComponent],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        {
          provide: GraphStore,
          useValue: {
            nodes: nodesSignal,
            projections: projectionsSignal,
            getProjectionItems: (coord: { spaceId: string; chatId: string; projectionId: string }) => {
              const ids = projectionsSignal().get(`${coord.spaceId}:${coord.chatId}:${coord.projectionId}`) || [];
              return ids
                .map(id => nodesSignal().get(id))
                .filter((item): item is ChatItem => Boolean(item));
            },
          },
        },
        {
          provide: ThinkspaceStateService,
          useValue: {
            activeSpaceId: signal('golang'),
            activeChatId: signal('chat-1'),
          },
        },
        {
          provide: ChatConnectionService,
          useValue: {
            loadSubGraph: vi.fn(),
          },
        },
        {
          provide: WorkbenchService,
          useValue: {
            selectFile: vi.fn().mockResolvedValue(''),
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowGraphManagerComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('flowId', 'flow-1');
    fixture.detectChanges();
  });

  it('should select a clicked node and open the multifunction inspector', () => {
    const flowNode: ChatItem = {
      id: 'flow-node-1',
      type: 'flow_execution',
      timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
      tombstoned: false,
      content: 'Done',
      flowId: 'flow-1',
      taskId: 't-1',
      task: 'Implement feature',
      status: 'COMPLETED',
      error: '',
      agents: [],
    };

    nodesSignal.set(new Map([[flowNode.id, flowNode]]));
    component.onNodeSelected(flowNode);
    fixture.detectChanges();

    expect(component.selectedNodeId()).toBe('flow-node-1');
    expect(component.selectedNode()).toEqual(flowNode);
    expect(fixture.nativeElement.querySelector('llm-node-inspector')).toBeTruthy();
  });

  it('should track unseen new nodes when in manual follow mode and clear them on jump', () => {
    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-1',
          x: 0,
          y: 0,
          data: {
            id: 'n-1',
            type: 'prompt',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
            tombstoned: false,
            content: 'First',
          },
        },
      ],
      edges: [],
    });

    component.onUserViewportMoved();
    expect(component.followMode()).toBe('manual');

    component.onLayoutChanged({
      nodes: [
        {
          id: 'n-1',
          x: 0,
          y: 0,
          data: {
            id: 'n-1',
            type: 'prompt',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:00Z'),
            tombstoned: false,
            content: 'First',
          },
        },
        {
          id: 'n-2',
          x: 0,
          y: 180,
          data: {
            id: 'n-2',
            type: 'candidate_resolution',
            timestamp: Temporal.Instant.from('2026-10-23T12:00:01Z'),
            tombstoned: false,
            content: 'Proposal ACCEPTED',
            candidateId: 'cand-1',
            accepted: true,
            reason: 'ok',
          },
        },
      ],
      edges: [],
    });

    expect(component.hasUnseenNewNodes()).toBe(true);
    expect(component.unseenCount()).toBe(1);

    component.jumpToLatestNodes();
    expect(component.followMode()).toBe('auto');
    expect(component.hasUnseenNewNodes()).toBe(false);
  });
});