import { FileChangeRecord } from '@org/core-file-utils';
import {
  BaseGraphEvent,
  BranchJoinGraphEvent,
  CandidateProposalGraphEvent,
  CandidateResolutionGraphEvent,
  CandidateResolutionStatus,
  CandidateVerificationStatus,
  FileDeltaGraphEvent,
  FlowExecutionGraphEvent,
  GraphEvent,
  GraphEventType,
  MessageGraphEvent,
} from '@org/llm-core-facade';

export type ChatItemType = GraphEventType;
export type BaseChatItem = Omit<BaseGraphEvent, 'tags' | 'metadata' | 'edges'> & {
  tags?: string[];
  metadata?: Record<string, string>;
  edges?: Record<string, string>;
};

export type MessageChatItem = Omit<MessageGraphEvent, 'tags' | 'metadata' | 'edges'> & BaseChatItem;
export type FlowExecutionChatItem = Omit<FlowExecutionGraphEvent, 'tags' | 'metadata' | 'edges'> &
  BaseChatItem;
export type FileDeltaChatItem = Omit<FileDeltaGraphEvent, 'tags' | 'metadata' | 'edges'> &
  BaseChatItem;
export type CandidateProposalChatItem = Omit<
  CandidateProposalGraphEvent,
  'tags' | 'metadata' | 'edges'
> &
  BaseChatItem;
export type CandidateResolutionChatItem = Omit<
  CandidateResolutionGraphEvent,
  'tags' | 'metadata' | 'edges' | 'passed' | 'verificationStatus' | 'resolutionStatus' | 'files'
> &
  BaseChatItem & {
    passed?: boolean;
    verificationStatus?: CandidateVerificationStatus;
    resolutionStatus?: CandidateResolutionStatus;
    files?: CandidateResolutionGraphEvent['files'];
  };
export type BranchJoinChatItem = Omit<BranchJoinGraphEvent, 'tags' | 'metadata' | 'edges'> &
  BaseChatItem;

export type ChatItem =
  | GraphEvent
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