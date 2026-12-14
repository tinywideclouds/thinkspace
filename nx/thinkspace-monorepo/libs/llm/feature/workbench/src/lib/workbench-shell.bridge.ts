import { InjectionToken, Signal } from '@angular/core';
import { WorkbenchProposalMetadata } from '@org/llm-ui-workbench';

export interface WorkbenchReviewDecisionRequest {
  selectedBranch: string;
  accepted: boolean;
  reason: string;
}

/**
 * Decouples routed `WorkbenchViewerComponent` from `@org/llm-state-chat` across `<router-outlet />`
 * without prop-drilling through `ThinkspaceShellComponent`.
 */
export interface WorkbenchShellBridge {
  readonly proposalMetadata: Signal<ReadonlyMap<string, WorkbenchProposalMetadata>>;
  readonly reviewableCandidateIds: Signal<ReadonlyArray<string>>;
  openFileInWorkbench(path: string, ref?: string | null): void;
  submitReviewDecision(req: WorkbenchReviewDecisionRequest): void;
  returnToChat(): void;
}

export const WORKBENCH_SHELL_BRIDGE = new InjectionToken<WorkbenchShellBridge>(
  'WORKBENCH_SHELL_BRIDGE'
);