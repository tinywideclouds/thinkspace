import { FileChangeRecord } from '@org/core-file-utils';
import {
  AgentRecord,
  BranchJoinMode,
  CandidateResolutionStatus,
  CandidateVerificationStatus,
  EpicGraphPlan,
  FileChangeSummary,
} from '@org/llm-core-facade';

export type ChatItemType =
  | 'prompt'
  | 'model'
  | 'system'
  | 'file_delta'
  | 'flow_execution'
  | 'candidate_proposal'
  | 'candidate_resolution'
  | 'branch_join';

export interface BaseChatItem {
  id: string;
  type: ChatItemType;
  timestamp: Temporal.Instant;
  tags?: string[];
  metadata?: Record<string, string>;
  edges?: Record<string, string>;
  tombstoned: boolean;
}

export interface MessageChatItem extends BaseChatItem {
  type: 'prompt' | 'model' | 'system';
  content: string;
}

export interface FlowExecutionChatItem extends BaseChatItem {
  type: 'flow_execution';
  content: string; // summary
  flowId: string;
  taskId: string;
  task: string;
  status: 'UNSPECIFIED' | 'RUNNING' | 'COMPLETED' | 'FAILED' | string;
  error: string;
  agents: AgentRecord[];
  epicPlan?: EpicGraphPlan;
}

export interface FileDeltaChatItem extends BaseChatItem {
  type: 'file_delta';
  content: string; // summary
  path: string;
  previewSnippet: string;
  fileRef: string;
  parentId?: string;
}

export interface CandidateProposalChatItem extends BaseChatItem {
  type: 'candidate_proposal';
  content: string;
  candidateId: string;
  description: string;
  files: string[];
  diffSnippet: string;
}

export interface CandidateResolutionChatItem extends BaseChatItem {
  type: 'candidate_resolution';
  content: string;
  candidateId: string;
  accepted: boolean;
  reason: string;
  passed?: boolean;
  verificationStatus?: CandidateVerificationStatus;
  resolutionStatus?: CandidateResolutionStatus;
  baseRef?: string;
  targetRef?: string;
  files?: FileChangeSummary[];
}

export interface BranchJoinChatItem extends BaseChatItem {
  type: 'branch_join';
  content: string;
  joinedBranch: string;
  forkPoint: string;
  tipNodeId: string;
  mode: BranchJoinMode;
  digestId?: string;
  compactedNodeIds: string[];
}

export type ChatItem =
  | MessageChatItem
  | FlowExecutionChatItem
  | FileDeltaChatItem
  | CandidateProposalChatItem
  | CandidateResolutionChatItem
  | BranchJoinChatItem;

/**
 * Represents an unloaded history gap (`(...)`) between two non-contiguous timeline segments
 * or below an archived island when the live tail has been evicted from the DOM.
 */
export interface TimelineGapItem {
  kind: 'timeline_gap';
  id: string;
  /** First event ID of the newer segment below this gap ('' when isTrailing is true) */
  beforeEventId: string;
  /** Last event ID of the older segment above this gap ('' when at top of timeline) */
  afterEventId: string;
  isTrailing?: boolean;
}

export type TimelineStreamEntry =
  | { kind: 'item'; item: ChatItem }
  | TimelineGapItem;

/**
 * Enriches a generic FileChangeRecord with LLM candidate/agent attribution
 * and lazy-hydration status for flow graphs and NodeInspectorComponent.
 */
export interface InspectedFileChange extends FileChangeRecord {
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

export interface LogItem {
  id: string;
  timestamp: number;
  level: string;
  message: string;
}

export interface TimelineEntry {
  id: string;
  timestamp: number;
  message: string;
  isError: boolean;
}

export interface FlowAgentState {
  agentId: string;
  agentIndex: number;
  instruction: string;
  status: string;
  attempt: number;
  trace: string;
  passed: boolean;
  timeline: TimelineEntry[];
}

export interface FlowState {
  flowId: string;
  taskId: string;
  agentCount: number;
  completedCount: number;
  status: 'running' | 'completed';
  agents: Map<string, FlowAgentState>;
}