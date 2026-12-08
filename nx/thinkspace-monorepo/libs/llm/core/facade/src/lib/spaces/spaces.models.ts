import { ChallengeRetention, ChallengeTrigger } from '../gates/gates.models';

export interface SpaceInfo {
  id: string;
  name: string;
  isConfigured?: boolean;
}

export interface ThinkStateShortcut {
  id: string;
  slash?: string;
  label: string;
  description?: string;
  role?: string;
  flow?: string;
  prompt: string;
}

export type ComposerCommandKind = 'mode' | 'template';

export interface ComposerCommand {
  id: string;
  slash: string;
  aliases?: string[];
  label: string;
  description: string;
  placeholder?: string;
  kind: ComposerCommandKind;
  role?: string;
  flow?: string;
  prompt?: string;
  requireArg?: boolean;
  subcommands?: ComposerCommand[];
}

export interface SpaceShortcutsCatalog {
  thinkState: string;
  hasChatRole: boolean;
  supportsChallenge?: boolean;
  defaultChallengeTrigger?: ChallengeTrigger | '';
  defaultChallengeRetention?: ChallengeRetention | '';
  shortcuts: ThinkStateShortcut[];
  commands?: ComposerCommand[];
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

export type LLMFallbackPolicy = '' | 'ask' | 'always' | 'lease' | 'disabled';

export interface LLMFallbackConfig {
  disabled?: boolean;
  policy?: LLMFallbackPolicy;
  until?: string;
}

export type ImagePolicy = '' | 'always' | 'on_approve' | 'never';

export interface SpaceSettings {
  reviewPolicy: ReviewPolicyConfig;
  workerReviewPolicy: ReviewPolicyConfig;
  bundle?: BundleConfig;
  llmFallback?: LLMFallbackConfig;
  allowGuidedEpic: boolean;
  allowAgenticEpic: boolean;
  guidedAutoContinueSeconds: number;
  challengeTrigger?: ChallengeTrigger | '';
  challengeRetention?: ChallengeRetention | '';
  imagePolicy?: ImagePolicy;
}