import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { ContextStage } from '@org/llm-domain-chat';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import {
  ContextApprovalEvent,
  ContextInspectorComponent,
} from '@org/llm-ui-core';
import { FlowInspectorComponent } from '@org/llm-ui-flow';

@Component({
  selector: 'feature-chat-modals',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [ContextInspectorComponent, FlowInspectorComponent],
  host: {
    class: 'contents',
    '(document:keydown.escape)': 'onEscapeKey($event)',
  },
  template: `
    <!-- Pre-flight JIT Context Review Modal Gate (Top-Level Chat / Manager Turns ONLY) -->
    @if (cognitive.pendingContextReview(); as contextReview) {
      @if (contextReview.stage !== ContextStage.WORKER) {
        <div
          role="dialog"
          aria-modal="true"
          aria-label="Context Review Approval"
          class="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-6">
          <div class="w-full max-w-4xl shadow-2xl">
            <llm-context-inspector
              [context]="contextReview"
              (approve)="onManagerContextApproved($event)"
              (reviewCancelled)="connection.submitContextApproval(false)"
              (copyFull)="cognitive.copyFullContextPreview($event)">
            </llm-context-inspector>
          </div>
        </div>
      }
    }

    <!-- Expanded Recipe Overlay Modal -->
    @if (timelineFacade.modalRecipeInspection(); as expandedRecipe) {
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Context Recipe Inspection"
        class="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-6">
        <div class="w-full max-w-4xl shadow-2xl">
          <llm-context-inspector
            [inspection]="expandedRecipe"
            [preferredMode]="timelineFacade.modalRecipeMode()"
            [showCloseButton]="true"
            (closed)="timelineFacade.closeRecipeModal()">
          </llm-context-inspector>
        </div>
      </div>
    }

    <!-- Flow Details Slide-Out -->
    @if (flow.inspectedFlow(); as flowItem) {
      @if (!flow.inspectedGraphId()) {
        <llm-flow-inspector
          [flowItem]="flowItem"
          (inspectorClosed)="flow.closeInspection()">
        </llm-flow-inspector>
      }
    }
  `,
})
export class ChatModalsComponent {
  public readonly ContextStage = ContextStage;

  public connection = inject(ChatConnectionService);
  public cognitive = inject(CognitiveStore);
  public flow = inject(FlowStore);
  public timelineFacade = inject(TimelineFacade);

  public onManagerContextApproved(ev: ContextApprovalEvent): void {
    if (ev.retainedDigestIndices !== undefined) {
      this.connection.submitContextApproval(
        true,
        ev.retainedFilePaths,
        ev.retainedHistoryIndices,
        ev.branchInstructions,
        undefined,
        ev.retainedDigestIndices
      );
      return;
    }
    this.connection.submitContextApproval(
      true,
      ev.retainedFilePaths,
      ev.retainedHistoryIndices,
      ev.branchInstructions
    );
  }

  public onEscapeKey(event?: Event): void {
    if (this.timelineFacade.modalRecipeInspection() !== null) {
      event?.preventDefault();
      event?.stopPropagation();
      this.timelineFacade.closeRecipeModal();
      return;
    }

    const pendingContext = this.cognitive.pendingContextReview();
    if (pendingContext !== null && pendingContext.stage !== ContextStage.WORKER) {
      event?.preventDefault();
      event?.stopPropagation();
      this.connection.submitContextApproval(false);
    }
  }
}