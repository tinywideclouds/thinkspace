import { FileChangeRecord } from '@org/core-file-utils';
import {
  CandidateResolutionStatus,
  CandidateVerificationStatus,
  WorkPackage,
} from '@org/llm-core-facade';
import { DagEdge, RectBounds, WaveLaneColumn } from '@org/core-ui-graph';

export const EPIC_NODE_WIDTH = 292;
export const EPIC_NODE_HEIGHT = 148;
export const EPIC_LANE_PADDING_X = 28;
export const EPIC_LANE_WIDTH = EPIC_NODE_WIDTH + EPIC_LANE_PADDING_X * 2;
export const EPIC_HEADER_OFFSET_Y = 68;
export const EPIC_NODE_GAP_Y = 28;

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