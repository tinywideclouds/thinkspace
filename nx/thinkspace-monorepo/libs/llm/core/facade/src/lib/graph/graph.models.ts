import { ChallengeRetention } from '../gates/gates.models';

export type GraphEventType =
  | 'prompt'
  | 'model'
  | 'system'
  | 'file_delta'
  | 'flow_execution'
  | 'candidate_proposal'
  | 'candidate_resolution'
  | 'branch_join';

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

export type BranchJoinMode = 'splice' | 'aside_digest' | 'main_digest';

export interface BranchJoinGraphEvent extends BaseGraphEvent {
  type: 'branch_join';
  content: string;
  joinedBranch: string;
  forkPoint: string;
  tipNodeId: string;
  mode: BranchJoinMode;
  digestId?: string;
  compactedNodeIds: string[];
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
  | FlowExecutionGraphEvent
  | BranchJoinGraphEvent;

export interface ProjectionCoordinate {
  spaceId: string;
  chatId: string;
  projectionId: string;
}

export interface DigestMeta {
  id: string;
  title?: string;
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

const LEADING_DIGEST_VERB_REGEX =
  /^(?:discussed|explored|clarified|covered|examined|analyzed|reviewed|summarized|introduced|established|outlined|detailed|investigated|explained|noted)\s+(?:how\s+|that\s+|the\s+)?/i;

/**
 * Returns the persisted `title` on a DigestMeta when present, or derives a concise
 * Table of Contents heading from the opening clause of `summary` for legacy digests.
 */
export function deriveDigestHeading(digest: Pick<DigestMeta, 'title' | 'summary' | 'tags'>): string {
  const explicit = digest.title?.trim();
  if (explicit) {
    return explicit;
  }

  const rawSummary = (digest.summary || '').trim();
  if (rawSummary) {
    const firstSentence = rawSummary.split(/(?<=[.!?])\s+|\r?\n/)[0].trim();
    const stripped = firstSentence.replace(LEADING_DIGEST_VERB_REGEX, '').trim();
    const candidate = stripped || firstSentence;
    const words = candidate.split(/\s+/);
    const clipped = words.length > 7 ? `${words.slice(0, 7).join(' ')}…` : candidate.replace(/[.]+$/, '');
    if (clipped) {
      return clipped.charAt(0).toUpperCase() + clipped.slice(1);
    }
  }

  if (digest.tags && digest.tags.length > 0) {
    return digest.tags
      .slice(0, 2)
      .map((t) => t.charAt(0).toUpperCase() + t.slice(1))
      .join(' · ');
  }

  return 'Untitled Digest';
}