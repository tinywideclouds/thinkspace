import { Component, computed, input, output } from '@angular/core';
import { CommonModule } from '@angular/common';
import { CandidateReviewRequest } from '@org/llm-core-facade';
import {
  ChatReviewPromptComponent,
  ChatStrategyPromptComponent,
  ChatTransitionPromptComponent,
  ReviewDecisionEvent,
  ReviewFileInspectEvent,
  StrategySelectionEvent,
} from '@org/llm-ui-core';
import {
  NodeInspectorFileRequest,
  PendingTransitionPrompt,
} from '../../node-inspector.models';

@Component({
  selector: 'llm-gate-action-panel',
  standalone: true,
  imports: [
    CommonModule,
    ChatStrategyPromptComponent,
    ChatReviewPromptComponent,
    ChatTransitionPromptComponent,
  ],
  templateUrl: './gate-action-panel.component.html',
})
export class GateActionPanelComponent {
  public pendingStrategy = input<boolean>(false);
  public hasVerificationFailure = input<boolean>(false);
  public pendingReview = input<CandidateReviewRequest | null>(null);
  public pendingTransition = input<PendingTransitionPrompt | null>(null);

  public strategySelected = output<StrategySelectionEvent>();
  public reviewDecided = output<ReviewDecisionEvent>();
  public transitionDecided = output<boolean>();
  public requestFileInspect = output<NodeInspectorFileRequest>();

  public hasActiveGate = computed<boolean>(
    () =>
      this.pendingStrategy() ||
      this.pendingReview() !== null ||
      this.pendingTransition() !== null
  );

  public onRosterFileClicked(ev: ReviewFileInspectEvent): void {
    this.requestFileInspect.emit({
      path: ev.file.path,
      oldPath: ev.file.oldPath,
      status: ev.file.status,
      additions: ev.file.additions,
      deletions: ev.file.deletions,
      ref: ev.branchRef,
      candidateId: ev.candidateId,
    });
  }
}