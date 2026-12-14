import { FileChangeRecord } from '@org/core-file-utils';
import {
  CandidateResolutionStatus,
  CandidateVerificationStatus,
  WorkPackage,
} from '@org/llm-domain-chat';
import {
  CandidateDiffLookup,
  WorkbenchFilePreview,
} from '@org/llm-domain-workbench';
import { DagEdge, RectBounds, WaveLaneColumn } from '@org/core-ui-graph';

export const EPIC_NODE_WIDTH = 292;
export const EPIC_NODE_HEIGHT = 148;
export const EPIC_LANE_PADDING_X = 28;
export const EPIC_LANE_WIDTH = EPIC_NODE_WIDTH + EPIC_LANE_PADDING_X * 2;
export const EPIC_HEADER_OFFSET_Y = 68;
export const EPIC_NODE_GAP_Y = 28;

export type EpicFilePreviewLookup = (
  path: string,
  ref: string,
  baseBranch?: string
) => WorkbenchFilePreview | null;

export type EpicMaterializeDiffFn = (
  candidateId: string,
  baseBranch?: string
) => Promise<FileChangeRecord[]>;

export type EpicInspectFileFn = (
  path: string,
  ref: string,
  baseBranch?: string
) => Promise<WorkbenchFilePreview | null>;

export interface EpicWorkbenchBridge {
  baseRef: string;
  getCachedCandidateDiff?: CandidateDiffLookup;
  getCachedFilePreview?: EpicFilePreviewLookup;
  materializeCandidateDiff?: EpicMaterializeDiffFn;
  inspectFile?: EpicInspectFileFn;
}

export interface EpicLiveAgentView {
  agentId: string;
  status: string;
  passed?: boolean;
}

export interface EpicLiveFlowView {
  flowId: string;
  status: 'running' | 'completed' | string;
  agents: ReadonlyMap<string, EpicLiveAgentView>;
}

export interface EpicFileChangeView extends FileChangeRecord {
  candidateId?: string;
  agentId?: string;
  passed?: boolean;
  verificationStatus?: CandidateVerificationStatus;
  resolutionStatus?: CandidateResolutionStatus;
  accepted?: boolean;
  baseRef?: string;
  targetRef?: string;
  traceSummary?: string;
  hydrated?: boolean;
}

export interface PositionedWorkPackageNode {
  id: string;
  waveIndex: number;
  x: number;
  y: number;
  width: number;
  height: number;
  data: WorkPackage;
}

export interface EpicFileOverlapNotice {
  file: string;
  packageIds: string[];
}

export interface EpicWaveLayoutOptions {
  editable?: boolean;
  focusedWaveIndex?: number | null;
  /** True when the Epic orchestrator is actively executing (e.g. wave_reviewer, squash, or spawning next phase) */
  isOrchestratorActive?: boolean;
}

export interface EpicWaveLayoutResult {
  nodes: PositionedWorkPackageNode[];
  edges: DagEdge[];
  lanes: WaveLaneColumn[];
  waveBounds: RectBounds[];
  bounds: RectBounds | null;
  activeWaveIndex: number | null;
  hasCycle: boolean;
  unscheduledPackageIds: string[];
  fileOverlaps: EpicFileOverlapNotice[];
}