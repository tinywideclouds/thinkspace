import { ComponentFixture, TestBed } from '@angular/core/testing';
import { FlowGraphComponent } from './flow-graph.component';
import {
  GraphStore,
  ChatConnectionService,
  ThinkspaceStateService,
  ChatItem,
  FlowExecutionChatItem,
} from '@org/llm-state-chat';
import { ContextStage } from '@org/llm-core-facade';
import { signal, WritableSignal } from '@angular/core';
import { describe, beforeEach, it, expect, vi, Mock } from 'vitest';

type StringArrayMap = Map<string, string[]>;
type ChatItemMap = Map<string, ChatItem>;

interface MockGraphStore {
  projections: WritableSignal<StringArrayMap>;
  nodes: WritableSignal<ChatItemMap>;
}

interface MockThinkspaceState {
  activeSpaceId: WritableSignal<string>;
  activeChatId: WritableSignal<string>;
}

describe('FlowGraphComponent', () => {
  let component: FlowGraphComponent;
  let fixture: ComponentFixture<FlowGraphComponent>;
  let mockGraphStore: MockGraphStore;
  let mockWorkspace: MockThinkspaceState;
  let connectionLoadSpy: Mock<(graphId: string) => void>;

  const mockTime = (s: string) => ({ toString: () => s }) as unknown as Temporal.Instant;

  beforeEach(async () => {
    mockGraphStore = {
      projections: signal(new Map<string, string[]>()),
      nodes: signal(new Map<string, ChatItem>()),
    };

    mockWorkspace = {
      activeSpaceId: signal('golang'),
      activeChatId: signal('chat-1'),
    };

    connectionLoadSpy = vi.fn();

    await TestBed.configureTestingModule({
      imports: [FlowGraphComponent],
      providers: [
        { provide: GraphStore, useValue: mockGraphStore },
        { provide: ThinkspaceStateService, useValue: mockWorkspace },
        { provide: ChatConnectionService, useValue: { loadSubGraph: connectionLoadSpy } },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(FlowGraphComponent);
    component = fixture.componentInstance;

    fixture.componentRef.setInput('flowId', 'flow-123');
  });

  it('should trigger loadSubGraph on init', () => {
    fixture.detectChanges();
    expect(connectionLoadSpy).toHaveBeenCalledWith('flow-123');
  });

  it('should resolve cross-boundary parent (Manager Node) via the global cache', () => {
    const managerNode: ChatItem = {
      id: 'manager-1',
      type: 'model',
      content: 'Plan',
      timestamp: mockTime('2026-11-12T10:00:00Z'),
      tombstoned: false,
    };
    const taskNode: ChatItem = {
      id: 'task-1',
      type: 'prompt',
      content: 'Agent Work',
      edges: { parent_id: 'manager-1' },
      timestamp: mockTime('2026-11-12T10:00:01Z'),
      tombstoned: false,
    };

    const cache = new Map<string, ChatItem>();
    cache.set(managerNode.id, managerNode);
    cache.set(taskNode.id, taskNode);
    mockGraphStore.nodes.set(cache);

    const projections = new Map<string, string[]>();
    projections.set('golang:chat-1:flow-123', ['task-1']);
    mockGraphStore.projections.set(projections);

    fixture.detectChanges();

    const layout = component.layout();
    expect(layout.nodes.length).toBe(2);
    expect(layout.nodes.some((n) => n.id === 'manager-1')).toBe(true);
    expect(layout.nodes.some((n) => n.id === 'task-1')).toBe(true);
    expect(layout.edges.length).toBe(1);
    expect(layout.edges[0].id).toBe('manager-1->task-1');
  });

  it('pre-materializes the full dashed diamond (Root -> Branches -> Fan-In -> Synthesis -> Adversarial Audit -> Merge) before workers run', () => {
    const managerNode: ChatItem = {
      id: 'mgr-proposal-1',
      type: 'model',
      content: 'Delegating 2 competing approaches',
      metadata: { context_recipe_id: 'rec-mgr-1' },
      timestamp: mockTime('2026-11-12T10:00:00Z'),
      tombstoned: false,
    };
    const flowCard: FlowExecutionChatItem = {
      id: 'flow-card-1',
      type: 'flow_execution',
      flowId: 'flow-123',
      taskId: 'chat-1',
      task: 'Compare iterative vs recursive parser',
      status: 'RUNNING',
      error: '',
      content: 'Awaiting blueprint review...',
      edges: { parent_id: 'mgr-proposal-1' },
      agents: [],
      timestamp: mockTime('2026-11-12T10:00:01Z'),
      tombstoned: false,
    };

    mockGraphStore.nodes.set(
      new Map<string, ChatItem>([
        [managerNode.id, managerNode],
        [flowCard.id, flowCard],
      ])
    );

    fixture.componentRef.setInput('flowItem', flowCard);
    fixture.componentRef.setInput('supportsChallenge', true);
    fixture.componentRef.setInput('workerPreview', {
      spaceId: 'golang',
      chatId: 'chat-1',
      stage: ContextStage.WORKER,
      managerSystemPrompt: 'Worker rules',
      longTermMemory: ['Digest'],
      recentHistory: ['[agent-1] Iterative parser', '[agent-2] Recursive parser'],
      fileContexts: [{ path: 'src/parser.go', level: 'injected', tokenCount: 180 }],
      focus: { primaryFocus: [], relatedContext: [], dormantLenses: [] },
    });
    fixture.componentRef.setInput('stagePlanConfig', {
      fanInPreset: 'ask_at_gate',
      autoAccept: false,
      challengePreset: 'on_demand',
      challengeRetention: 'keep_on_fix',
      retainedFilePaths: ['src/parser.go'],
      branchInstructions: {},
    });

    fixture.detectChanges();

    const layout = component.layout();
    const ids = layout.nodes.map((n) => n.id);
    expect(ids).toEqual([
      'mgr-proposal-1',
      'planned-branch-agent-1',
      'planned-branch-agent-2',
      'planned-fan-in',
      'planned-synthesis',
      'planned-adversarial-audit',
      'planned-merge',
    ]);
    expect(layout.edges.some((e) => e.dashed === true)).toBe(true);

    const plannedClickSpy = vi.spyOn(component.plannedStageClicked, 'emit');
    const branchBtn = Array.from(
      fixture.nativeElement.querySelectorAll('button')
    ).find((b: any) => b.textContent?.includes('Branch: agent-1')) as HTMLButtonElement;
    branchBtn.click();

    expect(plannedClickSpy).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'planned-branch-agent-1', kind: 'branch', agentId: 'agent-1' })
    );
  });

  it('should render distinct VERIFIED / VERIFY FAILED and PENDING REVIEW badges with file stats instead of Proposal ACCEPTED', () => {
    const verifiedPending: ChatItem = {
      id: 'out-1',
      type: 'candidate_resolution',
      content: 'Candidate verified (2 files changed)',
      candidateId: 'cand-1',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      reason: '',
      files: [
        { path: 'src/a.go', status: 'added', additions: 10, deletions: 0 },
        { path: 'src/b.go', status: 'modified', additions: 2, deletions: 3 },
      ],
      metadata: { agent_id: 'agent-1' },
      timestamp: mockTime('2026-11-12T10:00:02Z'),
      tombstoned: false,
    };
    const failedPending: ChatItem = {
      id: 'out-2',
      type: 'candidate_resolution',
      content: 'Candidate verification failed (1 file changed)',
      candidateId: 'cand-2',
      accepted: false,
      passed: false,
      verificationStatus: 'verify_failed',
      resolutionStatus: 'pending',
      reason: 'compile error',
      files: [{ path: 'src/broken.go', status: 'added', additions: 5, deletions: 0 }],
      metadata: { agent_id: 'agent-2' },
      timestamp: mockTime('2026-11-12T10:00:03Z'),
      tombstoned: false,
    };

    const cache = new Map<string, ChatItem>([
      [verifiedPending.id, verifiedPending],
      [failedPending.id, failedPending],
    ]);
    mockGraphStore.nodes.set(cache);
    mockGraphStore.projections.set(new Map([['golang:chat-1:flow-123', ['out-1', 'out-2']]]));

    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Candidate Outcome');
    expect(text).toContain('VERIFIED');
    expect(text).toContain('VERIFY FAILED');
    expect(text).toContain('PENDING REVIEW');
    expect(text).toContain('2 files');
    expect(text).toContain('+12');
    expect(text).not.toContain('Proposal ACCEPTED');
  });

  it('pulls main-timeline Proposal ACCEPTED resolution nodes beneath Review Gate and upgrades PENDING REVIEW to MERGED', () => {
    const candId = 'chat-1-flow-123-agent-1';
    const verifiedOutcome: ChatItem = {
      id: 'out-1',
      type: 'candidate_resolution',
      content: 'Candidate verified (1 file changed)',
      candidateId: candId,
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      reason: '',
      files: [{ path: 'docs/shuruppak.md', status: 'added', additions: 201, deletions: 0 }],
      metadata: { agent_id: 'agent-1' },
      timestamp: mockTime('2026-11-12T10:00:02Z'),
      tombstoned: false,
    };
    const joinNode: ChatItem = {
      id: 'join-1',
      type: 'system',
      content: 'Generated 1 candidate branch.',
      edges: { parent_0: 'out-1' },
      timestamp: mockTime('2026-11-12T10:00:03Z'),
      tombstoned: false,
    };
    const reviewGate: ChatItem = {
      id: 'gate-1',
      type: 'system',
      content: 'Awaiting manual review of candidate branches...',
      edges: { parent_id: 'join-1' },
      timestamp: mockTime('2026-11-12T10:00:04Z'),
      tombstoned: false,
    };
    const mainAccepted: ChatItem = {
      id: 'res-main-1',
      type: 'candidate_resolution',
      content: `Proposal ${candId} ACCEPTED. Reason: Accepted via roster review`,
      candidateId: candId,
      accepted: true,
      resolutionStatus: 'accepted',
      targetRef: `proposal-${candId}`,
      reason: 'Accepted via roster review',
      timestamp: mockTime('2026-11-12T10:00:05Z'),
      tombstoned: false,
    };

    mockGraphStore.nodes.set(
      new Map<string, ChatItem>([
        [verifiedOutcome.id, verifiedOutcome],
        [joinNode.id, joinNode],
        [reviewGate.id, reviewGate],
        [mainAccepted.id, mainAccepted],
      ])
    );
    mockGraphStore.projections.set(new Map([['golang:chat-1:flow-123', ['out-1', 'join-1']]]));

    fixture.detectChanges();

    const layout = component.layout();
    expect(layout.nodes.map((n) => n.id)).toContain('res-main-1');
    expect(layout.edges.some((e) => e.id === 'gate-1->res-main-1')).toBe(true);

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('Proposal Resolution');
    expect(text).toContain('MERGED');
    expect(text).not.toContain('PENDING REVIEW');
  });

  it('should keep parallel branches horizontally separated and center the join node beneath them', () => {
    const managerNode: ChatItem = {
      id: 'manager-1',
      type: 'model',
      content: 'Plan',
      timestamp: mockTime('2026-11-12T10:00:00Z'),
      tombstoned: false,
    };
    const task1: ChatItem = {
      id: 'task-1',
      type: 'prompt',
      content: 'Branch 1',
      metadata: { agent_id: 'agent-1' },
      edges: { parent_id: 'manager-1' },
      timestamp: mockTime('2026-11-12T10:00:01Z'),
      tombstoned: false,
    };
    const res1: ChatItem = {
      id: 'res-1',
      type: 'candidate_resolution',
      content: 'Candidate verified',
      candidateId: 'cand-1',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      reason: 'ok',
      metadata: { agent_id: 'agent-1' },
      edges: { parent_id: 'task-1' },
      timestamp: mockTime('2026-11-12T10:00:02Z'),
      tombstoned: false,
    };
    const task2: ChatItem = {
      id: 'task-2',
      type: 'prompt',
      content: 'Branch 2',
      metadata: { agent_id: 'agent-2' },
      edges: { parent_id: 'manager-1' },
      timestamp: mockTime('2026-11-12T10:00:01Z'),
      tombstoned: false,
    };
    const retryTask2: ChatItem = {
      id: 'task-2-retry',
      type: 'prompt',
      content: 'Branch 2 Retry',
      metadata: { agent_id: 'agent-2' },
      edges: { parent_id: 'task-2' },
      timestamp: mockTime('2026-11-12T10:00:02Z'),
      tombstoned: false,
    };
    const res2: ChatItem = {
      id: 'res-2',
      type: 'candidate_resolution',
      content: 'Candidate verified',
      candidateId: 'cand-2',
      accepted: false,
      passed: true,
      verificationStatus: 'verified',
      resolutionStatus: 'pending',
      reason: 'ok',
      metadata: { agent_id: 'agent-2' },
      edges: { parent_id: 'task-2-retry' },
      timestamp: mockTime('2026-11-12T10:00:03Z'),
      tombstoned: false,
    };
    const joinNode: ChatItem = {
      id: 'join-1',
      type: 'system',
      content: 'Generated 2 candidate branches.',
      edges: { parent_0: 'res-1', parent_1: 'res-2' },
      timestamp: mockTime('2026-11-12T10:00:04Z'),
      tombstoned: false,
    };
    const optionsNode: ChatItem = {
      id: 'options-1',
      type: 'system',
      content: 'Awaiting strategy',
      edges: { parent_id: 'join-1' },
      timestamp: mockTime('2026-11-12T10:00:05Z'),
      tombstoned: false,
    };
    const synthPrompt: ChatItem = {
      id: 'synth-1',
      type: 'prompt',
      content: 'Synthesize',
      edges: { parent_id: 'options-1' },
      timestamp: mockTime('2026-11-12T10:00:06Z'),
      tombstoned: false,
    };

    const cache = new Map<string, ChatItem>();
    [managerNode, task1, res1, task2, retryTask2, res2, joinNode, optionsNode, synthPrompt].forEach(
      (n) => cache.set(n.id, n)
    );
    mockGraphStore.nodes.set(cache);

    const projections = new Map<string, string[]>();
    projections.set('golang:chat-1:flow-123', [
      'task-1',
      'res-1',
      'task-2',
      'task-2-retry',
      'res-2',
      'join-1',
      'synth-1',
    ]);
    mockGraphStore.projections.set(projections);

    fixture.detectChanges();

    const layout = component.layout();
    expect(layout.nodes.length).toBe(9);
    expect(layout.edges.length).toBe(9);

    const managerLayout = layout.nodes.find((n) => n.id === 'manager-1')!;
    const task1Layout = layout.nodes.find((n) => n.id === 'task-1')!;
    const task2Layout = layout.nodes.find((n) => n.id === 'task-2')!;
    const res1Layout = layout.nodes.find((n) => n.id === 'res-1')!;
    const res2Layout = layout.nodes.find((n) => n.id === 'res-2')!;
    const joinLayout = layout.nodes.find((n) => n.id === 'join-1')!;
    const optionsLayout = layout.nodes.find((n) => n.id === 'options-1')!;
    const synthLayout = layout.nodes.find((n) => n.id === 'synth-1')!;

    expect(task1Layout.x).toBe(0);
    expect(task2Layout.x).toBe(330);
    expect(res1Layout.x).toBe(0);
    expect(res2Layout.x).toBe(330);

    expect(managerLayout.x).toBe(165);
    expect(joinLayout.x).toBe(165);

    expect(joinLayout.y).toBeGreaterThan(res2Layout.y);
    expect(optionsLayout.y).toBeGreaterThan(joinLayout.y);
    expect(synthLayout.y).toBeGreaterThan(optionsLayout.y);
  });

  it('should render an amber Action badge on nodes listed in actionRequiredNodeIds', () => {
    const gateNode: ChatItem = {
      id: 'gate-1',
      type: 'system',
      content: 'Awaiting delegation strategy selection...',
      timestamp: mockTime('2026-11-12T10:00:05Z'),
      tombstoned: false,
    };

    mockGraphStore.nodes.set(new Map([[gateNode.id, gateNode]]));
    mockGraphStore.projections.set(new Map([['golang:chat-1:flow-123', ['gate-1']]]));
    fixture.componentRef.setInput('actionRequiredNodeIds', new Set(['gate-1']));

    fixture.detectChanges();

    const text = (fixture.nativeElement as HTMLElement).textContent || '';
    expect(text).toContain('⚡ Action');
  });
});