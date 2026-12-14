import { ChatItem, PlannedFlowStageNode } from '@org/llm-domain-chat';
import { DagEdge } from '@org/core-ui-graph';

export const FLOW_NODE_WIDTH = 280;
export const FLOW_NODE_HEIGHT = 116;

export type FlowCanvasPayload =
  | { kind: 'live'; item: ChatItem }
  | { kind: 'planned'; stage: PlannedFlowStageNode };

export type FlowNodeSemanticKind =
  | 'root'
  | 'worker'
  | 'fan_in'
  | 'gate'
  | 'synthesis'
  | 'audit'
  | 'outcome_ok'
  | 'outcome_warn'
  | 'resolution';

export interface FlowLiveAgentSnapshot {
  agentId: string;
  agentIndex: number;
  status: string;
  attempt: number;
  passed: boolean;
}

export interface FlowLiveStageSnapshot {
  isRunning: boolean;
  stageHeadline: string;
  agents: ReadonlyMap<string, FlowLiveAgentSnapshot>;
}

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
  activeNodeIds?: ReadonlySet<string>;
  nodeLiveCaptions?: ReadonlyMap<string, string>;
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
  liveDetail?: string;
  attempt?: number;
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