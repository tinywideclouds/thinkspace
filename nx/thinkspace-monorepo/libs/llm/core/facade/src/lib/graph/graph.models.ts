import { ChallengeRetention } from '../gates/gates.models';

export type GraphEventType =
  | 'prompt'
  | 'model'
  | 'system'
  | 'file_delta'
  | 'flow_execution'
  | 'candidate_proposal'
  | 'candidate_resolution';

export interface BaseGraphEvent {
  id: string;
  timestamp: Temporal.Instant;
  tags: string[];
  tombstoned: boolean;
  metadata: Record<string, string>;
  edges: Record<string, string>;
}

export interface MessageGraphEvent extends BaseGraphEvent {
  type: 'prompt' | 'model' | 'system';
  content: string;
}

export interface FileDeltaGraphEvent extends BaseGraphEvent {
  type: 'file_delta';
  content: string;
  path: string;
  previewSnippet: string;
  fileRef: string;
  parentId?: string;
}

export interface CandidateProposalGraphEvent extends BaseGraphEvent {
  type: 'candidate_proposal';
  content: string;
  candidateId: string;
  description: string;
  files: string[];
  diffSnippet: string;
}

export type CandidateVerificationStatus =
  | ''
  | 'verified'
  | 'verify_failed'
  | 'no_changes'
  | string;

export type CandidateResolutionStatus =
  | ''
  | 'pending'
  | 'accepted'
  | 'rejected'
  | 'superseded'
  | string;

export interface FileChangeSummary {
  path: string;
  oldPath?: string;
  status: 'added' | 'modified' | 'deleted' | 'renamed' | string;
  additions: number;
  deletions: number;
}

export interface CandidateResolutionGraphEvent extends BaseGraphEvent {
  type: 'candidate_resolution';
  content: string;
  candidateId: string;
  accepted: boolean;
  reason: string;
  passed: boolean;
  verificationStatus: CandidateVerificationStatus;
  resolutionStatus: CandidateResolutionStatus;
  baseRef?: string;
  targetRef?: string;
  files: FileChangeSummary[];
}

export interface AgentRecord {
  agentId: string;
  candidateId?: string;
  passed: boolean;
  instruction: string;
  rawPayload: string;
  verificationTrace: string;
  stateDelta: string;
  baseRef?: string;
  targetRef?: string;
  files: FileChangeSummary[];
}

export type WorkPackageStatus =
  | 'pending'
  | 'running'
  | 'completed'
  | 'failed'
  | 'blocked'
  | 'skipped'
  | string;

export type FanInMode = 'timeline_review' | 'brief_receipt' | 'graph_only';

export type EpicFinalAction =
  | 'manual_review'
  | 'assisted_review'
  | 'auto_refine'
  | 'adversarial_audit'
  | 'cancel';

export interface EpicFinalResolutionPrompt {
  epicFlowId: string;
  goal: string;
  branchName: string;
  completedPackages: number;
  totalPackages: number;
  summary: string;
  canChallenge?: boolean;
}

export type PlannedFlowStageKind =
  | 'branch'
  | 'fan_in'
  | 'synthesis'
  | 'adversarial_audit'
  | 'merge';

export type FlowFanInPreset = 'ask_at_gate' | 'manual' | 'review' | 'refine';
export type FlowChallengePreset = 'off' | 'on_demand' | 'auto';

export interface FlowStagePlanConfig {
  fanInPreset: FlowFanInPreset;
  autoAccept: boolean;
  challengePreset: FlowChallengePreset;
  challengeRetention: ChallengeRetention | '';
  retainedFilePaths: string[];
  branchInstructions: Record<string, string>;
}

export interface PlannedFlowStageNode {
  id: string;
  kind: PlannedFlowStageKind;
  title: string;
  subtitle: string;
  badge?: string;
  agentId?: string;
  instruction?: string;
  fileCount?: number;
  tokenCount?: number;
}

export interface WorkPackage {
  id: string;
  title: string;
  instruction: string;
  dependsOn: string[];
  targetFiles: string[];
  agentCount: number;
  requireGate: boolean;
  riskReason?: string;
  status: WorkPackageStatus;
  candidateId?: string;
  leafNodeId?: string;
  failureTrace?: string;
  recoveryGuidance?: string;
  attempt: number;
  subFlowId?: string;
  fanInMode?: FanInMode;
}

export interface EpicGraphPlan {
  goal: string;
  invariants: string;
  packages: WorkPackage[];
  defaultFanInMode?: FanInMode;
  phaseFanInModes?: Record<number, FanInMode>;
}

export interface FlowExecutionGraphEvent extends BaseGraphEvent {
  type: 'flow_execution';
  content: string;
  flowId: string;
  taskId: string;
  task: string;
  status: 'UNSPECIFIED' | 'RUNNING' | 'COMPLETED' | 'FAILED';
  error: string;
  agents: AgentRecord[];
  epicPlan?: EpicGraphPlan;
}

export type GraphEvent =
  | MessageGraphEvent
  | FileDeltaGraphEvent
  | CandidateProposalGraphEvent
  | CandidateResolutionGraphEvent
  | FlowExecutionGraphEvent;

export interface ProjectionCoordinate {
  spaceId: string;
  chatId: string;
  projectionId: string;
}

export interface DigestMeta {
  id: string;
  summary: string;
  isSticky: boolean;
  tags: string[];
  summarizedEvents: string[];
}

export interface AttentionFocus {
  primaryFocus: string[];
  relatedContext: string[];
  dormantLenses: string[];
}