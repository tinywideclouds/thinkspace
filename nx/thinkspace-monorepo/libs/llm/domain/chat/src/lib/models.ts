import { FileChangeRecord } from '@org/core-file-utils';
import {
  ChallengeRetention,
  ContextStrategy,
  LocalVerifyLevel,
  ThinkStateScaffoldSpec,
} from '@org/llm-domain-thinkspace';
import { FileChangeSummary } from '@org/llm-domain-workbench';

export type GraphEventType =
  | 'prompt'
  | 'model'
  | 'system'
  | 'file_delta'
  | 'flow_execution'
  | 'candidate_proposal'
  | 'candidate_resolution'
  | 'branch_fork'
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
  | 'verify_skipped';

export type CandidateResolutionStatus =
  | ''
  | 'pending'
  | 'accepted'
  | 'rejected'
  | 'superseded';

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

export type BranchForkKind = 'aside' | 'main' | 'origin';

export type AsideStatus = 'open' | 'ignored' | 'sealed';
export const ASIDE_STATUS_META_KEY = 'aside_status';

export function parseAsideStatusMetadata(
  metadata?: Record<string, string> | null
): AsideStatus {
  switch ((metadata?.[ASIDE_STATUS_META_KEY] || '').trim().toLowerCase()) {
    case 'open':
      return 'open';
    case 'sealed':
      return 'sealed';
    default:
      return 'ignored';
  }
}

