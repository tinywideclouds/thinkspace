import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  signal,
  untracked,
} from '@angular/core';
import {
  ContextStage,
  DelegationStrategy,
  EpicFinalAction,
  EpicFinalResolutionPrompt,
  EpicGraphPlan,
} from '@org/llm-domain-chat';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowStore,
} from '@org/llm-state-chat';
import { WorkbenchService } from '@org/llm-state-workbench';
import { PhaseGateDecisionEvent } from '@org/llm-ui-chat';
import {
  EpicGraphManagerComponent,
  EpicPlanDecisionEvent,
  EpicWorkbenchBridge,
} from '@org/llm-ui-epic-graph';
import { FlowGraphManagerComponent } from '../flow-graph-manager/flow-graph-manager.component';

export type DagOverlayTab = 'epic_plan' | 'execution_trace';

@Component({
  selector: 'feature-chat-dag-observatory',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [FlowGraphManagerComponent, EpicGraphManagerComponent],
  templateUrl: './chat-dag-observatory.component.html',
  host: { class: 'contents' },
})
export class ChatDagObservatoryComponent {
  public readonly ContextStage = ContextStage;

  public connection = inject(ChatConnectionService);
  public cognitive = inject(CognitiveStore);
  public flow = inject(FlowStore);
  private workbench = inject(WorkbenchService, { optional: true });

  public dagOverlayTab = signal<DagOverlayTab>('epic_plan');
  public parentEpicGraphId = this.flow.inspectedParentGraphId;

  public epicWorkbenchBridge = computed<EpicWorkbenchBridge | null>(() => {
    const wb = this.workbench;
    if (!wb) return null;
    wb.materializedDiffs?.();
    wb.materializedFiles?.();
    return {
      baseRef: wb.baseRef?.() || 'main',
      getCachedCandidateDiff: (candId, baseBranch) =>
        wb.getCachedCandidateDiff?.(candId, baseBranch) ?? null,
      getCachedFilePreview: (path, ref, baseBranch) =>
        wb.getCachedFilePreview?.(path, ref, baseBranch) ?? null,
      materializeCandidateDiff: (candId, baseBranch) =>
        wb.materializeCandidateDiff
          ? wb.materializeCandidateDiff(candId, baseBranch)
          : Promise.resolve([]),
      inspectFile: (path, ref, baseBranch) =>
        wb.inspectFile ? wb.inspectFile(path, ref, baseBranch) : Promise.resolve(null),
    };
  });

  public isEditingEpicBlueprint = computed<boolean>(() => {
    const graphId = this.flow.inspectedGraphId();
    if (!graphId) return false;
    return graphId.startsWith('epic-') && this.cognitive.pendingPlanReview() !== null;
  });

  public inspectedEpicPlan = computed<EpicGraphPlan | null>(() => {
    const graphId = this.flow.inspectedGraphId();
    if (!graphId) {
      return null;
    }
    const pendingReview = this.cognitive.pendingPlanReview();
    if (this.isEditingEpicBlueprint() && pendingReview) {
      return pendingReview.plan;
    }
    const liveItem = this.flow.inspectedLiveFlowItem() ?? this.flow.inspectedFlow();
    if (!liveItem || liveItem.flowId !== graphId) {
      return null;
    }
    return liveItem.epicPlan ?? null;
  });

  public inspectedReviewPrompt = computed<string>(() => {
    return this.cognitive.pendingPlanReview()?.prompt ?? '';
  });

  public effectiveEpicFinalResolution = computed<EpicFinalResolutionPrompt | null>(() => {
    const explicit = this.cognitive.pendingEpicFinalResolution();
    if (explicit) {
      return {
        ...explicit,
        canChallenge:
          explicit.canChallenge ?? this.cognitive.pendingStrategyCanChallenge(),
      };
    }

    const graphId = this.flow.inspectedGraphId();
    const plan = this.inspectedEpicPlan();
    if (!graphId || !graphId.startsWith('epic-') || !plan || !this.cognitive.pendingStrategy()) {
      return null;
    }

    const liveItem = this.flow.inspectedLiveFlowItem() ?? this.flow.inspectedFlow();
    const targetRef = liveItem?.agents?.[0]?.targetRef || `candidate/${graphId}-final`;
    const completed = plan.packages.filter((p) => p.status === 'completed').length;

    return {
      epicFlowId: graphId,
      goal: plan.goal,
      branchName: targetRef,
      completedPackages: completed,
      totalPackages: plan.packages.length,
      summary:
        liveItem?.content ||
        `All waves staged on ${targetRef}. Choose how to resolve onto the main branch.`,
      canChallenge: this.cognitive.pendingStrategyCanChallenge(),
    };
  });

