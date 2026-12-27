import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { ContextStage } from '@org/llm-domain-chat';
import { ThinkspaceStateService } from '@org/llm-state-thinkspace';
import {
  ChatConnectionService,
  CognitiveStore,
  FlowStore,
  TimelineFacade,
} from '@org/llm-state-chat';
import {
  ChatScaffoldPromptComponent,
  ScaffoldConfigSaveEvent,
} from '@org/llm-ui-chat';
import {
  ContextApprovalEvent,
  ContextInspectorComponent,
} from '@org/llm-ui-core';
import { FlowInspectorComponent } from '@org/llm-ui-flow';

@Component({
  selector: 'feature-chat-modals',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    ContextInspectorComponent,
    FlowInspectorComponent,
    ChatScaffoldPromptComponent,
  ],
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

    <!-- Reusable ThinkState Configuration & Transition Inspection Modal -->
    @if (workspaceState?.activeScaffoldSpec?.(); as scaffoldSpec) {
      <div
        role="dialog"
        aria-modal="true"
        aria-label="ThinkState Environment Configuration"
        class="fixed inset-0 z-50 flex items-center justify-center p-6">
        <button
          type="button"
          tabindex="-1"
          aria-label="Close ThinkState configuration backdrop"
          (click)="closeScaffoldConfigModal()"
          class="fixed inset-0 bg-black/50 border-0 cursor-default">
        </button>

        <div class="relative z-10 w-full max-w-2xl">
          <llm-chat-scaffold-prompt
            mode="configure"
            [request]="{ reasoning: '', spec: scaffoldSpec }"
            [isSaving]="isSavingScaffoldConfig()"
            [saveError]="scaffoldSaveError()"
            (configSaved)="onScaffoldConfigSaved($event)"
            (closed)="closeScaffoldConfigModal()">
          </llm-chat-scaffold-prompt>
        </div>
      </div>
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
  public workspaceState = inject(ThinkspaceStateService, { optional: true });

  public isSavingScaffoldConfig = signal<boolean>(false);
  public scaffoldSaveError = signal<string | null>(null);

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

  public closeScaffoldConfigModal(): void {
    if (this.isSavingScaffoldConfig()) {
      return;
    }
    this.scaffoldSaveError.set(null);
    this.workspaceState?.activeScaffoldSpec?.set(null);
  }

  public async onScaffoldConfigSaved(ev: ScaffoldConfigSaveEvent): Promise<void> {
    if (!this.workspaceState?.saveScaffoldConfig || this.isSavingScaffoldConfig()) {
      return;
    }
    this.isSavingScaffoldConfig.set(true);
    this.scaffoldSaveError.set(null);
    try {
      await this.workspaceState.saveScaffoldConfig(ev.thinkState, ev.request);
      this.workspaceState.activeScaffoldSpec?.set(null);
    } catch (err) {
      this.scaffoldSaveError.set(
        err instanceof Error
          ? err.message
          : 'Failed to save ThinkState configuration.'
      );
    } finally {
      this.isSavingScaffoldConfig.set(false);
    }
  }

  public onEscapeKey(event?: Event): void {
    if (this.workspaceState?.activeScaffoldSpec?.() !== null && this.workspaceState?.activeScaffoldSpec !== undefined) {
      event?.preventDefault();
      event?.stopPropagation();
      this.closeScaffoldConfigModal();
      return;
    }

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