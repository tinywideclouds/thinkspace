import type { InputSignal, OutputEmitterRef } from '@angular/core';
import { ChangeKind } from '@org/core-file-utils';
import {
  CandidateResolutionStatus,
  CandidateVerificationStatus,
} from '@org/llm-core-facade';

export interface NodeInspectorFileRequest {
  path: string;
  oldPath?: string;
  status?: ChangeKind | string;
  additions?: number;
  deletions?: number;
  ref: string;
  baseRef?: string;
  candidateId?: string;
}

/**
 * Summarizes the verification and resolution status of a candidate branch referenced
 * by a Strategy Gate or Manual Review Gate system node.
 */
export interface GateCandidateSummary {
  candidateId: string;
  agentId?: string;
  targetRef: string;
  baseRef?: string;
  passed?: boolean;
  verificationStatus?: CandidateVerificationStatus;
  resolutionStatus: CandidateResolutionStatus;
  accepted?: boolean;
  fileCount: number;
  reason?: string;
}

/**
 * Base Signal contract implemented by every `<kind>-node-panel` inside `panels/`.
 */
export interface InspectorNodePanel<TItem> {
  readonly item: InputSignal<TItem>;
}

/**
 * Extended contract for node panels that surface verification or patch failure diagnostics.
 */
export interface DiagnosticNodePanel<TItem> extends InspectorNodePanel<TItem> {
  readonly failureTrace: InputSignal<string | null>;
}

/**
 * Contract for any inspector panel, scope card, or widget that opens files in `FileViewerComponent`.
 */
export interface FileInspectablePanel {
  readonly requestFileInspect: OutputEmitterRef<NodeInspectorFileRequest>;
}

/**
 * Contract for collapsible graph sidebar scope panels (Overview, Progress Monitor, Package).
 */
export interface CollapsibleScopePanel {
  readonly collapsed: InputSignal<boolean>;
  readonly collapseToggled: OutputEmitterRef<void>;
}

export interface ParsedWorkerProposal {
  thought: string;
  patches: { file: string; action: string }[];
}