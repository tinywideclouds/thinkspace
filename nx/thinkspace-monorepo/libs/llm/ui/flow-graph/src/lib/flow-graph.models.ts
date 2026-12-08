import { PlannedFlowStageNode } from '@org/llm-core-facade';
import { ChatItem } from '@org/llm-state-chat';
import { DagEdge } from '@org/core-ui-graph';

export const FLOW_NODE_WIDTH = 280;
export const FLOW_NODE_HEIGHT = 116;

export type FlowCanvasPayload =
  | { kind: 'live'; item: ChatItem }
  | { kind: 'planned'; stage: PlannedFlowStageNode };

export interface LayoutNode {
  id: string;
  x: number;
  y: number;
  isPlanned: boolean;
  data?: ChatItem;
  planned?: PlannedFlowStageNode;
}

export type LayoutEdge = DagEdge;

export interface GraphLayoutResult {
  nodes: LayoutNode[];
  edges: LayoutEdge[];
}

export interface CandidateNodeBadgeView {
  verificationLabel: string;
  verificationClass: string;
  resolutionLabel: string;
  resolutionClass: string;
  fileCount: number;
  additions: number;
  deletions: number;
}

export type FlowBranchStatus =
  | 'planned'
  | 'running'
  | 'verified'
  | 'failed'
  | 'merged';

export interface FlowBranchSummary {
  agentId: string;
  instruction: string;
  status: FlowBranchStatus;
  targetNodeId: string | null;
  isPlanned: boolean;
  fileCount: number;
}

export interface PlannedBranchSeed {
  agentId: string;
  instruction: string;
}

export type FlowGateSystemKind = 'review' | 'strategy' | 'join';

export type NodeIdSet = ReadonlySet<string>;