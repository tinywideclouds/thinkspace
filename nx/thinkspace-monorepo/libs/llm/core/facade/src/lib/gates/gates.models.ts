import { AttentionFocus, EpicGraphPlan, FileChangeSummary } from '../graph/graph.models';

export enum ContextStage {
  UNSPECIFIED = 0,
  MANAGER = 1,
  WORKER = 2,
}

export enum DelegationStrategy {
  SKIP = 1,
  MANUAL = 2,
  REVIEW = 3,
  REFINE = 4,
  CHALLENGE = 5,
}

export type ChallengeTrigger = 'off' | 'on_demand' | 'auto_before_review';
export type ChallengeRetention = 'ephemeral' | 'keep_on_fix' | 'keep_always';

export type ModelFallbackAction = 'retry_primary' | 'use_fallback' | 'cancel';
export type ModelFallbackScope = 'ask' | 'next_hour' | 'today' | 'always';

export interface ModelFallbackRequest {
  spaceId: string;
  chatId: string;
  role: string;
  primaryModel: string;
  fallbackModel: string;
  reason: string;
}

export enum PhaseGateAction {
  UNSPECIFIED = 0,
  CONTINUE = 1,
  STEER = 2,
  STOP = 3,
}

export interface FileContextMetaData {
  path: string;
  level: string;
  tokenCount: number;
}

export interface PreviewContext {
  spaceId: string;
  chatId: string;
  previewId?: string;
  stage: ContextStage;
  managerSystemPrompt: string;
  longTermMemory: string[];
  recentHistory: string[];
  fileContexts: FileContextMetaData[];
  focus: AttentionFocus;
}

export interface CandidateReviewOption {
  candidateId: string;
  branchRef: string;
  agentId: string;
  passed: boolean;
  isSynthesis: boolean;
  verificationTrace: string;
  files: FileChangeSummary[];
}

export interface CandidateReviewRequest {
  branch: string;
  prompt: string;
  candidates: CandidateReviewOption[];
}

export interface PhaseGateState {
  phaseIndex: number;
  totalPackages: number;
  completedPackages: number;
  completedPackageIds: string[];
  nextPackageIds: string[];
  prompt: string;
  summaryNodeId?: string;
  autoContinueAt: Temporal.Instant | null;
  remainingSeconds: number;
  paused: boolean;
}

export interface PlanReviewRequest {
  plan: EpicGraphPlan;
  prompt: string;
}