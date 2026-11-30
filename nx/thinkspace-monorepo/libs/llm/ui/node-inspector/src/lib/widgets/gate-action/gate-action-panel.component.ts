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
  FileInspectablePanel,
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
export class GateActionPanelComponent implements FileInspectablePanel {
  public readonly pendingStrategy = input<boolean>(false);
  public readonly canChallenge = input<boolean>(false);
  public readonly hasVerificationFailure = input<boolean>(false);
  public readonly pendingReview = input<CandidateReviewRequest | null>(null);
  public readonly pendingTransition = input<PendingTransitionPrompt | null>(null);

  public readonly strategySelected = output<StrategySelectionEvent>();
  public readonly reviewDecided = output<ReviewDecisionEvent>();
  public readonly transitionDecided = output<boolean>();
  public readonly requestFileInspect = output<NodeInspectorFileRequest>();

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