export interface BranchForkGraphEvent extends BaseGraphEvent {
  type: 'branch_fork';
  content: string;
  forkedBranch: string;
  parentBranch: string;
  forkPoint: string;
  kind: BranchForkKind;
  label: string;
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
  | 'skipped';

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

export type FlowFanInPreset = 'ask_at_gate' | 'manual' | 'review' | 'refine' | 'merge';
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
  | BranchForkGraphEvent
  | BranchJoinGraphEvent;

export interface ProjectionCoordinate {
  spaceId: string;
  chatId: string;
  projectionId: string;
}

export type DigestKind = 'main' | 'aside';

export interface DigestMeta {
  id: string;
  kind?: DigestKind;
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

export interface BranchTagState {
  pinnedTags: string[];
  epochTags: string[];
  fastTags: string[];
  warmTurnsRemaining: number;
  digestionHorizonEvent?: string;
}

export interface PatchDigestInput {
  isSticky?: boolean;
  title?: string;
  tags?: string[];
  replaceTags?: boolean;
}

export interface BatchUpdateEventTagsInput {
  eventIds: string[];
  addTags?: string[];
  removeTags?: string[];
  replaceTags?: string[];
  clearExisting?: boolean;
}

const LEADING_DIGEST_VERB_REGEX =
  /^(?:discussed|explored|clarified|covered|examined|analyzed|reviewed|summarized|introduced|established|outlined|detailed|investigated|explained|noted)\s+(?:how\s+|that\s+|the\s+)?/i;

export function deriveDigestHeading(
  digest: Pick<DigestMeta, 'title' | 'summary' | 'tags'>
): string {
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
    const clipped =
      words.length > 7 ? `${words.slice(0, 7).join(' ')}…` : candidate.replace(/[.]+$/, '');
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
  MERGE = 6,
}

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

export type RecoveryAction = 'retry' | 'force_accept' | 'replan' | 'skip';

export interface FlowRecoveryRequest {
  prompt: string;
  failedPackages: WorkPackage[];
}

export interface FlowRecoveryDecision {
  action: RecoveryAction;
  targetPackageIds?: string[];
  guidance?: string;
  agentCount?: number;
}

export enum PhaseGateAction {
  UNSPECIFIED = 0,
  CONTINUE = 1,
  STEER = 2,
  STOP = 3,
}

export type FileContextLevel = 'injected' | 'structural' | 'summary' | 'skeleton';

export interface FileContextMetaData {
  path: string;
  level: FileContextLevel;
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

export interface CandidatePathConflict {
  path: string;
  branchRefs: string[];
}

export function detectCandidateReviewConflicts(
  candidates: ReadonlyArray<CandidateReviewOption>,
  selectedBranchRefs: ReadonlyArray<string>
): CandidatePathConflict[] {
  const selectedSet = new Set(
    selectedBranchRefs.map((b) => b.trim()).filter(Boolean)
  );
  if (selectedSet.size <= 1) {
    return [];
  }

  const branchesByPath = new Map<string, string[]>();
  for (const cand of candidates) {
    const ref = (cand.branchRef || '').trim();
    if (!ref || !selectedSet.has(ref)) {
      continue;
    }
    const touchedInCand = new Set<string>();
    for (const f of cand.files || []) {
      const clean = (f.path || '').trim();
      if (clean) touchedInCand.add(clean);
      const oldClean = (f.oldPath || '').trim();
      if (oldClean) touchedInCand.add(oldClean);
    }
    for (const path of touchedInCand) {
      const list = branchesByPath.get(path) ?? [];
      if (!list.includes(ref)) {
        list.push(ref);
      }
      branchesByPath.set(path, list);
    }
  }

  const conflicts: CandidatePathConflict[] = [];
  for (const [path, branchRefs] of branchesByPath.entries()) {
    if (branchRefs.length > 1) {
      conflicts.push({ path, branchRefs });
    }
  }
  return conflicts.sort((a, b) => a.path.localeCompare(b.path));
}

export function findDisjointCandidateBranches(
  candidates: ReadonlyArray<CandidateReviewOption>
): string[] {
  const workers = candidates.filter((c) => !c.isSynthesis && c.files?.length > 0);
  if (workers.length < 2) {
    return [];
  }
  const passedWorkers = workers.filter((c) => c.passed);
  const pool = passedWorkers.length >= 2 ? passedWorkers : workers;
  const refs = pool.map((c) => c.branchRef.trim()).filter(Boolean);
  if (refs.length < 2) {
    return [];
  }
  return detectCandidateReviewConflicts(pool, refs).length === 0 ? refs : [];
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

export enum EscalationFlow {
  UNSPECIFIED = 0,
  AUTO = 1,
  FANOUT = 2,
  GUIDED_EPIC = 3,
  EPIC = 4,
}

export type ContextSourceKind = 'wikipedia' | 'web' | string;

export interface ContextSource {
  kind: ContextSourceKind;
  title: string;
  url: string;
  retrievalUrl: string;
  description?: string;
}

export interface UrlSourceStatus {
  url: string;
  title?: string;
  status?: string;
}

export interface CitationSpan {
  startIndex: number;
  endIndex: number;
  url: string;
  title?: string;
}

export interface SubmitPromptOptions {
  flowOverride?: EscalationFlow;
  targetFlow?: string;
  roleOverride?: string;
  contextStrategy?: ContextStrategy;
  modelOverride?: string;
  thinkingOverride?: string;
  additionalContext?: string;
  contextSources?: ContextSource[];
}

export type RetryTurnOptions = Pick<
  SubmitPromptOptions,
  | 'roleOverride'
  | 'targetFlow'
  | 'flowOverride'
  | 'contextStrategy'
  | 'modelOverride'
  | 'thinkingOverride'
>;

export interface StartAsideOptions {
  forkPoint?: string;
  initialPrompt?: string;
  contextSources?: ContextSource[];
  contextStrategy?: ContextStrategy;
}

export interface SubmitAsidePromptOptions {
  additionalContext?: string;
  contextSources?: ContextSource[];
  contextStrategy?: ContextStrategy;
  modelOverride?: string;
  thinkingOverride?: string;
}

export type AsideRejoinMode = BranchJoinMode;

export function parseContextSourcesMetadata(
  metadata?: Record<string, string> | null
): ContextSource[] {
  const raw = metadata?.['context_sources']?.trim();
  if (!raw) {
    return [];
  }
  try {
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed
      .filter((item) => Boolean(item && typeof item.url === 'string' && item.url.trim()))
      .map((item) => {
        const url = item.url.trim();
        const retrievalUrl =
          typeof item.retrievalUrl === 'string' && item.retrievalUrl.trim()
            ? item.retrievalUrl.trim()
            : url;
        return {
          kind: typeof item.kind === 'string' && item.kind.trim() ? item.kind.trim() : 'web',
          title: typeof item.title === 'string' ? item.title.trim() : '',
          url,
          retrievalUrl,
          ...(typeof item.description === 'string' && item.description.trim()
            ? { description: item.description.trim() }
            : {}),
        };
      });
  } catch {
    return [];
  }
}

export function parseUrlSourcesMetadata(
  metadata?: Record<string, string> | null
): UrlSourceStatus[] {
  const raw = metadata?.['url_sources']?.trim();
  if (!raw) {
    return [];
  }
  try {
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed
      .filter((item) => Boolean(item && typeof item.url === 'string' && item.url.trim()))
      .map((item) => ({
        url: item.url.trim(),
        ...(typeof item.title === 'string' && item.title.trim()
          ? { title: item.title.trim() }
          : {}),
        ...(typeof item.status === 'string' && item.status.trim()
          ? { status: item.status.trim() }
          : {}),
      }));
  } catch {
    return [];
  }
}

export function parseCitationsMetadata(
  metadata?: Record<string, string> | null
): CitationSpan[] {
  const raw = metadata?.['citations']?.trim();
  if (!raw) {
    return [];
  }
  try {
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) {
      return [];
    }
    return parsed
      .filter(
        (item) =>
          Boolean(
            item &&
              typeof item.url === 'string' &&
              item.url.trim() &&
              typeof item.endIndex === 'number' &&
              item.endIndex > 0
          )
      )
      .map((item) => ({
        startIndex:
          typeof item.startIndex === 'number' && item.startIndex >= 0 ? item.startIndex : 0,
        endIndex: item.endIndex,
        url: item.url.trim(),
        ...(typeof item.title === 'string' && item.title.trim()
          ? { title: item.title.trim() }
          : {}),
      }));
  } catch {
    return [];
  }
}

export function parseShortcutEscalationFlow(raw?: string): EscalationFlow {
  switch ((raw || '').trim().toLowerCase()) {
    case 'auto':
      return EscalationFlow.AUTO;
    case 'fanout':
      return EscalationFlow.FANOUT;
    case 'guided_epic':
    case 'guided':
      return EscalationFlow.GUIDED_EPIC;
    case 'epic':
      return EscalationFlow.EPIC;
    default:
      return EscalationFlow.UNSPECIFIED;
  }
}

export function resolveTargetFlowName(
  rawTargetFlow?: string,
  flowOverride?: EscalationFlow
): string {
  const trimmed = (rawTargetFlow || '').trim();
  if (trimmed) {
    const lower = trimmed.toLowerCase();
    if (lower === 'auto') {
      return '';
    }
    if (lower === 'guided') {
      return 'guided_epic';
    }
    return trimmed;
  }

  switch (flowOverride) {
    case EscalationFlow.FANOUT:
      return 'fanout';
    case EscalationFlow.GUIDED_EPIC:
      return 'guided_epic';
    case EscalationFlow.EPIC:
      return 'epic';
    default:
      return '';
  }
}

export interface FlowTelemetryPayload {
  type: 'flow';
  flowId: string;
  taskId: string;
  agentCount: number;
}

export interface AgentTelemetryPayload {
  type: 'agent';
  flowId: string;
  agentId: string;
  agentIndex: number;
  instruction: string;
  attempt: number;
  trace: string;
  candidateId: string;
  passed: boolean;
}

export interface TransitionTelemetryPayload {
  type: 'transition';
  targetThinkState: string;
  configPath?: string;
  runtime?: RuntimeKind;
  localVerify?: LocalVerifyLevel;
}

export interface EscalationTelemetryPayload {
  type: 'escalation';
  objective: string;
  contextBrief: string;
  recommendedFlow: EscalationFlow;
}

export type TelemetryPayload =
  | FlowTelemetryPayload
  | AgentTelemetryPayload
  | TransitionTelemetryPayload
  | EscalationTelemetryPayload;

export interface TelemetryEvent {
  type: 'telemetry_event';
  channel: string;
  id: string;
  eventType: string;
  timestamp: Temporal.Instant;
  message: string;
  summary: string;
  payload?: TelemetryPayload;
}

export interface RecipeTrajectoryEvent {
  id?: string;
  role: string;
  content: string;
}

export interface RecipeWorkbenchItem {
  path: string;
  content: string;
  tokenCount: number;
}

export interface RecipeMapbookLayer {
  layer: string;
  content: string;
}

export interface CompiledThinkBundle {
  persona: string;
  formattingConstraints: string;
  mapbookLayers: RecipeMapbookLayer[];
  longTermMemory: string[];
  stableMemory?: string[];
  recalledMemory?: string[];
  workingMemory: RecipeTrajectoryEvent[];
  catalyst: RecipeTrajectoryEvent;
  workbench: RecipeWorkbenchItem[];
  activeTags: string[];
  contextStrategy?: ContextStrategy | string;
}

export interface RecipeTokenSummary {
  rulesTokens: number;
  mapbookTokens: number;
  stableMemoryTokens?: number;
  recalledTokens?: number;
  longTermTokens: number;
  workingMemTokens: number;
  catalystTokens: number;
  inTurnTokens?: number;
  workbenchTokens: number;
  totalTokens: number;
  promptTokens?: number;
  cachedTokens?: number;
  thoughtsTokens?: number;
  outputTokens?: number;
}

export type ConfigScope = 'default' | 'space' | 'chat';
export type FileContextDeltaStatus = 'added' | 'removed' | 'modified';
export type RecipeInspectionMode = 'compare' | 'sent';
export type RuntimeKind = 'local' | 'container';

export interface ContextRecipeMeta {
  id: string;
  targetNodeId: string;
  catalystNodeId?: string;
  subGraphName: string;
  role: string;
  intention?: string;
  model: string;
  thinking?: string;
  contextStrategy?: ContextStrategy | string;
  routerMode?: string;
  routingReason?: string;
  cacheAffinityHit?: boolean;
  thinkState: string;
  configScope?: ConfigScope;
  configBlobSha?: string;
  iteration: number;
  createdAt: string;
  workbenchHeads: Record<string, string>;
  primaryFocus: string[];
  relatedContext: string[];
  dormantLenses: string[];
  droppedDigestIds?: string[];
  droppedNodeIds: string[];
  droppedFilePaths: string[];
  tokenSummary: RecipeTokenSummary;
}

export interface FileContextDelta {
  path: string;
  status: FileContextDeltaStatus;
  oldTokens: number;
  newTokens: number;
}

export interface ContextRecipeDelta {
  identical: boolean;
  configChanged: boolean;
  oldConfigScope?: ConfigScope;
  newConfigScope?: ConfigScope;
  personaChanged: boolean;
  formattingChanged: boolean;
  changedMapbookLayers: string[];
  addedLongTermCount: number;
  removedLongTermCount: number;
  workingMemoryOldCount: number;
  workingMemoryNewCount: number;
  workingMemoryChanged: boolean;
  catalystChanged: boolean;
  fileDeltas: FileContextDelta[];
  tokenDelta: number;
}

export interface ContextRecipeComparison {
  mode: RecipeInspectionMode;
  recipe: ContextRecipeMeta;
  asSent: CompiledThinkBundle;
  asNow?: CompiledThinkBundle;
  currentConfigScope?: ConfigScope;
  currentConfigSha?: string;
  delta?: ContextRecipeDelta;
}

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
export type BranchForkChatItem = Omit<BranchForkGraphEvent, 'tags' | 'metadata' | 'edges'> &
  BaseChatItem;
export type BranchJoinChatItem = Omit<BranchJoinGraphEvent, 'tags' | 'metadata' | 'edges'> &
  BaseChatItem;

export type ChatItem =
  | GraphEvent
  | MessageChatItem
  | FlowExecutionChatItem
  | FileDeltaChatItem
  | CandidateProposalChatItem
  | CandidateResolutionChatItem
  | BranchForkChatItem
  | BranchJoinChatItem;

export interface TimelineGapItem {
  kind: 'timeline_gap';
  id: string;
  beforeEventId: string;
  afterEventId: string;
  isTrailing?: boolean;
}

export type TimelineStreamEntry =
  | { kind: 'item'; item: ChatItem }
  | TimelineGapItem;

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

export interface PendingScaffoldRequest {
  reasoning: string;
  spec: ThinkStateScaffoldSpec;
}

export interface ScaffoldDecisionPayload {
  approved: boolean;
  selectedRuntime?: RuntimeKind;
  localVerify?: LocalVerifyLevel;
  customConfigYaml?: string;
  prepareContainerInBackground?: boolean;
}

export type ScaffoldDecisionInput = boolean | ScaffoldDecisionPayload;

export function normalizeScaffoldDecision(
  input: ScaffoldDecisionInput
): ScaffoldDecisionPayload {
  if (typeof input === 'boolean') {
    return { approved: input };
  }
  return {
    approved: Boolean(input.approved),
    ...(input.selectedRuntime ? { selectedRuntime: input.selectedRuntime } : {}),
    ...(input.localVerify ? { localVerify: input.localVerify } : {}),
    ...(input.customConfigYaml?.trim()
      ? { customConfigYaml: input.customConfigYaml }
      : {}),
    ...(input.prepareContainerInBackground
      ? { prepareContainerInBackground: true }
      : {}),
  };
}