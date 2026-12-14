import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ChangeDetectionStrategy, Component, input, output, signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { describe, beforeEach, it, expect, vi } from 'vitest';
import {
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  FlowExecutionChatItem,
  InspectedFileChange,
  PlanReviewRequest,
} from '@org/llm-domain-chat';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowState,
  FlowStore,
} from '@org/llm-state-chat';
import { EpicGraphManagerComponent } from '@org/llm-ui-epic-graph';
import { FlowGraphManagerComponent } from '../flow-graph-manager/flow-graph-manager.component';
import { ChatDagObservatoryComponent } from './chat-dag-observatory.component';

@Component({
  selector: 'feature-flow-graph-manager',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockFlowGraphManagerComponent {
  flowId = input<unknown>();
  blueprintClosed = output<void>();
}

@Component({
  selector: 'llm-epic-graph-manager',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: '',
})
class MockEpicGraphManagerComponent {
  plan = input<unknown>();
  reviewPrompt = input<unknown>();
  editable = input<unknown>();
  flowId = input<unknown>();
  fileChanges = input<unknown>();
  liveFlow = input<unknown>();
  isTurnRunning = input<boolean>(false);
  activityMessage = input<string>('');
  pendingPhaseGate = input<unknown>();
  pendingFinalResolution = input<unknown>();
  workbenchBridge = input<unknown>();
  planDecided = output<unknown>();
  phaseGateDecision = output<unknown>();
  phaseGatePauseToggled = output<boolean>();
  finalResolutionDecided = output<EpicFinalAction>();
  openExecutionTrace = output<string>();
  openSubGraph = output<string>();
  subGraphLoadRequested = output<string>();
}

describe('ChatDagObservatoryComponent', () => {
  let component: ChatDagObservatoryComponent;
  let fixture: ComponentFixture<ChatDagObservatoryComponent>;

  const inspectedGraphIdSig = signal<string | null>(null);
  const inspectedParentGraphIdSig = signal<string | null>(null);
  const inspectedLiveFlowItemSig = signal<FlowExecutionChatItem | null>(null);
  const pendingPlanReviewSig = signal<PlanReviewRequest | null>(null);
  const pendingEpicFinalResolutionSig = signal<EpicFinalResolutionPrompt | null>(null);

  const selectStrategySpy = vi.fn();
  const submitEpicFinalResolutionSpy = vi.fn();
  const submitPlanReviewDecisionSpy = vi.fn();

  beforeEach(async () => {
    vi.clearAllMocks();
    inspectedGraphIdSig.set(null);
    inspectedParentGraphIdSig.set(null);
    inspectedLiveFlowItemSig.set(null);
    pendingPlanReviewSig.set(null);
    pendingEpicFinalResolutionSig.set(null);

    await TestBed.configureTestingModule({
      imports: [ChatDagObservatoryComponent],
      providers: [
        {
          provide: ChatConnectionService,
          useValue: {
            isTurnRunning: signal(false),
            turnActivityMessage: signal(''),
            selectStrategy: selectStrategySpy,
            submitEpicFinalResolution: submitEpicFinalResolutionSpy,
            submitPlanReviewDecision: submitPlanReviewDecisionSpy,
            submitPhaseGateDecision: vi.fn(),
            setPhaseGatePaused: vi.fn(),
            submitPrompt: vi.fn(),
            loadSubGraph: vi.fn(),
          },
        },
        {
          provide: CognitiveStore,
          useValue: {
            pendingContextReview: signal(null),
            pendingPlanReview: pendingPlanReviewSig,
            pendingPhaseGate: signal(null),
            pendingStrategy: signal(false),
            pendingStrategyCanChallenge: signal(false),
            pendingEpicFinalResolution: pendingEpicFinalResolutionSig,
          },
        },
        {
          provide: FlowStore,
          useValue: {
            flowStates: signal(new Map<string, FlowState>()),
            inspectedFlow: signal<FlowExecutionChatItem | null>(null),
            inspectedLiveFlowItem: inspectedLiveFlowItemSig,
            inspectedGraphId: inspectedGraphIdSig,
            inspectedParentGraphId: inspectedParentGraphIdSig,
            inspectedFileChanges: signal<InspectedFileChange[]>([]),
            appendSystemLog: vi.fn(),
            drillIntoSubGraph: vi.fn((subId: string) => {
              const cur = inspectedGraphIdSig();
              if (cur && cur !== subId && !inspectedParentGraphIdSig()) {
                inspectedParentGraphIdSig.set(cur);
              }
              inspectedGraphIdSig.set(subId);
            }),
            returnToParentGraph: vi.fn(() => {
              const parent = inspectedParentGraphIdSig();
              if (parent) {
                inspectedGraphIdSig.set(parent);
                inspectedParentGraphIdSig.set(null);
              }
            }),
            closeInspection: vi.fn(() => {
              inspectedGraphIdSig.set(null);
              inspectedParentGraphIdSig.set(null);
            }),
          },
        },
      ],
    })
      .overrideComponent(ChatDagObservatoryComponent, {
        remove: { imports: [FlowGraphManagerComponent, EpicGraphManagerComponent] },
        add: { imports: [MockFlowGraphManagerComponent, MockEpicGraphManagerComponent] },
      })
      .compileComponents();

    fixture = TestBed.createComponent(ChatDagObservatoryComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('mounts EpicGraphManager on inspectedGraphId, submits blueprint approvals, delegates Final Resolution to submitEpicFinalResolution, and drills into child sub-flows via FlowStore', () => {
    const samplePlan = {
      goal: 'Harden Parser',
      invariants: 'No panics',
      packages: [
        {
          id: 'wp-1',
          title: 'Parser',
          instruction: 'Implement parser',
          dependsOn: [],
          targetFiles: ['src/parser.go'],
          agentCount: 2,
          requireGate: false,
          status: 'completed',
          attempt: 1,
          subFlowId: 'flow-sub-1',
        },
      ],
    };

    pendingPlanReviewSig.set({ plan: samplePlan, prompt: 'Review blueprint' });
    fixture.detectChanges();
    expect(fixture.debugElement.query(By.directive(MockEpicGraphManagerComponent))).toBeNull();

    inspectedLiveFlowItemSig.set({
      id: 'flow-ev-final',
      type: 'flow_execution',
      timestamp: { toString: () => '2026-10-23T12:00:00Z' } as unknown as Temporal.Instant,
      tombstoned: false,
      content: 'All waves staged on candidate/epic-final',
      flowId: 'epic-0017-guided',
      taskId: 'epic-0017',
      task: 'Harden Parser',
      status: 'RUNNING',
      error: '',
      agents: [],
      epicPlan: samplePlan,
    });
    inspectedGraphIdSig.set('epic-0017-guided');
    fixture.detectChanges();

    const epicDebug = fixture.debugElement.query(By.directive(MockEpicGraphManagerComponent));
    expect(epicDebug).toBeTruthy();
    const inst = epicDebug.componentInstance as MockEpicGraphManagerComponent;
    expect(inst.editable()).toBe(true);

    pendingPlanReviewSig.set(null);
    inst.planDecided.emit({ approved: true, tunedPlan: samplePlan, reason: 'Ship it' });
    fixture.detectChanges();
    expect(submitPlanReviewDecisionSpy).toHaveBeenCalledWith({
      approved: true,
      tunedPlan: samplePlan,
      reason: 'Ship it',
    });

    pendingEpicFinalResolutionSig.set({
      epicFlowId: 'epic-0017-guided',
      goal: 'Harden Parser',
      branchName: 'candidate/epic-final',
      completedPackages: 1,
      totalPackages: 1,
      summary: 'All waves staged on candidate/epic-final',
      canChallenge: true,
    });
    fixture.detectChanges();

    inst.finalResolutionDecided.emit('adversarial_audit');
    expect(submitEpicFinalResolutionSpy).toHaveBeenCalledWith('adversarial_audit');

    component.openChildSubGraph('flow-sub-1');
    fixture.detectChanges();
    expect(inspectedGraphIdSig()).toBe('flow-sub-1');
    expect(component.parentEpicGraphId()).toBe('epic-0017-guided');
    expect(fixture.debugElement.query(By.directive(MockFlowGraphManagerComponent))).toBeTruthy();

    component.returnToParentEpic();
    fixture.detectChanges();
    expect(inspectedGraphIdSig()).toBe('epic-0017-guided');
    expect(component.parentEpicGraphId()).toBeNull();
  });
});