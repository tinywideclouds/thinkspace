import { SpaceInfo } from '@org/llm-domain-thinkspace';
import {
  AttentionFocus,
  BranchJoinMode,
  CandidateReviewOption,
  DigestMeta,
  FlowRecoveryRequest,
  GraphEvent,
  ModelFallbackRequest,
  PhaseGateState,
  PlanReviewRequest,
  PreviewContext,
  ProjectionCoordinate,
  RuntimeKind,
  TelemetryEvent,
} from './models';

export type AppEvent =
  | {
      type: 'chat_stream';
      nodeId: string;
      text: string;
      coordinate?: ProjectionCoordinate;
    }
  | {
      type: 'aside_started';
      spaceId: string;
      chatId: string;
      asideBranch: string;
      forkPoint: string;
    }
  | {
      type: 'aside_rejoined';
      spaceId: string;
      chatId: string;
      asideBranch: string;
      parentBranch: string;
      joinNodeId: string;
      mode: BranchJoinMode;
      digests: DigestMeta[];
    }
  | {
      type: 'digests_upserted';
      spaceId: string;
      chatId: string;
      digests: DigestMeta[];
    }
  | {
      type: 'chat_runtime_state';
      spaceId: string;
      chatId: string;
      mainTurnActive: boolean;
      mainAwaitingHumanGate: boolean;
      activeAsideBranches: string[];
    }
  | {
      type: 'request_strategy';
      active: boolean;
      canChallenge: boolean;
      canMerge?: boolean;
    }
  | {
      type: 'request_review';
      branch: string;
      prompt: string;
      candidates: CandidateReviewOption[];
    }
  | {
      type: 'request_scaffold';
      targetThinkState: string;
      reasoning: string;
      runtime?: RuntimeKind;
      image?: string;
      scaffoldDirectories?: string[];
    }
  | { type: 'request_phase_gate'; gate: PhaseGateState }
  | { type: 'request_plan_review'; review: PlanReviewRequest }
  | { type: 'request_model_fallback'; request: ModelFallbackRequest }
  | { type: 'request_flow_recovery'; request: FlowRecoveryRequest }
  | { type: 'available_spaces'; spaces: SpaceInfo[] }
  | {
      type: 'sync_history';
      recentEvents: GraphEvent[];
      digests: Record<string, DigestMeta>;
      focus: AttentionFocus;
      nextCursor: string;
      hasMore: boolean;
      coordinate: ProjectionCoordinate;
    }
  | { type: 'sync_subgraph'; events: GraphEvent[]; coordinate: ProjectionCoordinate }
  | { type: 'preview_context'; context: PreviewContext }
  | { type: 'streamed_graph_event'; event: GraphEvent; coordinate: ProjectionCoordinate }
  | TelemetryEvent;