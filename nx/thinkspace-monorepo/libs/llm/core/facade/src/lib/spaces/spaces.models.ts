import { ChallengeRetention, ChallengeTrigger } from '../gates/gates.models';

export interface SpaceInfo {
  id: string;
  name: string;
  isConfigured?: boolean;
}

export interface ThinkStateShortcut {
  id: string;
  label: string;
  description?: string;
  role?: string;
  flow?: string;
  prompt: string;
}

export interface ReviewPolicyConfig {
  active: boolean;
  minTokens: number;
  includePersona: boolean;
}

export interface BundleConfig {
  maxWorkingMemoryEvents?: number;
  includeMapbookOnBoot: boolean;
}

export interface SpaceSettings {
  reviewPolicy: ReviewPolicyConfig;
  workerReviewPolicy: ReviewPolicyConfig;
  bundle?: BundleConfig;
  allowGuidedEpic: boolean;
  allowAgenticEpic: boolean;
  guidedAutoContinueSeconds: number;
  challengeTrigger?: ChallengeTrigger | '';
  challengeRetention?: ChallengeRetention | '';
}