  constructor() {
    effect(() => {
      const graphId = this.flow.inspectedGraphId();
      const hasPlan = this.inspectedEpicPlan() !== null;
      if (!graphId) {
        return;
      }

      untracked(() => {
        this.dagOverlayTab.set(hasPlan ? 'epic_plan' : 'execution_trace');
      });
    });
  }

  public closeDagOverlay(): void {
    this.flow.closeInspection();
  }

  public onPlanReviewDecided(event: EpicPlanDecisionEvent): void {
    this.connection.submitPlanReviewDecision({
      approved: event.approved,
      tunedPlan: event.tunedPlan,
      reason: event.reason,
    });

    if (!event.approved) {
      this.closeDagOverlay();
    } else {
      this.dagOverlayTab.set('epic_plan');
    }
  }

  public onGraphPhaseGateDecision(event: PhaseGateDecisionEvent): void {
    this.connection.submitPhaseGateDecision(event);
  }

  public onGraphPhaseGatePauseToggled(paused: boolean): void {
    this.connection.setPhaseGatePaused(paused);
  }

  public onFinalResolutionDecided(action: EpicFinalAction): void {
    const prompt = this.effectiveEpicFinalResolution();
    const hadActiveResolutionGate =
      this.cognitive.pendingEpicFinalResolution() !== null ||
      this.cognitive.pendingStrategy();
    this.cognitive.pendingEpicFinalResolution.set(null);

    if (hadActiveResolutionGate) {
      this.connection.submitEpicFinalResolution(action);
      if (action === 'cancel') {
        this.closeDagOverlay();
      } else if (action === 'manual_review') {
        this.dagOverlayTab.set('execution_trace');
      }
      return;
    }

    const branchLabel = prompt?.branchName || 'staging branch';
    if (action === 'cancel') {
      this.flow.appendSystemLog(
        'INFO',
        `Epic cancelled on ${branchLabel}; main branch left untouched.`
      );
      this.closeDagOverlay();
      return;
    }

    if (action === 'assisted_review') {
      this.flow.appendSystemLog('INFO', `Requested timeline review of ${branchLabel}.`);
      this.connection.submitPrompt(
        `Review the completed changes on ${branchLabel} and summarize findings before merging to main.`
      );
      return;
    }

    if (action === 'adversarial_audit') {
      this.flow.appendSystemLog(
        'INFO',
        `Requested adversarial black-box audit on ${branchLabel}.`
      );
      this.connection.selectStrategy({
        strategy: DelegationStrategy.CHALLENGE,
        autoAccept: false,
      });
      return;
    }

    if (action === 'auto_refine') {
      this.flow.appendSystemLog('INFO', `Running final refinement pass on ${branchLabel}.`);
      this.connection.submitPrompt(
        `Run a final polish and test verification pass on ${branchLabel} before merging to main.`
      );
      return;
    }

    this.flow.appendSystemLog('INFO', `Opening manual review on ${branchLabel}.`);
    this.dagOverlayTab.set('execution_trace');
  }

  public switchToExecutionTrace(_flowId?: string): void {
    this.dagOverlayTab.set('execution_trace');
  }

  public openChildSubGraph(subGraphId: string): void {
    const currentId = this.flow.inspectedGraphId();
    if (!subGraphId) return;
    if (subGraphId === currentId) {
      this.dagOverlayTab.set('execution_trace');
      return;
    }
    this.flow.drillIntoSubGraph(subGraphId);
  }

  public returnToParentEpic(): void {
    if (!this.flow.inspectedParentGraphId()) return;
    this.flow.returnToParentGraph();
    this.dagOverlayTab.set('epic_plan');
  }
}